package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// fakeSource searches a fixed list of stops and has one line at each.
type fakeSource struct{ stops []transit.Stop }

func (f fakeSource) SearchStops(_ context.Context, search string) ([]transit.Stop, error) {
	var out []transit.Stop
	for _, s := range f.stops {
		if strings.Contains(strings.ToLower(s.Name), strings.ToLower(search)) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f fakeSource) StopName(_ context.Context, id string, _ time.Time) (string, bool) {
	for _, s := range f.stops {
		if s.ID == id {
			return s.Name, true
		}
	}
	return "", false
}

func (f fakeSource) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	return []transit.Departure{
		{Line: transit.Line{ID: "2", ShortName: "2"}, StopID: q.StopID, Scheduled: q.Now.Add(time.Minute)},
		{Line: transit.Line{ID: "1", ShortName: "1"}, StopID: q.StopID, Scheduled: q.Now.Add(2 * time.Minute)},
	}, nil
}

func TestPrompterAsksForEverything(t *testing.T) {
	// A search with no match (99), a system ID, a stop search with no
	// match, an empty answer to the stop list (search again), then
	// choices.
	input := "99\nmta-subway\nnowhere\ntimes\n\ntimes\n2\n1, 2\nmy board\n\n"
	var out bytes.Buffer
	var opened string
	p := withCatalog(prompter{
		in:  bufio.NewReader(strings.NewReader(input)),
		out: &out,
		open: func(sys directory.System, _ directory.Block) (transit.Provider, []string, error) {
			opened = sys.ID
			return fakeSource{stops: []transit.Stop{{ID: "127", Name: "Times Sq-42 St"}, {ID: "R16", Name: "Times Sq-42 St"}}}, nil, nil
		},
	})
	a, err := p.ask(t.Context())
	if err != nil {
		t.Fatalf("%v; prompts:\n%s", err, out.String())
	}
	if opened != "mta-subway" || a.System.ID != "mta-subway" {
		t.Errorf("opened %q, system %q", opened, a.System.ID)
	}
	want := configedit.Board{System: a.System, Block: a.Block, Stops: []transit.Stop{{ID: "R16", Name: "Times Sq-42 St"}}, Lines: []string{"1", "2"}, Name: "times-sq-42-st"}
	if diff := cmp.Diff(want, a); diff != "" {
		t.Errorf("answers (-want +got):\n%s", diff)
	}
	for _, s := range []string{"No systems found", "No stops found", "Lines in the next 90 minutes: 1, 2.", "Use 1-32 letters"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("prompts lack %q:\n%s", s, out.String())
		}
	}
}

func TestPrompterSuggestsAStop(t *testing.T) {
	var out bytes.Buffer
	p := prompter{in: bufio.NewReader(strings.NewReader("embarcodero\n\n")), out: &out}
	src := fakeSource{stops: []transit.Stop{{ID: "EMBR", Name: "Embarcadero"}}}
	if _, err := p.askStop(t.Context(), src, " or Enter to keep it"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `No stops found; did you mean "embarcadero"?`) {
		t.Errorf("prompts:\n%s", out.String())
	}
}

func TestPrompterWithoutKeysAsksForAStopID(t *testing.T) {
	t.Setenv("METRO_LISBOA_CLIENT_ID", "")
	t.Setenv("METRO_LISBOA_CLIENT_SECRET", "")
	var out bytes.Buffer
	p := withCatalog(prompter{
		in:  bufio.NewReader(strings.NewReader("metro-lisboa\nMP\n\nmp\n")),
		out: &out,
		open: func(directory.System, directory.Block) (transit.Provider, []string, error) {
			return nil, []string{"METRO_LISBOA_CLIENT_ID", "METRO_LISBOA_CLIENT_SECRET"}, nil
		},
	})
	a, err := p.ask(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if a.Stops[0].ID != "MP" || a.Name != "mp" || !strings.Contains(out.String(), "needs METRO_LISBOA_CLIENT_ID and METRO_LISBOA_CLIENT_SECRET") {
		t.Errorf("answers %+v, prompts:\n%s", a, out.String())
	}
}

func TestPrompterStopsWhenInputEnds(t *testing.T) {
	p := withCatalog(prompter{in: bufio.NewReader(strings.NewReader("mta-subway\n")), out: &bytes.Buffer{}, open: func(directory.System, directory.Block) (transit.Provider, []string, error) {
		return fakeSource{}, nil, nil
	}})
	if _, err := p.ask(t.Context()); !errors.Is(err, errInputEnded) {
		t.Errorf("err = %v, want errInputEnded", err)
	}
}

func TestPrompterStopsWhenCanceled(t *testing.T) {
	t.Run("while reading", func(t *testing.T) {
		// A pipe nobody writes to blocks like a terminal waiting for input.
		r, w := io.Pipe()
		t.Cleanup(func() { _ = w.Close() })
		ctx, cancel := context.WithCancel(t.Context())
		p := withCatalog(prompter{in: bufio.NewReader(r), out: &bytes.Buffer{}, open: func(directory.System, directory.Block) (transit.Provider, []string, error) {
			return fakeSource{}, nil, nil
		}})
		done := make(chan error, 1)
		go func() {
			_, err := p.ask(ctx)
			done <- err
		}()
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("ask did not return after cancel")
		}
	})
	t.Run("while searching", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		p := withCatalog(prompter{in: bufio.NewReader(strings.NewReader("mta-subway\ntimes\ntimes\n")), out: &bytes.Buffer{}, open: func(directory.System, directory.Block) (transit.Provider, []string, error) {
			return cancelingSource{cancel: cancel}, nil, nil
		}})
		if _, err := p.ask(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	})
}

// cancelingSource cancels its context when searched, as Ctrl-C during a
// search does.
type cancelingSource struct {
	fakeSource
	cancel context.CancelFunc
}

func (s cancelingSource) SearchStops(ctx context.Context, _ string) ([]transit.Stop, error) {
	s.cancel()
	return nil, ctx.Err()
}

func TestPrompterPicksFromASearch(t *testing.T) {
	// A search, a number out of range (asked again), other words (a new
	// search), then a pick.
	input := "lisbon\n9\nlisbon\n1\ncais\n1\n\n\n"
	var out bytes.Buffer
	p := withCatalog(prompter{in: bufio.NewReader(strings.NewReader(input)), out: &out, open: func(directory.System, directory.Block) (transit.Provider, []string, error) {
		return fakeSource{stops: []transit.Stop{{ID: "060001", Name: "Cais do Sodré"}}}, nil, nil
	}})
	a, err := p.ask(t.Context())
	if err != nil {
		t.Fatalf("%v; prompts:\n%s", err, out.String())
	}
	if a.System.ID != "carris-metropolitana" || !strings.Contains(out.String(), "  2  Metro de Lisboa") || !strings.Contains(out.String(), "Give a number from 1 to") {
		t.Errorf("chose %q; prompts:\n%s", a.System.ID, out.String())
	}
}

// The interactive path through the directories: a search, a Mobility
// Database pick that needs a key, and the block written for it.
func TestPrompterPicksADirectorySystem(t *testing.T) {
	fakeDirectories(t)
	t.Setenv("CALTRAIN_API_KEY", "")
	dir := &directory.Directory{MobilityDBURL: directoryURLs.mobilityDB}
	var out bytes.Buffer
	p := prompter{
		in:  bufio.NewReader(strings.NewReader("san mateo\n1\nsan francisco\n1\n\n\n")),
		out: &out,
		open: func(directory.System, directory.Block) (transit.Provider, []string, error) {
			return fakeSource{stops: []transit.Stop{{ID: "70011", Name: "San Francisco"}}}, []string{"CALTRAIN_API_KEY"}, nil
		},
		find:    dir.Search,
		resolve: dir.Resolve,
	}
	a, err := p.ask(t.Context())
	if err != nil {
		t.Fatalf("%v; prompts:\n%s", err, out.String())
	}
	if a.System.ID != "mdb-54" || a.System.BlockName() != "caltrain" || a.Stops[0].ID != "70011" {
		t.Errorf("answers %+v", a)
	}
	for _, want := range []string{"Searching…", "  1  Caltrain  mdb-54", "mdb-54 needs CALTRAIN_API_KEY for live times", "Get a key at https://511.org/open-data/token", "Set TRANSITLAND_API_KEY to also search Transitland"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("prompts lack %q:\n%s", want, out.String())
		}
	}
	src, _, err := configedit.Append(configedit.Header, a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(src, "[providers.caltrain]") || !strings.Contains(src, "${CALTRAIN_API_KEY}") {
		t.Errorf("config:\n%s", src)
	}
}

// A directory ID that cannot be looked up says why, rather than being
// searched for as words.
func TestPrompterReportsAFailedLookup(t *testing.T) {
	var out bytes.Buffer
	p := prompter{
		in:  bufio.NewReader(strings.NewReader("mdb-54\n")),
		out: &out,
		find: func(context.Context, string) (directory.Results, error) {
			t.Error("searched for an ID whose lookup failed")
			return directory.Results{}, nil
		},
		resolve: func(context.Context, string) (directory.System, directory.Block, error) {
			return directory.System{}, directory.Block{}, errors.New("mobility database: offline")
		},
	}
	if _, err := p.ask(t.Context()); !errors.Is(err, errInputEnded) {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(out.String(), "Could not use mdb-54: mobility database: offline") {
		t.Errorf("prompts:\n%s", out.String())
	}
}

// withCatalog gives p a system search and lookup over the catalog alone, so
// a test needs no directory.
func withCatalog(p prompter) prompter {
	p.find = func(_ context.Context, words string) (directory.Results, error) {
		all, err := catalog.All()
		if err != nil {
			return directory.Results{}, err
		}
		var res directory.Results
		for _, s := range all {
			if transit.MatchesSearch(strings.Join([]string{s.ID, s.Agency, s.Name, s.City}, " "), words) {
				res.Systems = append(res.Systems, directory.System{ID: s.ID, Agency: s.Agency, Name: s.Name, Place: s.City, Source: directory.SourceCatalog})
			}
		}
		return res, nil
	}
	p.resolve = func(ctx context.Context, id string) (directory.System, directory.Block, error) {
		if directory.IsID(id) {
			return directory.System{}, directory.Block{}, unknownSystemError(id)
		}
		return (&directory.Directory{}).Resolve(ctx, id)
	}
	return p
}

// linerSource records which stops it is asked for lines about.
type linerSource struct {
	fakeSource
	asked *[]string
}

func (s linerSource) StopLines(_ context.Context, ids []string, _ time.Time) (map[string][]transit.StopLine, error) {
	*s.asked = append(*s.asked, ids...)
	out := map[string][]transit.StopLine{}
	for _, id := range ids {
		out[id] = []transit.StopLine{{Line: transit.Line{ID: "L" + id, ShortName: "L" + id}}}
	}
	return out, nil
}

func TestSharedNameLinesAsksOnlyAboutRepeatedNames(t *testing.T) {
	var asked []string
	stops := []transit.Stop{{ID: "1", Name: "Pike St"}, {ID: "2", Name: "Market"}, {ID: "3", Name: "PIKE ST"}}
	got := sharedNameLines(t.Context(), linerSource{asked: &asked}, stops)
	if diff := cmp.Diff([]string{"1", "3"}, asked); diff != "" {
		t.Errorf("asked (-want +got):\n%s", diff)
	}
	if len(got) != 2 {
		t.Errorf("lines %v", got)
	}
	asked = nil
	many := make([]transit.Stop, maxLinedStops+1)
	for i := range many {
		many[i] = transit.Stop{ID: strconv.Itoa(i), Name: "Hub"}
	}
	sharedNameLines(t.Context(), linerSource{asked: &asked}, many)
	if len(asked) != maxLinedStops {
		t.Errorf("asked about %d stops, want at most %d", len(asked), maxLinedStops)
	}
	if got := sharedNameLines(t.Context(), fakeSource{}, stops); got != nil {
		t.Errorf("a provider without StopLines gave %v", got)
	}
}

// stationSource is a station whose ID lists its platforms.
type stationSource struct{ fakeSource }

func (s stationSource) SearchStops(ctx context.Context, search string) ([]transit.Stop, error) {
	station := transit.Stop{ID: "127", Name: "Times Sq-42 St", Station: true}
	if search == station.ID {
		return []transit.Stop{station, {ID: "127N", Name: station.Name}, {ID: "127S", Name: station.Name}}, nil
	}
	return []transit.Stop{station}, nil
}

func TestPrompterOffersPlatforms(t *testing.T) {
	tests := map[string]struct{ input, want string }{
		"one platform":        {"times\n1\n2\n", "127S"},
		"by ID":               {"times\n1\n127N\n", "127N"},
		"the whole station":   {"times\n1\n\n", "127"},
		"a number too large":  {"times\n9\n1\n9\n1\n", "127N"},
		"station searched by": {"127\n1\n", "127"},
		"ID in another case":  {"times\n1\n127s\n", "127S"},
		"a line, not an ID":   {"times\n1\nU8\n2\n", "127S"},
		"other search words":  {"nowhere\ntimes\n1\n1\n", "127N"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			p := prompter{in: bufio.NewReader(strings.NewReader(tt.input)), out: &out}
			stop, err := p.askStop(t.Context(), stationSource{}, "")
			if err != nil || stop.ID != tt.want {
				t.Errorf("stop %q, err %v, want %s; prompts:\n%s", stop.ID, err, tt.want, out.String())
			}
		})
	}
}

func TestPrompterNotesAbsentLines(t *testing.T) {
	tests := map[string]struct {
		input string
		want  []string
	}{
		"kept":      {"1, SL9\nkeep\n", []string{"1", "SL9"}},
		"all":       {"SL9\n\n", nil},
		"corrected": {"SL9\n2\n", []string{"2"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			p := prompter{in: bufio.NewReader(strings.NewReader(tt.input)), out: &out}
			lines, err := p.askLines(t.Context(), fakeSource{}, "A")
			if diff := cmp.Diff(tt.want, lines); err != nil || diff != "" {
				t.Errorf("err %v, lines (-want +got):\n%s", err, diff)
			}
			if want := "note: nothing on SL9 in the next 90 minutes; lines here then: 1, 2"; !strings.Contains(out.String(), want) {
				t.Errorf("prompts lack %q:\n%s", want, out.String())
			}
		})
	}
}

func TestPrompterSaysPlatformsAreLeftOut(t *testing.T) {
	var out bytes.Buffer
	p := prompter{in: bufio.NewReader(strings.NewReader("P23\n")), out: &out}
	stop, err := p.askPlatform(t.Context(), bigStation{}, fakeSource{}, transit.Stop{ID: "S", Station: true})
	if err != nil || stop.ID != "P23" || !strings.Contains(out.String(), "… and 4 more") {
		t.Errorf("stop %q, err %v, prompts:\n%s", stop.ID, err, out.String())
	}
}

// bigStation has more platforms than are listed.
type bigStation struct{}

func (bigStation) SearchStops(context.Context, string) ([]transit.Stop, error) {
	stops := []transit.Stop{{ID: "S", Station: true}}
	for i := range maxListed + 4 {
		stops = append(stops, transit.Stop{ID: fmt.Sprintf("P%d", i)})
	}
	return stops, nil
}

func TestNextStepsCleanTheStopID(t *testing.T) {
	var out bytes.Buffer
	writeNextSteps(&out, "nyc", "times", []transit.Stop{{ID: "1\x1b]0;x\x07", Station: true}})
	if got := out.String(); !strings.Contains(got, "stops nyc 1") || strings.ContainsAny(got, "\x1b\x07") {
		t.Errorf("output %q", got)
	}
}

// meteredSource counts searches against a quota.
type meteredSource struct {
	fakeSource
	searches *int
}

func (s meteredSource) SearchStops(context.Context, string) ([]transit.Stop, error) {
	*s.searches++
	return nil, nil
}

func (meteredSource) Quota() transit.Quota { return transit.Quota{} }

func TestLookUpSpendsNoQuota(t *testing.T) {
	searches := 0
	p := meteredSource{searches: &searches}
	var _ transit.Metered = p
	(&unknownStopsError{stops: []string{"x"}}).lookUp(t.Context(), p)
	if searches != 0 {
		t.Errorf("%d searches, want none", searches)
	}
}

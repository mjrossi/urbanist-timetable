package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// addFeeds runs `config add` without a terminal on an empty file, and returns
// what it saves.
func addFeeds(t *testing.T, args ...string) (file, out, errOut string, err error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newRootCommand()
	var stdout, stderr bytes.Buffer
	cmd.Writer, cmd.ErrWriter, cmd.Reader = &stdout, &stderr, strings.NewReader("")
	err = cmd.Run(t.Context(), append([]string{"urbanist-timetable", "--config", path, "--cache-dir", "off", "config", "add"}, args...))
	return readFile(t, path), stdout.String(), stderr.String(), err
}

func TestConfigAddFeeds(t *testing.T) {
	srv := townServer(t)
	file, out, stderr, err := addFeeds(t, "--static", srv.URL+"/gtfs.zip", "--system", "town", "--stop", "235", "--name", "home")
	if err != nil || stderr != "" {
		t.Fatalf("err %v, stderr %q", err, stderr)
	}
	want := `[providers.town]
static_url = "` + srv.URL + `/gtfs.zip"

[[boards]]
name = "home"
system = "town"
stop = "235"
`
	if diff := cmp.Diff(want, file); diff != "" {
		t.Errorf("file (-want +got):\n%s", diff)
	}
	if !strings.Contains(out, "with [providers.town].\nTry: urbanist-timetable departures home\n") {
		t.Errorf("output %q", out)
	}

	_, _, _, err = addFeeds(t, "--static", srv.URL+"/gtfs.zip", "--stop", "999")
	if !errors.Is(err, transit.ErrUnknownStop) || !strings.Contains(hint(err), "`urbanist-timetable config add` at a terminal") {
		t.Errorf("unknown stop: %v, hint %q", err, hint(err))
	}
}

func TestConfigAddFeedsWithAKey(t *testing.T) {
	srv := townServer(t)
	file, out, stderr, err := addFeeds(t, "--static", srv.URL+"/gtfs.zip", "--realtime", srv.URL+"/rt", "--key-param", "key", "--key-var", "TOWN_API_KEY", "--stop", "235")
	if err != nil || !strings.Contains(stderr, "note: checked against the schedule only") {
		t.Fatalf("err %v, stderr %q", err, stderr)
	}
	if !strings.HasPrefix(file, "[providers.127-0-0-1]\n") || !strings.Contains(file, "api_key = \"${TOWN_API_KEY}\"\napi_key_param = \"key\"\n") || !strings.Contains(file, `name = "127-0-0-1-235"`) {
		t.Errorf("file:\n%s", file)
	}
	if !strings.Contains(out, "Set TOWN_API_KEY in the environment") {
		t.Errorf("output %q", out)
	}
}

func TestConfigAddFeedsWithOnlyLiveTimes(t *testing.T) {
	file, _, stderr, err := addFeeds(t, "--realtime", "http://127.0.0.1:1/rt", "--stop", "235", "--system", "town")
	if err != nil || !strings.Contains(file, "[providers.town]\nrealtime_urls = [\"http://127.0.0.1:1/rt\"]\n") || !strings.Contains(stderr, "could not check stop 235") {
		t.Errorf("err %v, stderr %q, file:\n%s", err, stderr, file)
	}
}

func TestConfigAddFeedsErrors(t *testing.T) {
	const zip = "https://town.example/gtfs.zip"
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"a key in the address":     {[]string{"--static", zip + "?api_key=hunter2", "--stop", "S"}, "has a key in it, as api_key"},
		"no stop":                  {[]string{"--static", zip}, "--stop"},
		"key flags for a system":   {[]string{"--system", "bart", "--stop", "MONT", "--key-param", "key", "--key-var", "K"}, "--static or --realtime"},
		"a key without its place":  {[]string{"--static", zip, "--stop", "S", "--key-var", "K"}, "where the key goes"},
		"a key flag without a var": {[]string{"--static", zip, "--stop", "S", "--key-header", "X-Key"}, "name the environment variable"},
	} {
		file, out, stderr, err := addFeeds(t, tt.args...)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tt.want)
			continue
		}
		if file != "" || strings.Contains(out+stderr+err.Error()+hint(err), "hunter2") {
			t.Errorf("%s: file %q, or the key shows: %v", name, file, err)
		}
	}
	_, _, _, err := addFeeds(t, "--static", zip+"?api_key=hunter2", "--stop", "S")
	if !strings.Contains(hint(err), "${NAME}") {
		t.Errorf("hint %q", hint(err))
	}
}

func TestIsAddress(t *testing.T) {
	for s, want := range map[string]bool{
		"https://town.example/gtfs.zip":                 true,
		"'https://town.example/rt?api_key=hunter2'":     true,
		"api.town.example/rt?agency=CT&api_key=hunter2": true,
		"town.example/gtfs.zip":                         true,
		"see HTTPS://town.example/gtfs.zip":             true,
		"san francisco":                                 false,
		"SFMTA/Muni":                                    false,
		"St. John's / Avalon":                           false,
		"mdb-54":                                        false,
	} {
		if got := isAddress(s); got != want {
			t.Errorf("isAddress(%q) = %v, want %v", s, got, want)
		}
	}
}

// A section is used again only when it reads all that was given.
func TestConfigAddFeedsAlreadyInTheFile(t *testing.T) {
	srv := townServer(t)
	src := "[providers.mine]\nstatic_url = \"" + srv.URL + "/gtfs.zip\"\n"
	out, stderr, err := runCLIOut(t, src, "config", "add", "--stdout", "--static", srv.URL+"/gtfs.zip", "--stop", "235")
	if err != nil || !strings.Contains(out, `system = "mine"`) || !strings.Contains(stderr, "[providers.mine] in the file already reads this feed, and stays as it is") {
		t.Errorf("err %v, stderr %q, file:\n%s", err, stderr, out)
	}

	out, stderr, err = runCLIOut(t, src, "config", "add", "--stdout", "--static", srv.URL+"/gtfs.zip", "--realtime", srv.URL+"/rt", "--key-param", "key", "--key-var", "TOWN_API_KEY", "--system", "mine", "--stop", "235")
	want := src + "\n[providers.mine-2]\nstatic_url = \"" + srv.URL + "/gtfs.zip\"\nrealtime_urls = [\"" + srv.URL + "/rt\"]\napi_key = \"${TOWN_API_KEY}\"\n"
	if err != nil || !strings.HasPrefix(out, want) || !strings.Contains(out, `system = "mine-2"`) || !strings.Contains(stderr, "Set TOWN_API_KEY") {
		t.Errorf("with live times: err %v, stderr %q, file:\n%s", err, stderr, out)
	}
}

func TestConfigAddNotesWhatAnAddressHolds(t *testing.T) {
	srv := townServer(t)
	_, _, stderr, err := addFeeds(t, "--static", srv.URL+"/gtfs.zip?k=hunter2&agency=${AGENCY}", "--stop", "235")
	if err != nil || !strings.Contains(stderr, "gives for k; if that is a key") || strings.Contains(stderr, "hunter2") {
		t.Errorf("err %v, stderr %q", err, stderr)
	}
}

func TestPrompterTakesFeedAddresses(t *testing.T) {
	srv := townServer(t)
	zip, rt := srv.URL+"/gtfs.zip", srv.URL+"/rt"
	none := func(context.Context, string) (directory.Results, error) { return directory.Results{}, nil }
	some := func(context.Context, string) (directory.Results, error) {
		return directory.Results{Systems: []directory.System{{ID: "mdb-1", Agency: "Town"}, {ID: "mdb-2", Agency: "Town Two"}}}, nil
	}
	const stop = "town hall\n1\n\nhome\n"
	tests := map[string]struct {
		find  func(context.Context, string) (directory.Results, error)
		input string
		want  string
		asks  []string
		never []string
	}{
		"after a search without results": {
			none, "town\n1\n" + zip + "\n\nn\n" + stop,
			"static_url = \"" + zip + "\"\n",
			[]string{"  1  I have the feed addresses", "Does it need a key? [y/N]"},
			[]string{"Where does the key go"},
		},
		"with results": {
			some, "town\n3\n" + zip + "\n" + rt + "\n\ny\n1\nkey\nTOWN_API_KEY\n" + stop,
			"static_url = \"" + zip + "\"\nrealtime_urls = [\"" + rt + "\"]\napi_key = \"${TOWN_API_KEY}\"\napi_key_param = \"key\"\n",
			[]string{"  3  I have the feed addresses", "needs TOWN_API_KEY for live times"},
			nil,
		},
		"a header, and mistakes": {
			none, "town\n1\nnonsense\n" + zip + "\n\ny\n3\n2\nX Key\nX-Key\nmy key\nTOWN_API_KEY\n" + stop,
			"static_url = \"" + zip + "\"\nheaders = { X-Key = \"${TOWN_API_KEY}\" }\n",
			[]string{"an address starts with https://", "Give 1 or 2.", "Give only the name", "Give the variable's name"},
			nil,
		},
		"a key in the address": {
			none, "town\n1\n" + zip + "\n" + rt + "?token=hunter2\nTOWN_API_KEY\n\n" + stop,
			"static_url = \"" + zip + "\"\nrealtime_urls = [\"" + rt + "?token=${TOWN_API_KEY}\"]\n",
			[]string{"has a key in it, as token"},
			[]string{"hunter2", "Does it need a key?"},
		},
		"a key pasted for the variable": {
			none, "town\n1\n" + zip + "\n" + rt + "?token=hunter2\nhunter2\nTOWN_API_KEY\n\n" + stop,
			"static_url = \"" + zip + "\"\nrealtime_urls = [\"" + rt + "?token=${TOWN_API_KEY}\"]\n",
			[]string{"Give the variable's name"},
			[]string{"hunter2"},
		},
		"two secrets in one address": {
			none, "town\n1\n'" + zip + "'\n" + rt + "?client_id=hunter2&client_secret=hunter2\n\n\n\n" + stop,
			"static_url = \"" + zip + "\"\nrealtime_urls = [\"" + rt + "?client_id=${FEED_127_0_0_1_API_KEY}&client_secret=${FEED_127_0_0_1_API_KEY_2}\"]\n",
			nil,
			[]string{"hunter2"},
		},
		"an address in place of an agency": {
			func(context.Context, string) (directory.Results, error) {
				t.Error("searched for an address, which can have a key in it")
				return directory.Results{}, nil
			},
			zip + "\ny\n\nn\n" + stop, "static_url = \"" + zip + "\"\n",
			[]string{"Is this the schedule"},
			[]string{"Schedule address"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			p := prompter{
				in: bufio.NewReader(strings.NewReader(tt.input)), out: &out, find: tt.find, feeds: directory.FromFeeds,
				resolve: func(context.Context, string) (directory.System, directory.Block, error) {
					return directory.System{}, directory.Block{}, errors.New("no")
				},
				open: func(sys directory.System, b directory.Block) (transit.Provider, []string, error) {
					return openNew(t.Context(), source.Opener{}, &config.File{}, sys, b)
				},
			}
			a, err := p.ask(t.Context())
			if err != nil {
				t.Fatalf("%v; prompts:\n%s", err, out.String())
			}
			rest, _ := io.ReadAll(p.in)
			if len(rest) > 0 {
				t.Errorf("unread answers %q", rest)
			}
			got, _, err := configedit.Append("", a)
			want := "[providers.127-0-0-1]\n" + tt.want + "\n[[boards]]\nname = \"home\"\nsystem = \"127-0-0-1\"\nstop = \"235\"  # Town Hall\n"
			if diff := cmp.Diff(want, got); err != nil || diff != "" {
				t.Errorf("err %v, file (-want +got):\n%s", err, diff)
			}
			for _, s := range tt.asks {
				if !strings.Contains(out.String(), s) {
					t.Errorf("prompts lack %q:\n%s", s, out.String())
				}
			}
			for _, s := range tt.never {
				if strings.Contains(out.String(), s) {
					t.Errorf("prompts hold %q:\n%s", s, out.String())
				}
			}
		})
	}
}

func TestAskFeedsAsksForTheKeyOfLiveTimes(t *testing.T) {
	const zip, rt = "https://town.example/gtfs.zip", "https://town.example/rt"
	for name, tt := range map[string]struct {
		input string
		want  map[string]any
	}{
		"a key in the schedule's address only": {
			zip + "?key=hunter2\nZIP_KEY\n" + rt + "\n\ny\n1\ntoken\nLIVE_KEY\n",
			map[string]any{"static_url": zip + "?key=${ZIP_KEY}", "realtime_urls": []any{rt}, "api_key": "${LIVE_KEY}", "api_key_param": "token"},
		},
		"no live times": {zip + "?key=hunter2\nZIP_KEY\n\n", map[string]any{"static_url": zip + "?key=${ZIP_KEY}"}},
	} {
		var out bytes.Buffer
		p := prompter{in: bufio.NewReader(strings.NewReader(tt.input)), out: &out, feeds: directory.FromFeeds}
		_, block, err := p.askFeeds(t.Context(), "")
		if diff := cmp.Diff(tt.want, block.Options); err != nil || diff != "" || strings.Contains(out.String(), "hunter2") {
			t.Errorf("%s: err %v, options (-want +got):\n%s\nprompts:\n%s", name, err, diff, out.String())
		}
	}
}

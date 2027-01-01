package app

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// feeds answers for every agency, a minute after it was asked.
type feeds struct {
	schedule []byte

	mu      sync.Mutex
	started time.Time
	asked   []string
	down    map[string]bool
	now     int
	most    int
}

func (f *feeds) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.asked = append(f.asked, r.URL.Host+" "+time.Since(f.started).Truncate(time.Minute).String())
	f.now++
	f.most = max(f.most, f.now)
	f.mu.Unlock()
	var err error
	select {
	case <-time.After(time.Minute):
	case <-r.Context().Done():
		err = r.Context().Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now--
	if err != nil {
		return nil, err
	}
	w := httptest.NewRecorder()
	if f.down[r.URL.Host] {
		w.WriteHeader(http.StatusServiceUnavailable)
	} else {
		_, _ = w.Write(f.schedule)
	}
	resp := w.Result()
	resp.Request = r
	return resp, nil
}

func (f *feeds) set(host string, down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down[host] = down
}

func newFeeds(t *testing.T) *feeds {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, text := range map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nt,Town,https://town.example,UTC\n",
		"routes.txt":     "route_id,route_short_name,route_type\nr,9,3\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nHALL,Town Hall,1,1\nPORT,Harbor,1,1.2\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nall,1,1,1,1,1,1,1,19990101,20991231\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign\nr,all,t,Harbor\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nt,12:30:00,12:30:00,HALL,1\nt,12:50:00,12:50:00,PORT,2\n",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, text)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f := &feeds{schedule: b.Bytes(), down: map[string]bool{}}
	usual := http.DefaultTransport
	http.DefaultTransport = f
	t.Cleanup(func() { http.DefaultTransport = usual })
	return f
}

const (
	mbtaHost = "cdn.mbta.com"
	bartHost = "www.bart.gov"
	ctaHost  = "www.transitchicago.com"
)

func TestPreload(t *testing.T) {
	f := newFeeds(t)
	synctest.Test(t, func(t *testing.T) {
		f.started = time.Now()
		f.down[mbtaHost] = true
		var log bytes.Buffer
		a := &App{
			Pool: &source.Pool{}, Env: func(string) (string, bool) { return "", false },
			Rules: Rules{Only: []string{"mbta", "bart", "cta"}, NoSections: true},
		}
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			// CTA lacks its key, and has its schedule all the same.
			a.Preload(ctx, []string{"mbta", "bart", "cta"}, slog.New(slog.NewTextHandler(&log, nil)))
		}()
		time.Sleep(20 * time.Minute)
		f.set(mbtaHost, false)
		time.Sleep(3 * time.Hour)
		synctest.Wait()

		want := []string{
			mbtaHost + " 0s", bartHost + " 1m0s", ctaHost + " 2m0s",
			// The provider leaves a quarter of an hour between two attempts.
			mbtaHost + " 15m0s", mbtaHost + " 30m0s",
		}
		f.mu.Lock()
		if diff := cmp.Diff(want, f.asked); diff != "" {
			t.Errorf("asked (-want +got):\n%s", diff)
		}
		if f.most != 1 {
			t.Errorf("%d downloads at once", f.most)
		}
		f.asked = nil
		f.mu.Unlock()
		if got := log.String(); strings.Count(got, "\n") != 3 || strings.Count(got, "level=WARN") != 1 || strings.Count(got, "system=mbta") != 2 || !strings.Contains(got, "all systems are loaded") {
			t.Errorf("log:\n%s", got)
		}

		// A visitor finds it loaded, as does the next after the first has left.
		opened := map[string]transit.Provider{}
		for range 2 {
			for _, id := range []string{"mbta", "bart", "cta"} {
				held, release := a.Holding()
				p, _, err := held.OpenNamed(ctx, &config.File{}, id)
				if err != nil {
					t.Fatal(err)
				}
				stops, err := p.(transit.StopSearcher).SearchStops(ctx, "town")
				if err != nil || len(stops) != 1 {
					t.Errorf("%s: %v %v", id, stops, err)
				}
				if opened[id] == nil {
					opened[id] = p
				} else if opened[id] != p {
					t.Errorf("%s was opened again", id)
				}
				release()
			}
		}
		f.mu.Lock()
		if len(f.asked) != 0 {
			t.Errorf("visitors caused %v", f.asked)
		}
		f.mu.Unlock()

		stop()
		<-done
		if pooled(t, a, "bart") == opened["bart"] {
			t.Error("bart is still held")
		}
	})
}

func TestPreloadStops(t *testing.T) {
	f := newFeeds(t)
	synctest.Test(t, func(t *testing.T) {
		f.down[bartHost] = true
		a := &App{Pool: &source.Pool{}, Rules: Rules{Only: []string{"bart"}}}
		for _, after := range []time.Duration{time.Second, 90 * time.Second} {
			var log bytes.Buffer
			ctx, stop := context.WithTimeout(t.Context(), after)
			began := time.Now()
			a.Preload(ctx, []string{"bart"}, slog.New(slog.NewTextHandler(&log, nil)))
			stop()
			if took := time.Since(began); took != after {
				t.Errorf("stopped after %s, want %s", took, after)
			}
			if after == time.Second && log.Len() > 0 {
				t.Errorf("stopping is not a failure: %s", &log)
			}
			// Let what was under way end.
			time.Sleep(time.Hour)
		}
	})
}

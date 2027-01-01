package httpapi_test

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func guestDesk(t *testing.T, st httpapi.State) *desk {
	t.Helper()
	d := &desk{t: t}
	d.h = httpapi.New(httpapi.Config{
		App: &app.App{Now: func() time.Time { return now }, Rules: app.Rules{NoClock: true}},
		Log: slog.New(slog.NewTextHandler(&d.log, nil)), Guest: true,
	}, st)
	return d
}

func TestGuestsWithBoardsThatCannotBeRead(t *testing.T) {
	const want = "Your boards cannot be read. Tell the person who invited you."
	bad := httpapi.State{File: &config.File{}, OpenErr: errors.New("line 3 of config.toml")}
	good := state(t, "[[boards]]\nname = \"home\"\nsystem = \"bart\"\nstop = \"W\"\n", map[string]transit.Provider{"bart": town{}})
	for name, after := range map[string]bool{"from the start": false, "after good ones": true} {
		t.Run(name, func(t *testing.T) {
			d := guestDesk(t, bad)
			if after {
				d = guestDesk(t, good)
				d.h.Set(bad)
			}
			for _, path := range []string{"/departures", "/status"} {
				if w := d.send(http.MethodGet, path, "", nil); !strings.Contains(w.Body.String(), want) {
					t.Errorf("%s: %s", path, w.Body)
				}
			}
		})
	}
}

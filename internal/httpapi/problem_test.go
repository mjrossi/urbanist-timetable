package httpapi_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func TestTimetableOutOfItsPeriod(t *testing.T) {
	starts := &transit.ScheduleError{Date: time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC)}
	ended := &transit.ScheduleError{Date: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), Ended: true}
	down := &transit.Problem{Status: 503, Title: "Service Unavailable", Instance: "https://gtfs.example.org/"}
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"not started":          {starts, `"error":"The agency's timetable starts on January 3, 2027."`},
		"ended":                {ended, `"error":"The agency's timetable ended on December 30, 2026."`},
		"ended, no newer one":  {errors.Join(ended, down), `"error":"The agency's timetable ended on December 30, 2026. gtfs.example.org is unavailable (503 Service Unavailable)."`},
		"live times are shown": {&transit.PartialError{Err: starts}, `"problems":["Some departures may be missing.","The agency's timetable starts on January 3, 2027."]`},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := handler(t, src, map[string]transit.Provider{"town": town{tc.err}, "down": town{}}, nil)
			if _, _, body := get(t, h, "/api/v1/departures?board=home"); !strings.Contains(strings.ReplaceAll(body, `\u0027`, "'"), tc.want) {
				t.Errorf("body %s, want %s", body, tc.want)
			}
		})
	}
}

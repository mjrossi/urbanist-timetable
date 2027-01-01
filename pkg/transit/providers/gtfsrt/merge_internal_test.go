package gtfsrt

import (
	"slices"
	"testing"
	"time"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

func TestEachFeedKeepsItsTime(t *testing.T) {
	p := newTown(t, town).provider(t, false)
	q := transit.Query{StopID: "S", Now: monday8, Window: time.Hour}
	st, err := p.staticFor(t.Context(), q.Now)
	if err != nil {
		t.Fatal(err)
	}
	st, sts, plans, err := p.timetabled(t.Context(), st, q)
	if err != nil {
		t.Fatal(err)
	}
	var feeds []feed
	for i, entity := range [][]byte{
		tripEntity("t1", "20260330", "", 0, stopUpdate(2, "S1", 0, delayOf(120))),
		// The schedule does not have this trip.
		tripEntity("x9", "", "R2", tripNew, stopUpdate(0, "S1", 0, timeOf(at(2026, 3, 30, 8, 30))), stopUpdate(0, "U", 0, timeOf(at(2026, 3, 30, 8, 45)))),
	} {
		f, err := decodeFeed(slices.Concat(bytesField(1, varint(3, uint64(100*(i+1)))), entity))
		if err != nil {
			t.Fatal(err)
		}
		feeds = append(feeds, f)
	}
	deps, used, shown := merge(st, plans, feeds, q)
	for _, f := range feeds {
		deps = append(deps, departures(st, f, q, sts, used, shown)...)
	}
	got := map[string]int64{}
	for _, d := range deps {
		if d.Realtime() {
			got[d.Time().In(lisbon).Format("15:04")] = d.AsOf.Unix()
		} else if !d.AsOf.IsZero() {
			t.Errorf("timetabled departure at %v as of %v", d.Scheduled, d.AsOf)
		}
	}
	if len(got) != 2 || got["08:12"] != 100 || got["08:30"] != 200 {
		t.Errorf("got %v, want 08:12 as of 100 and 08:30 as of 200", got)
	}
}

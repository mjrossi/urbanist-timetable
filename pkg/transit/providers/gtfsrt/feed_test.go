package gtfsrt

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// Builders for hand-made protobuf messages.
func key(num, wt int) []byte { return binary.AppendUvarint(nil, uint64(num<<3|wt)) }

func varint(num int, v uint64) []byte {
	return append(key(num, wireVarint), binary.AppendUvarint(nil, v)...)
}

func bytesField(num int, parts ...[]byte) []byte {
	var body []byte
	for _, p := range parts {
		body = append(body, p...)
	}
	out := key(num, wireBytes)
	out = binary.AppendUvarint(out, uint64(len(body)))
	return append(out, body...)
}

func TestDecodeRejectsBadHeader(t *testing.T) {
	if _, err := decodeFeed(bytesField(1, []byte{0x0b})); err == nil {
		t.Error("decoded a feed with a malformed header")
	}
}

func TestDecodeHandBuilt(t *testing.T) {
	negDelay := int64(-90)
	msg := append(
		bytesField(1, varint(3, 1700000000)), // header.timestamp
		bytesField(2, // entity
			bytesField(1, []byte("e1")), // id
			bytesField(3, // trip_update
				bytesField(1, bytesField(1, []byte("t1")), bytesField(2, []byte("25:10:00")), bytesField(3, []byte("20231114")), varint(4, tripCanceled), bytesField(5, []byte("R")), varint(6, 1)),
				bytesField(2, // stop_time_update
					varint(1, 7),
					bytesField(2, varint(1, uint64(negDelay)), varint(2, 1700000300)),
					bytesField(4, []byte("S1N")),
					varint(5, stopSkipped),
				),
				append(key(9, wireFixed32), 1, 2, 3, 4), // unknown fixed32 field
				append(key(10, wireFixed64), 1, 2, 3, 4, 5, 6, 7, 8),
			),
		)...,
	)
	f, err := decodeFeed(msg)
	if err != nil {
		t.Fatal(err)
	}
	want := feed{at: 1700000000, trips: []tripUpdate{{
		tripID: "t1", routeID: "R", startDate: "20231114", startTime: "25:10:00", direction: 1, relation: tripCanceled,
		stops: []stopTimeUpdate{{stopID: "S1N", seq: 7, hasSeq: true, relation: stopSkipped, arrival: event{time: 1700000300, hasTime: true, delay: -90, hasDelay: true}}},
	}}}
	if diff := cmp.Diff(want, f, cmp.AllowUnexported(feed{}, tripUpdate{}, stopTimeUpdate{}, event{})); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestFeedWithoutATime(t *testing.T) {
	for name, header := range map[string][]byte{
		"none": nil, "zero": varint(3, 0), "negative": varint(3, 1<<63), "past any date": varint(3, 1<<63-1),
	} {
		f, err := decodeFeed(bytesField(1, header))
		if err != nil || !f.asOf().IsZero() {
			t.Errorf("%s: %v, %v", name, f.asOf(), err)
		}
	}
}

func TestDecodeRejectsTruncated(t *testing.T) {
	b, err := os.ReadFile("testdata/bart/realtime.pb")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFeed(b[:len(b)/2]); err == nil {
		t.Error("truncated feed decoded without error")
	}
}

func FuzzDecodeFeed(f *testing.F) {
	for _, path := range []string{"testdata/bart/realtime.pb", "testdata/mta/realtime.pb"} {
		b, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b[:min(len(b), 4096)])
	}
	f.Fuzz(func(_ *testing.T, b []byte) {
		_, _ = decodeFeed(b) // must not panic or hang
	})
}

func TestDecodeSkipsDeletedEntities(t *testing.T) {
	trip := bytesField(3, bytesField(1, bytesField(1, []byte("t1"))))
	msg := append(
		bytesField(2, bytesField(1, []byte("e1")), varint(2, 1), trip),
		bytesField(2, bytesField(1, []byte("e2")), trip, varint(2, 0))...,
	)
	f, err := decodeFeed(msg)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.trips) != 1 {
		t.Errorf("got %d trips, want the one not marked is_deleted", len(f.trips))
	}
}

// A trip on a detour can have two updates: one that names it in modified_trip
// only, and an ordinary one for apps that do not follow detours. Halifax
// Transit sends both.
func TestDecodeModifiedTrips(t *testing.T) {
	update := func(desc ...[]byte) []byte {
		stop := bytesField(2, varint(1, 9), bytesField(4, []byte("S")))
		return bytesField(2, bytesField(1, []byte("e")), bytesField(3, bytesField(1, desc...), stop))
	}
	plain := func(id, date string) []byte {
		return update(bytesField(1, []byte(id)), bytesField(3, []byte(date)))
	}
	modified := func(id, date string) []byte {
		return update(bytesField(7, bytesField(1, []byte("detour")), bytesField(2, []byte(id)), bytesField(3, []byte("08:05:00")), bytesField(4, []byte(date))))
	}
	type trip struct {
		ID, Start, Date string
		HasSeq          bool
	}
	ordinary := trip{ID: "t1", Date: "20261226", HasSeq: true}
	// Its stops are numbered anew along the detour, so the numbers are not
	// the schedule's.
	detour := trip{ID: "t1", Start: "08:05:00", Date: "20261226"}
	tests := map[string]struct {
		msg  [][]byte
		want []trip
	}{
		"copy after the ordinary update":  {[][]byte{plain("t1", "20261226"), modified("t1", "20261226")}, []trip{ordinary}},
		"copy before the ordinary update": {[][]byte{modified("t1", "20261226"), plain("t1", "20261226")}, []trip{ordinary}},
		"start written another way": {
			[][]byte{update(bytesField(1, []byte("t1")), bytesField(2, []byte("8:05:00")), bytesField(3, []byte("20261226"))), modified("t1", "20261226")},
			[]trip{{ID: "t1", Start: "8:05:00", Date: "20261226", HasSeq: true}},
		},
		"no ordinary update": {[][]byte{modified("t1", "20261226")}, []trip{detour}},
		"ordinary update on another day": {
			[][]byte{plain("t1", "20261227"), modified("t1", "20261226")},
			[]trip{{ID: "t1", Date: "20261227", HasSeq: true}, detour},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f, err := decodeFeed(bytes.Join(tt.msg, nil))
			if err != nil {
				t.Fatal(err)
			}
			var got []trip
			for _, tu := range f.trips {
				got = append(got, trip{tu.tripID, tu.startTime, tu.startDate, tu.stops[0].hasSeq})
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("trips mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDepartureRules(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	at := func(mins int) event { return event{time: now.Unix() + int64(mins*60), hasTime: true} }
	f := feed{trips: []tripUpdate{
		{tripID: "new", routeID: "R", relation: tripNew, stops: []stopTimeUpdate{{stopID: "S", departure: at(1)}, {stopID: "T", arrival: at(5)}}},
		{tripID: "dup", routeID: "R", relation: tripDuplicated, stops: []stopTimeUpdate{{stopID: "S", departure: at(2)}, {stopID: "T", arrival: at(6)}}},
		// Arrival-only feeds still give departures at intermediate stops.
		{tripID: "arr", routeID: "R", stops: []stopTimeUpdate{{stopID: "S", arrival: at(3)}, {stopID: "T", arrival: at(7)}}},
		{tripID: "cxl", routeID: "R", relation: tripCanceled, stops: []stopTimeUpdate{{stopID: "S", departure: at(8)}, {stopID: "T", arrival: at(9)}}},
		// Trips ending at S arrive there; they do not depart.
		{tripID: "ends", routeID: "R", stops: []stopTimeUpdate{{stopID: "Q", departure: at(0)}, {stopID: "S", arrival: at(4)}}},
		// Feeds that publish only the next stop give no hint of the end.
		{tripID: "next", routeID: "R", stops: []stopTimeUpdate{{stopID: "S", arrival: at(10)}}},
	}}
	deps := departures(nil, f, transit.Query{StopID: "S", Now: now, Window: time.Hour}, nil, nil, map[prediction]bool{})
	var got []string
	for _, d := range deps {
		got = append(got, string(d.Status))
	}
	want := []string{"added", "added", "scheduled", "canceled", "scheduled"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("statuses mismatch (-want +got):\n%s", diff)
	}
}

package gtfsrt

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"time"
)

// This file decodes the parts of a GTFS-Realtime FeedMessage that departure
// boards need, its TripUpdates, straight from the protobuf wire format.
// Unknown fields, including agency extensions, are skipped.
// Field numbers follow gtfs-realtime.proto:
// https://gtfs.org/documentation/realtime/proto/

// Trip schedule relationships (TripDescriptor.ScheduleRelationship).
const (
	tripAdded      = 1
	tripCanceled   = 3
	tripDuplicated = 6
	tripDeleted    = 7
	// tripNew replaces the deprecated tripAdded in current feeds.
	tripNew = 8
)

// Stop schedule relationships (StopTimeUpdate.ScheduleRelationship).
const (
	stopSkipped = 1
	stopNoData  = 2
)

type feed struct {
	// at is when the feed was made, in Unix seconds, or 0 when it does not say.
	at    int64
	trips []tripUpdate
}

// maxTime is the end of the year 9999, the last that JSON can hold.
const maxTime = 253402300799

// asOf is when the feed was made, or zero.
func (f feed) asOf() time.Time {
	if f.at <= 0 || f.at > maxTime {
		return time.Time{}
	}
	return time.Unix(f.at, 0)
}

type tripUpdate struct {
	tripID  string
	routeID string
	// startDate is the trip's service day as YYYYMMDD, or empty.
	startDate string
	// startTime and direction identify the trip, with routeID and
	// startDate, in feeds that leave tripID out, such as HSL's.
	startTime string
	direction int // -1 when absent
	// detour is set on the update that a detoured trip, named by
	// modified_trip, has beside its ordinary one.
	detour   bool
	relation int
	stops    []stopTimeUpdate
}

type stopTimeUpdate struct {
	stopID string
	// seq is the stop_sequence, valid when hasSeq.
	seq       uint32
	hasSeq    bool
	relation  int
	arrival   event
	departure event
}

type event struct {
	time     int64
	hasTime  bool
	delay    int32
	hasDelay bool
}

func decodeFeed(b []byte) (feed, error) {
	var f feed
	err := fields(b, func(num, wt int, _ uint64, data []byte) error {
		switch {
		case num == 1 && wt == wireBytes: // header
			// A malformed one means the body is not a feed.
			return fields(data, func(num, wt int, v uint64, _ []byte) error {
				if num == 3 && wt == wireVarint { // timestamp
					f.at = int64(v)
				}
				return nil
			})
		case num == 2 && wt == wireBytes: // entity
			var (
				tu      tripUpdate
				hasTrip bool
				deleted bool
			)
			err := fields(data, func(num, wt int, v uint64, data []byte) error {
				switch {
				case num == 2 && wt == wireVarint: // is_deleted
					deleted = v != 0
				case num == 3 && wt == wireBytes: // trip_update
					var err error
					tu, err = decodeTripUpdate(data)
					hasTrip = true
					return err
				}
				return nil
			})
			if err != nil {
				return err
			}
			// is_deleted is only set in differential feeds.
			if hasTrip && !deleted {
				f.trips = append(f.trips, tu)
			}
		}
		return nil
	})
	if err != nil {
		return feed{}, fmt.Errorf("decode GTFS-RT feed: %w", err)
	}
	f.foldDetours()
	return f, nil
}

// foldDetours leaves a detour's update only what the ordinary updates lack.
// GTFS-RT asks feeds to send both, the ordinary one for apps that do not apply
// detours to the schedule, as this one does not; but only the detour's lists
// temporary stops. Without an ordinary update, the detour's stands in for it.
func (f *feed) foldDetours() {
	type call struct {
		stop string
		time int64
	}
	ordinary := map[string][]tripUpdate{}
	calls := map[call]bool{}
	for _, tu := range f.trips {
		if tu.detour {
			continue
		}
		ordinary[tu.tripID] = append(ordinary[tu.tripID], tu)
		for _, stu := range tu.stops {
			if t, ok := stu.time(); ok {
				calls[call{stu.stopID, t}] = true
			}
		}
	}
	trips := f.trips[:0]
	for _, tu := range f.trips {
		if !tu.detour {
			trips = append(trips, tu)
			continue
		}
		i := slices.IndexFunc(ordinary[tu.tripID], tu.sameRun)
		if i < 0 {
			tu.detour = false
			trips = append(trips, tu)
			continue
		}
		own := ordinary[tu.tripID][i]
		if own.relation == tripCanceled || own.relation == tripDeleted {
			continue
		}
		listed := map[string]bool{}
		for _, stu := range own.stops {
			listed[stu.stopID] = true
		}
		adds := false
		for k := range tu.stops {
			stu := &tu.stops[k]
			t, ok := stu.time()
			// Halifax gives some detours the stops of the vehicle's next
			// trip, so calls holds those of every trip.
			if !ok || listed[stu.stopID] || calls[call{stu.stopID, t}] {
				// Skipped, not removed, so that the last stop stays last.
				stu.relation = stopSkipped
				continue
			}
			adds = true
		}
		if adds {
			trips = append(trips, tu)
		}
	}
	f.trips = trips
}

// sameRun reports whether tu and o can be the same run of one trip: on one
// day and, for a frequency trip, with one start.
func (tu tripUpdate) sameRun(o tripUpdate) bool {
	if tu.startDate != "" && o.startDate != "" && tu.startDate != o.startDate {
		return false
	}
	a, okA := parseClock(tu.startTime)
	b, okB := parseClock(o.startTime)
	return !okA || !okB || a == b
}

// time is the predicted departure, or arrival where that is all there is.
func (s stopTimeUpdate) time() (int64, bool) {
	if s.departure.hasTime {
		return s.departure.time, true
	}
	return s.arrival.time, s.arrival.hasTime
}

func decodeTripUpdate(b []byte) (tripUpdate, error) {
	tu := tripUpdate{direction: -1}
	var modified tripUpdate
	err := fields(b, func(num, wt int, _ uint64, data []byte) error {
		if wt != wireBytes {
			return nil
		}
		switch num {
		case 1: // trip
			return fields(data, func(num, wt int, v uint64, data []byte) error {
				switch {
				case num == 1 && wt == wireBytes:
					tu.tripID = string(data)
				case num == 2 && wt == wireBytes:
					tu.startTime = string(data)
				case num == 6 && wt == wireVarint:
					tu.direction = int(v)
				case num == 3 && wt == wireBytes:
					tu.startDate = string(data)
				case num == 4 && wt == wireVarint:
					tu.relation = int(v)
				case num == 5 && wt == wireBytes:
					tu.routeID = string(data)
				case num == 7 && wt == wireBytes:
					var err error
					modified, err = decodeModifiedTrip(data)
					return err
				}
				return nil
			})
		case 2: // stop_time_update
			stu, err := decodeStopTimeUpdate(data)
			if err != nil {
				return err
			}
			tu.stops = append(tu.stops, stu)
		}
		return nil
	})
	if tu.tripID == "" && modified.tripID != "" {
		tu.tripID, tu.startTime, tu.startDate, tu.detour = modified.tripID, modified.startTime, modified.startDate, true
		for i := range tu.stops {
			// Stops are numbered anew along the detour, so the numbers do
			// not find them in the schedule.
			tu.stops[i].hasSeq = false
		}
	}
	return tu, err
}

// decodeModifiedTrip reads the trip that a ModifiedTripSelector names.
func decodeModifiedTrip(b []byte) (tripUpdate, error) {
	var tu tripUpdate
	err := fields(b, func(num, wt int, _ uint64, data []byte) error {
		if wt != wireBytes {
			return nil
		}
		switch num {
		case 2: // affected_trip_id
			tu.tripID = string(data)
		case 3:
			tu.startTime = string(data)
		case 4:
			tu.startDate = string(data)
		}
		return nil
	})
	return tu, err
}

func decodeStopTimeUpdate(b []byte) (stopTimeUpdate, error) {
	var s stopTimeUpdate
	err := fields(b, func(num, wt int, v uint64, data []byte) error {
		var err error
		switch {
		case num == 1 && wt == wireVarint:
			s.seq, s.hasSeq = uint32(v), true
		case num == 2 && wt == wireBytes:
			s.arrival, err = decodeEvent(data)
		case num == 3 && wt == wireBytes:
			s.departure, err = decodeEvent(data)
		case num == 4 && wt == wireBytes:
			s.stopID = string(data)
		case num == 5 && wt == wireVarint:
			s.relation = int(v)
		}
		return err
	})
	return s, err
}

func decodeEvent(b []byte) (event, error) {
	var e event
	err := fields(b, func(num, wt int, v uint64, _ []byte) error {
		switch {
		case num == 1 && wt == wireVarint:
			// int32 fields encode negative values as 64-bit two's complement.
			e.delay, e.hasDelay = int32(int64(v)), true
		case num == 2 && wt == wireVarint:
			e.time, e.hasTime = int64(v), true
		}
		return nil
	})
	return e, err
}

// Protobuf wire types.
const (
	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

var errTruncated = errors.New("truncated message")

// fields calls fn for each field in a protobuf message. Varints arrive in
// v; length-delimited fields in data, which aliases b.
func fields(b []byte, fn func(num, wt int, v uint64, data []byte) error) error {
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return errTruncated
		}
		b = b[n:]
		num, wt := int(key>>3), int(key&7)
		if num == 0 {
			return errors.New("field number 0")
		}
		var v uint64
		var data []byte
		switch wt {
		case wireVarint:
			v, n = binary.Uvarint(b)
			if n <= 0 {
				return errTruncated
			}
			b = b[n:]
		case wireFixed64:
			if len(b) < 8 {
				return errTruncated
			}
			b = b[8:]
		case wireFixed32:
			if len(b) < 4 {
				return errTruncated
			}
			b = b[4:]
		case wireBytes:
			l, n := binary.Uvarint(b)
			if n <= 0 || l > uint64(len(b)-n) {
				return errTruncated
			}
			data = b[n : n+int(l)]
			b = b[n+int(l):]
		default:
			// Groups (3, 4) are deprecated and not used by GTFS-RT.
			return fmt.Errorf("unsupported wire type %d", wt)
		}
		if err := fn(num, wt, v, data); err != nil {
			return err
		}
	}
	return nil
}

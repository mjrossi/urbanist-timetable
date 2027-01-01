package gtfsrt

import (
	"archive/zip"
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/internal/upstream"
)

// static is the part of a GTFS schedule feed kept in memory: line names and
// colors, stop names and stations, trips, and the calendar. stop_times.txt
// is far too large to keep (1.1 GB for HSL), so a timetable reads it from
// zr for the stops that are asked for.
type static struct {
	routes map[string]transit.Line
	stops  map[string]stopInfo
	// stopIDs lists stop IDs by stopInfo.idx.
	stopIDs []string
	trips   map[string]tripInfo
	// ownRoutes holds the routes with trips, when the realtime feeds are shared
	// with other systems; nil otherwise. routes.txt does not tell: each of New
	// York's bus schedules lists nearly every route of the city.
	ownRoutes map[string]bool
	// loc is the agency's time zone, which schedule times count in.
	loc *time.Location
	// zoned is true when the schedule names loc; it is UTC otherwise.
	zoned bool
	// stopZones holds the zones of stops that name their own.
	stopZones map[string]*time.Location
	services  map[string]*service
	freqs     map[string][]frequency
	coverage  coverage
	// publisher is feed_info.txt's, and agencies the distinct names in
	// agency.txt.
	publisher string
	agencies  []string
	// zr is the schedule zip, or nil once it cannot be read again.
	zr *zip.Reader
	// tt is nil when the schedule's stop times cannot be read.
	tt *timetable
	// file holds zr's data until the provider adopts the schedule.
	file io.Closer
	// cached is true when file is in the cache directory.
	cached bool
	// checked is when the cached schedule was last downloaded or checked
	// with the server, by any process sharing the cache; zero when uncached.
	checked time.Time
	// src is the cache file the schedule was read from, nil when uncached.
	src os.FileInfo
	// until is when a newer schedule, already downloaded, replaces this one;
	// zero when there is none.
	until time.Time
	// revalidatable is true once the server has answered that the schedule
	// has not changed, so checking it costs little. Sending validators is
	// not enough: some servers send a new ETag with every response.
	revalidatable bool
}

// release closes the schedule's file, if it still holds one.
func (s *static) release() {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
}

// keepOwnRoutes fills ownRoutes.
func (s *static) keepOwnRoutes() {
	s.ownRoutes = map[string]bool{}
	for _, t := range s.trips {
		s.ownRoutes[t.routeID] = true
	}
}

// foreign reports whether tu is another system's trip in a shared feed.
func (s *static) foreign(tu tripUpdate) bool {
	if s == nil || s.ownRoutes == nil {
		return false
	}
	_, known := s.trips[tu.tripID]
	return !known && !s.ownRoutes[tu.routeID]
}

type stopInfo struct {
	name   string
	parent string
	idx    int32
	// platform is where trips stop, unlike a station or an entrance.
	platform bool
	// platforms counts a station's platforms.
	platforms int32
}

type tripInfo struct {
	routeID   string
	headsign  string
	serviceID string
	direction int8 // -1 when unknown
	// idx numbers trips in file order, for per-trip slices during a scan.
	idx int32
}

func parseStatic(r io.ReaderAt, size int64) (*static, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("open GTFS zip: %w", err)
	}
	s := &static{
		routes: map[string]transit.Line{}, stops: map[string]stopInfo{}, trips: map[string]tripInfo{},
		services: map[string]*service{}, freqs: map[string][]frequency{}, zr: zr,
		stopZones: map[string]*time.Location{},
	}
	// Large feeds have hundreds of thousands of trips but few distinct
	// routes and headsigns (HSL: 444,000 trips, about 300 headsigns), so
	// those are stored once.
	in := interner{}

	err = readTable(zr, "routes.txt", func(r row) {
		id := in.get(r.get("route_id"))
		short := cmp.Or(r.get("route_short_name"), r.get("route_long_name"))
		s.routes[id] = transit.Line{ID: id, ShortName: strings.Clone(short), Color: transit.NormalizeColor(r.get("route_color")), Mode: modeFor(r.get("route_type"))}
	})
	if err != nil {
		return nil, err
	}
	zoneNames := map[string]*time.Location{}
	err = readTable(zr, "stops.txt", func(r row) {
		id := strings.Clone(r.get("stop_id"))
		if _, dup := s.stops[id]; dup {
			return
		}
		s.stops[id] = stopInfo{name: in.get(r.get("stop_name")), parent: in.get(r.get("parent_station")), idx: int32(len(s.stopIDs)), platform: cmp.Or(r.get("location_type"), "0") == "0"}
		s.stopIDs = append(s.stopIDs, id)
		if z := r.get("stop_timezone"); z != "" {
			loc, seen := zoneNames[z]
			if !seen {
				loc, _ = upstream.Zone(z)
				zoneNames[strings.Clone(z)] = loc
			}
			if loc != nil {
				s.stopZones[id] = loc
			}
		}
	})
	if err != nil {
		return nil, err
	}
	for _, id := range s.stopIDs {
		info := s.stops[id]
		if station, ok := s.stops[info.parent]; ok && info.platform {
			station.platforms++
			s.stops[info.parent] = station
		}
	}
	err = readTable(zr, "trips.txt", func(r row) {
		id := strings.Clone(r.get("trip_id"))
		if _, dup := s.trips[id]; dup {
			return
		}
		s.trips[id] = tripInfo{
			routeID: in.get(r.get("route_id")), headsign: in.get(r.get("trip_headsign")),
			serviceID: in.get(r.get("service_id")), direction: direction(r.get("direction_id")), idx: int32(len(s.trips)),
		}
	})
	if err != nil {
		return nil, err
	}

	// The rest is only needed for timetabled trips. GTFS requires agency.txt
	// and one of the calendar files, but a schedule without them still names
	// lines and stops, so they are optional here.
	err = readOptionalTable(zr, "agency.txt", func(r row) {
		if name := r.get("agency_name"); name != "" && !slices.Contains(s.agencies, name) {
			s.agencies = append(s.agencies, strings.Clone(name))
		}
	})
	if err != nil {
		return nil, err
	}
	if s.loc, s.zoned, err = readZone(zr); err != nil {
		return nil, err
	}
	if err := readServices(zr, s.services, in); err != nil {
		return nil, err
	}
	err = readOptionalTable(zr, "frequencies.txt", func(r row) {
		start, ok1 := parseClock(r.get("start_time"))
		end, ok2 := parseClock(r.get("end_time"))
		headway, err := strconv.Atoi(r.get("headway_secs"))
		if !ok1 || !ok2 || err != nil || headway <= 0 || end <= start {
			return
		}
		id := in.get(r.get("trip_id"))
		s.freqs[id] = append(s.freqs[id], frequency{start: start, end: end, headway: int32(headway)})
	})
	if err != nil {
		return nil, err
	}
	if s.coverage, err = readCoverage(zr, s.services); err != nil {
		return nil, err
	}
	err = readOptionalTable(zr, "feed_info.txt", func(r row) {
		s.publisher = cmp.Or(s.publisher, strings.Clone(r.get("feed_publisher_name")))
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// readZone returns the first valid time zone in agency.txt, or UTC and false.
func readZone(zr *zip.Reader) (*time.Location, bool, error) {
	loc, ok := time.UTC, false
	err := readOptionalTable(zr, "agency.txt", func(r row) {
		if !ok {
			if z, valid := upstream.Zone(r.get("agency_timezone")); valid {
				loc, ok = z, true
			}
		}
	})
	return loc, ok, err
}

// readCoverageOnly reads a schedule's coverage and time zone without its
// routes, stops and trips, for judging a cached schedule that is not in use.
func readCoverageOnly(r io.ReaderAt, size int64) (coverage, *time.Location, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return coverage{}, nil, fmt.Errorf("open GTFS zip: %w", err)
	}
	loc, _, err := readZone(zr)
	if err != nil {
		return coverage{}, nil, err
	}
	services := map[string]*service{}
	if err := readServices(zr, services, interner{}); err != nil {
		return coverage{}, nil, err
	}
	c, err := readCoverage(zr, services)
	return c, loc, err
}

// hasTimetable reports whether the schedule can give timetabled trips: it
// has a calendar and stop times.
func (s *static) hasTimetable() bool {
	if s.zr == nil || len(s.services) == 0 {
		return false
	}
	_, err := fs.Stat(s.zr, "stop_times.txt")
	return err == nil
}

func direction(s string) int8 {
	switch s {
	case "0":
		return 0
	case "1":
		return 1
	}
	return -1
}

// modeFor maps a GTFS route_type, as text, to a mode.
func modeFor(routeType string) transit.Mode {
	t, err := strconv.Atoi(strings.TrimSpace(routeType))
	if err != nil {
		return transit.ModeOther
	}
	return transit.ModeForRouteType(t)
}

// interner returns one shared copy of each distinct string. Strings read
// from encoding/csv share one allocation per record, so keeping any field
// would otherwise keep its whole line alive.
type interner map[string]string

func (in interner) get(s string) string {
	if v, ok := in[s]; ok {
		return v
	}
	v := strings.Clone(s)
	in[v] = v
	return v
}

type row struct {
	header map[string]int
	values []string
}

func (r row) get(col string) string {
	i, ok := r.header[col]
	if !ok || i >= len(r.values) {
		return ""
	}
	return strings.TrimSpace(r.values[i])
}

// readOptionalTable is readTable for a table the schedule may leave out.
func readOptionalTable(zr *zip.Reader, name string, fn func(row)) error {
	if _, err := fs.Stat(zr, name); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return readTable(zr, name, fn)
}

// readTable streams a CSV table from the zip. A missing table is an error:
// routes, stops and trips are all required by GTFS.
func readTable(zr *zip.Reader, name string, fn func(row)) error {
	f, err := zr.Open(name)
	if err != nil {
		return fmt.Errorf("GTFS %s: %w", name, err)
	}
	defer f.Close()
	cr := csv.NewReader(f)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	cr.ReuseRecord = true
	head, err := cr.Read()
	if err != nil {
		return fmt.Errorf("GTFS %s header: %w", name, err)
	}
	header := make(map[string]int, len(head))
	for i, h := range head {
		// Some producers start files with a UTF-8 byte order mark.
		header[strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF"))] = i
	}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("GTFS %s: %w", name, err)
		}
		fn(row{header: header, values: rec})
	}
}

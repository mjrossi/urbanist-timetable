// Package gtfsrt is the generic provider for any agency that publishes a
// GTFS schedule feed, GTFS-Realtime TripUpdates, or both. It serves
// agencies through configuration alone, so they need no code of their own.
//
// The static feed supplies line names and colors, station structure,
// headsigns and the timetable; the realtime feeds supply predictions. Trips
// in the timetable are shown with their prediction when a feed has one and
// at their scheduled time otherwise, so a board is not empty while no
// vehicle is near. Either feed may be left out: realtime only, or a
// schedule alone for agencies that publish no TripUpdates.
package gtfsrt

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/internal/upstream"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/registry"
)

// Name is the provider type in configuration.
const Name = "gtfsrt"

const (
	staticTTL = 24 * time.Hour
	// staticRetry spaces out schedule downloads after a failure; each one
	// can be hundreds of megabytes.
	staticRetry = 15 * time.Minute
	// outOfRangeRecheck is how often a schedule outside its coverage is
	// checked for a new one.
	outOfRangeRecheck = time.Hour
	// nextWait is how long a query waits for a schedule that is due to be read
	// from disk, which takes seconds for the largest.
	nextWait = 10 * time.Second
	// unusedGrace is how long a cached schedule that has ended is kept
	// after a process last used it.
	unusedGrace = 7 * 24 * time.Hour
	// feedTTL lets boards on the same feed share one download per poll.
	feedTTL = 15 * time.Second
	// The schedule is far larger than a feed: about 100 MB for large
	// agencies, which slow links need minutes to download.
	staticTimeout = 10 * time.Minute
	feedTimeout   = 30 * time.Second
	maxStaticBody = 512 << 20
	maxFeedBody   = 64 << 20
)

// Config is the provider's configuration block.
type Config struct {
	// StaticURL is the GTFS schedule zip. Optional, but without it lines
	// show as bare route IDs and destinations as stop IDs.
	StaticURL string `toml:"static_url"`
	// RealtimeURLs are GTFS-RT TripUpdates feeds. Agencies that split
	// their network across feeds, like the New York subway, list several.
	// Optional with a StaticURL, which then gives scheduled times only.
	RealtimeURLs []string `toml:"realtime_urls"`
	// Timetable shows trips from the schedule that no feed predicts, at
	// their scheduled time. Unset means true. Turn it off for agencies whose
	// realtime trips do not match their schedule's; otherwise their lines
	// show realtime trips only, with a warning.
	Timetable *bool `toml:"timetable"`
	// SharedRealtime says that the realtime feeds carry other systems' trips
	// too, as New York's buses share one feed, and leaves out trips on routes
	// that this schedule has no trips of.
	SharedRealtime bool `toml:"shared_realtime"`
	// Headers are sent with every request, for feeds that need an API key.
	Headers map[string]string `toml:"headers"`
	// APIKey is added to every realtime URL as the APIKeyParam query
	// parameter, for feeds that take their key in the URL. It lets a catalog
	// system name the parameter while the key comes from the environment.
	APIKey      string `toml:"api_key"`
	APIKeyParam string `toml:"api_key_param"`
}

// Provider reads one agency's feeds. It is safe for concurrent use: boards
// sharing a provider share one download of each feed.
type Provider struct {
	cfg   Config
	http  *http.Client
	clock func() time.Time

	cacheDir string
	log      *slog.Logger
	// schedule is nil without a static_url.
	schedule *upstream.Cache[*static]
	// feeds holds one cache per realtime URL. Failures are cached for
	// feedTTL too, so boards sharing a failing feed do not each retry it.
	feeds map[string]*upstream.Cache[feed]

	// next waits for its start without the cache directory. Only loads of
	// schedule use it, and those run one at a time.
	next *nextSchedule

	mu sync.Mutex
	// current is the latest schedule, whose timetable is closed when a newer
	// one replaces it.
	current *static
	// warnedUnmatched is set once a mismatch between the feeds' trips and
	// the schedule's has been logged.
	warnedUnmatched atomic.Bool
}

// A method that does not match its interface would turn a feature off.
var (
	_ transit.Provider      = (*Provider)(nil)
	_ transit.StopSearcher  = (*Provider)(nil)
	_ transit.StopNamer     = (*Provider)(nil)
	_ transit.StopTimezoner = (*Provider)(nil)
	_ transit.StopLiner     = (*Provider)(nil)
	_ transit.Publisher     = (*Provider)(nil)
)

// Register adds the provider to r, built with opts.
func Register(r *registry.Registry, opts ...Option) {
	registry.RegisterConfig(r, Name, func(cfg Config) (*Provider, error) { return New(cfg, nil, opts...) })
}

// New validates cfg and returns a provider. A nil client gets a default;
// requests are bounded by per-request timeouts either way.
func New(cfg Config, client *http.Client, opts ...Option) (*Provider, error) {
	if len(cfg.RealtimeURLs) == 0 && cfg.StaticURL == "" {
		return nil, errors.New("give static_url, realtime_urls (GTFS-RT TripUpdates), or both")
	}
	if len(cfg.RealtimeURLs) == 0 && cfg.Timetable != nil && !*cfg.Timetable {
		return nil, errors.New("timetable = false needs realtime_urls, or nothing is left to show")
	}
	if cfg.SharedRealtime && (len(cfg.RealtimeURLs) == 0 || cfg.StaticURL == "") {
		return nil, errors.New("shared_realtime needs static_url and realtime_urls: the schedule tells which live trips to show")
	}
	if cfg.StaticURL != "" {
		if _, err := upstream.HTTPURL("static_url", cfg.StaticURL); err != nil {
			return nil, err
		}
	}
	if (cfg.APIKey == "") != (cfg.APIKeyParam == "") {
		return nil, errors.New("set api_key and api_key_param together, or neither")
	}
	if cfg.APIKey != "" && len(cfg.RealtimeURLs) == 0 {
		return nil, errors.New("api_key is sent to realtime_urls, and there are none")
	}
	// A copy, so the caller's slice keeps the URLs without the key.
	cfg.RealtimeURLs = slices.Clone(cfg.RealtimeURLs)
	for i, raw := range cfg.RealtimeURLs {
		u, err := upstream.HTTPURL(fmt.Sprintf("realtime_urls[%d]", i), raw)
		if err != nil {
			return nil, err
		}
		if cfg.APIKey != "" {
			// Appended rather than re-encoded: url.Values would drop pairs
			// holding ';' and reorder the rest, changing the request.
			if u.RawQuery != "" {
				u.RawQuery += "&"
			}
			u.RawQuery += url.QueryEscape(cfg.APIKeyParam) + "=" + url.QueryEscape(cfg.APIKey)
			cfg.RealtimeURLs[i] = u.String()
		}
	}
	if client == nil {
		client = &http.Client{}
	}
	client = upstream.KeepHeadersOnHost(client, slices.Collect(maps.Keys(cfg.Headers))...)
	p := &Provider{cfg: cfg, http: client, clock: time.Now, log: slog.New(slog.DiscardHandler), feeds: map[string]*upstream.Cache[feed]{}}
	for _, o := range opts {
		o(p)
	}
	if cfg.StaticURL != "" {
		// A large schedule can take minutes to download, longer than a
		// board's app lifetime, so stale data is refreshed in the
		// background.
		p.schedule = upstream.NewCacheAt(upstream.Policy{TTL: staticTTL, Retry: staticRetry, Background: true, Timeout: staticTimeout}, p.loadStatic).
			ExpireWith(scheduleExpires)
	}
	for _, u := range cfg.RealtimeURLs {
		p.feeds[u] = upstream.NewCache(upstream.Policy{TTL: feedTTL, Retry: feedTTL, Timeout: feedTimeout}, func(ctx context.Context) (feed, error) {
			return p.fetchFeed(ctx, u)
		})
	}
	return p, nil
}

// Departures implements transit.Provider. q.StopID may be a platform or a
// parent station, in which case departures from all its platforms are
// returned.
// When the schedule and every feed have loaded, a stop in none of them is
// transit.ErrUnknownStop.
//
// When some realtime feeds fail, departures from the rest come back with a
// *transit.PartialError, unless a failed feed is the only one known to
// serve the stop and the timetable cannot stand in for it; showing its
// departures as missing would mislead. A failed schedule download also
// gives a partial result, with bare IDs if no earlier schedule is cached.
func (p *Provider) Departures(ctx context.Context, q transit.Query) ([]transit.Departure, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	st, staticErr := p.staticFor(ctx, q.Now)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	feeds, problems, servedByOK, servedByFailed, err := p.readFeeds(ctx, st, q)
	if err != nil {
		return nil, err
	}
	st, sts, plans, ttErr := p.timetabled(ctx, st, q)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o := outcome{
		realtime: len(p.cfg.RealtimeURLs) > 0, schedule: st != nil, scheduleErr: staticErr,
		feedsLoaded: len(feeds), feedProblems: problems, servedByOK: servedByOK, servedByFailed: servedByFailed,
		hasTimes: len(sts) > 0, planned: len(plans), timetableErr: ttErr,
	}
	if st != nil {
		_, o.stopKnown = st.stops[q.StopID]
		o.noTimetable = st.tt == nil
		o.outOfRange = st.coverage.outOfRange(q.Now, st.loc)
	}
	if err := o.failure(q.StopID); err != nil {
		return nil, err
	}

	out, used, shown := merge(st, plans, feeds, q)
	var live []transit.Departure
	for _, f := range feeds {
		live = append(live, departures(st, f, q, sts, used, shown)...)
	}
	if dup := duplicatedLines(out, live); len(dup) > 0 {
		out = slices.DeleteFunc(out, func(d transit.Departure) bool { return dup[d.Line.ID] && !d.Realtime() })
		if !p.warnedUnmatched.Swap(true) {
			p.log.WarnContext(ctx, "realtime trips do not match the schedule's, so lines with realtime trips show only those; set timetable = false to show realtime trips only",
				slog.String("stop", q.StopID), slog.Any("lines", slices.Sorted(maps.Keys(dup))))
		}
	}
	out = append(out, live...)
	transit.SortByTime(out)
	if partial := o.problems(); len(partial) > 0 {
		return out, &transit.PartialError{Err: errors.Join(partial...)}
	}
	return out, nil
}

// outcome is what Departures learned while reading a query's sources.
type outcome struct {
	realtime     bool // realtime_urls are configured
	schedule     bool // a schedule, current or earlier, is loaded
	scheduleErr  error
	feedsLoaded  int
	feedProblems []error
	// servedByOK and servedByFailed report whether a feed that loaded, or
	// one that failed, is known to serve the stop.
	servedByOK, servedByFailed bool
	hasTimes                   bool // the timetable has stop times at the stop
	planned                    int  // timetabled trips in the query's window
	stopKnown                  bool // the schedule has the stop
	timetableErr               error
	noTimetable                bool // the schedule has no timetable
	// outOfRange is a *transit.ScheduleError when the query falls outside the
	// schedule's coverage.
	outOfRange error
}

// failure returns the error to give instead of departures, or nil when
// departures can be shown. Where a source that could not be read is the only
// one for the stop, an empty board would claim there are no departures.
func (o outcome) failure(stop string) error {
	switch {
	case !o.schedule && o.scheduleErr != nil && !o.realtime:
		return o.scheduleErr
	case !o.hasTimes && o.realtime && (o.feedsLoaded == 0 || o.servedByFailed && !o.servedByOK):
		return errors.Join(append(slices.Clone(o.feedProblems), o.timetableErr)...)
	// Only a complete answer can tell a stop does not exist: the schedule
	// and every feed loaded, the schedule lacks it and no trip stops there.
	case o.schedule && o.scheduleErr == nil && len(o.feedProblems) == 0 && !o.servedByOK && !o.hasTimes && !o.stopKnown:
		return fmt.Errorf("%w %q", transit.ErrUnknownStop, stop)
	case o.schedule && !o.realtime && o.timetableErr != nil:
		return errors.Join(o.timetableErr, o.scheduleErr)
	case o.schedule && !o.realtime && o.noTimetable:
		return errors.Join(fmt.Errorf("%s: %w", Name, errNoTimetable), o.scheduleErr)
	case o.schedule && !o.realtime && o.planned == 0 && o.outOfRange != nil:
		return errors.Join(o.outOfRange, o.scheduleErr)
	}
	return nil
}

// problems lists what went wrong without stopping departures being shown.
func (o outcome) problems() []error {
	out := slices.Clone(o.feedProblems)
	for _, err := range []error{o.scheduleErr, o.timetableErr, o.outOfRange} {
		if err != nil {
			out = append(out, err)
		}
	}
	return out
}

// readFeeds gets every realtime feed, and reports whether one that loaded,
// or one that failed, is known to serve q.StopID. It fails only when ctx
// ends; a feed's failure is one of the problems.
func (p *Provider) readFeeds(ctx context.Context, st *static, q transit.Query) (feeds []feed, problems []error, servedByOK, servedByFailed bool, err error) {
	for _, u := range p.cfg.RealtimeURLs {
		// On failure, f is the last feed that decoded, or empty if none has.
		f, err := p.feeds[u].Get(ctx, q.Now)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, false, false, ctx.Err()
			}
			problems = append(problems, err)
			servedByFailed = servedByFailed || f.serves(st, q.StopID)
			continue
		}
		servedByOK = servedByOK || f.serves(st, q.StopID)
		feeds = append(feeds, f)
	}
	return feeds, problems, servedByOK, servedByFailed, nil
}

// timetabled returns all stop times at q.StopID and the trips they plan around
// the query's window, with the schedule they came from, which a refresh may
// have replaced.
func (p *Provider) timetabled(ctx context.Context, st *static, q transit.Query) (*static, []stopTime, []planned, error) {
	if st == nil || st.tt == nil || !p.timetableOn() {
		return st, nil, nil, nil
	}
	// Trips are looked for from a while before q.Now, since a late one can
	// still be ahead, and a little after the window for early ones.
	from, to := q.Now.Add(-maxDelay), q.Now.Add(q.Window+maxEarly)
	st, sts, err := p.stopTimes(ctx, st, q.StopID)
	if err != nil {
		return st, nil, nil, fmt.Errorf("timetable: %w", err)
	}
	plans := st.planned(sts, from, to)
	return st, sts, plans, nil
}

// stopTimes reads id's stop times from st's timetable, or from the current
// schedule's when a refresh replaced st during the read, and returns the
// schedule they came from.
func (p *Provider) stopTimes(ctx context.Context, st *static, id string) (*static, []stopTime, error) {
	sts, err := st.tt.stopTimes(ctx, id)
	if errors.Is(err, errTimetableClosed) {
		if cur := p.currentStatic(); cur != st && cur.tt != nil {
			st = cur
			sts, err = st.tt.stopTimes(ctx, id)
		}
	}
	return st, sts, err
}

// SearchStops implements transit.StopSearcher using the schedule's stops.
// Platforms with a parent station are left out unless searched by ID, theirs
// or the station's, so a station appears once; boards on a station see all
// its platforms. Stations come first.
func (p *Provider) SearchStops(ctx context.Context, search string) ([]transit.Stop, error) {
	if p.cfg.StaticURL == "" {
		return nil, fmt.Errorf("%s: stop search needs static_url", Name)
	}
	st, err := p.staticFor(ctx, p.clock())
	if st == nil {
		if err == nil {
			err = ctx.Err()
		}
		// Download errors name the provider already, as "schedule: gtfsrt:
		// GET ...".
		return nil, fmt.Errorf("stop search: %w", err)
	}
	search = strings.TrimSpace(search)
	if _, ok := st.stops[search]; ok {
		return st.withPlatforms(search), nil
	}
	// In another case, an ID may be meant as a word: "mont" is a BART
	// station's ID, and part of the names of others.
	var byID []transit.Stop
	if i := slices.IndexFunc(st.stopIDs, func(id string) bool { return strings.EqualFold(id, search) }); i >= 0 {
		byID = st.withPlatforms(st.stopIDs[i])
	}
	listed := map[string]bool{}
	for _, s := range byID {
		listed[s.ID] = true
	}
	var out []transit.Stop
	for id, info := range st.stops {
		// A platform stands for its station, which may be named otherwise.
		if station, ok := st.stops[info.parent]; ok && station.name != "" {
			if !info.platform || listed[info.parent] {
				continue
			}
			if transit.MatchesSearch(info.name, search) {
				listed[info.parent] = true
				out = append(out, station.stop(info.parent))
			}
			continue
		}
		if !listed[id] && transit.MatchesSearch(info.name, search) {
			listed[id] = true
			out = append(out, info.stop(id))
		}
	}
	slices.SortFunc(out, func(a, b transit.Stop) int {
		if a.Station != b.Station {
			if a.Station {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return append(byID, out...), nil
}

func (i stopInfo) stop(id string) transit.Stop {
	return transit.Stop{ID: id, Name: i.name, Station: i.platforms > 1}
}

// withPlatforms is the stop with the given ID, then its platforms if it is a
// station.
func (s *static) withPlatforms(id string) []transit.Stop {
	out := []transit.Stop{s.stops[id].stop(id)}
	if !out[0].Station {
		return out
	}
	for _, child := range s.stopIDs {
		if info := s.stops[child]; info.parent == id && info.platform {
			out = append(out, info.stop(child))
		}
	}
	slices.SortFunc(out[1:], func(a, b transit.Stop) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// StopName implements transit.StopNamer from the schedule, loading it if
// needed.
func (p *Provider) StopName(ctx context.Context, id string, now time.Time) (string, bool) {
	st, _ := p.staticFor(ctx, now)
	if st == nil {
		return "", false
	}
	info, ok := st.stops[id]
	return info.name, ok && info.name != ""
}

// StopTimezone implements transit.StopTimezoner from the schedule, loading
// it if needed.
func (p *Provider) StopTimezone(ctx context.Context, id string, now time.Time) (*time.Location, bool) {
	st, _ := p.staticFor(ctx, now)
	if st == nil {
		return nil, false
	}
	// GTFS has a platform or boarding area use its station's zone, or the
	// agency's if that names none, whatever its own row says.
	for range 2 {
		parent := st.stops[id].parent
		if _, ok := st.stops[parent]; !ok || parent == "" {
			break
		}
		id = parent
	}
	if loc, ok := st.stopZones[id]; ok {
		return loc, true
	}
	return st.loc, st.zoned
}

// Publisher implements transit.Publisher from the schedule: its publisher, or
// its agency when it has only one.
func (p *Provider) Publisher() string {
	st := p.currentStatic()
	switch {
	case st == nil:
		return ""
	case st.publisher != "":
		return st.publisher
	case len(st.agencies) == 1:
		return st.agencies[0]
	}
	return ""
}

// StopLines implements transit.StopLiner from the timetable. It fails
// without one: no static_url, a schedule without stop times, one that could
// not be kept in a temporary file, or timetable = false without the
// schedule cache.
func (p *Provider) StopLines(ctx context.Context, ids []string, now time.Time) (map[string][]transit.StopLine, error) {
	st, err := p.staticFor(ctx, now)
	if st == nil {
		return nil, cmp.Or(err, ctx.Err(), errNoTimetable)
	}
	if st.tt == nil {
		if !p.timetableOn() {
			return nil, fmt.Errorf("%s: with timetable = false, stop lines need the schedule cache", Name)
		}
		return nil, fmt.Errorf("%s: stop lines need the schedule's timetable", Name)
	}
	var (
		mu   sync.Mutex
		out  = make(map[string][]transit.StopLine, len(ids))
		errs []error
		wg   sync.WaitGroup
	)
	// The timetable gathers stops asked for within scanGather into one scan
	// of stop_times.txt, so these usually share it.
	for _, id := range ids {
		wg.Go(func() {
			from, sts, err := p.stopTimes(ctx, st, id)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			if lines := from.stopLines(sts); len(lines) > 0 {
				out[id] = lines
			}
		})
	}
	wg.Wait()
	if len(out) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

// stopLines lists the lines of sts's trips once each, with where they go.
func (s *static) stopLines(sts []stopTime) []transit.StopLine {
	var lines []transit.StopLine
	for _, t := range sts {
		if routeID := s.trips[t.trip].routeID; routeID != "" {
			lines = transit.AddStopLine(lines, s.routeLine(routeID), s.headsignAt(t))
		}
	}
	slices.SortFunc(lines, func(a, b transit.StopLine) int { return transit.CompareLines(a.Line, b.Line) })
	return lines
}

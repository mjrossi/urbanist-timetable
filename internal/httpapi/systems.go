package httpapi

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/display"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// system is one that is open.
type system struct {
	id       string
	title    string
	via      app.Via
	provider transit.Provider
	notes    []app.ScheduleOnly
	// credits is worked out for each answer, since a provider names its
	// publisher only once it has loaded its data.
	credits func() []app.Credit
	// release lets go of the provider. The pool calls it once.
	release func()
}

// system finds the system called id: a section of the file, a verified system
// or one in a directory. The boards' own are used where they can be.
func (a *api) system(ctx context.Context, id string) (*system, error) {
	if err := checkID(id, "system"); err != nil {
		return nil, err
	}
	if err := a.App.Allowed(a.File, id); err != nil {
		return nil, err
	}
	name := id
	if _, verified := catalog.Get(id); verified {
		if n, ok := a.File.BlockFor(map[string]any{"system": id}, false); ok && a.App.Allowed(a.File, n) == nil {
			name = n
		}
	}
	if p, ok := a.Saved.Providers[name]; ok {
		var notes []app.ScheduleOnly
		for _, n := range a.Saved.Notes {
			if n.System == name {
				notes = append(notes, n)
			}
		}
		return &system{id: name, title: titleOf(a.File, name), via: app.ViaOf(name, a.File.Blocks()[name]), provider: p, notes: notes, credits: a.fileCredits(name, p)}, nil
	}
	return a.systems.get(ctx, id, a.openSystem)
}

func (a *api) fileCredits(name string, p transit.Provider) func() []app.Credit {
	return func() []app.Credit {
		return a.App.Credits(a.File, map[string]transit.Provider{name: p}, []string{name})
	}
}

// openSystem opens the system called id for the pool, which lets go of it.
func (a *api) openSystem(ctx context.Context, id string) (*system, error) {
	held, release := a.App.Holding()
	s, err := a.openWith(ctx, held, id)
	if err != nil {
		release()
		return nil, err
	}
	s.release = release
	return s, nil
}

func (a *api) openWith(ctx context.Context, held *app.App, id string) (*system, error) {
	if _, ok := a.File.Blocks()[id]; ok {
		p, only, err := held.OpenSource(ctx, a.File, id)
		if err != nil {
			return nil, err
		}
		s := &system{id: id, title: titleOf(a.File, id), via: app.ViaOf(id, a.File.Blocks()[id]), provider: p, credits: a.fileCredits(id, p)}
		if only != nil {
			s.notes = []app.ScheduleOnly{*only}
		}
		return s, nil
	}
	sys, b, err := a.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	p, missing, err := held.OpenNew(ctx, a.File, sys, b)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, newProblem(http.StatusUnprocessableEntity, a.words().notSet(missing))
	}
	s := &system{id: id, title: display.Clean(sys.Title()), via: app.ViaOf("", b.Settings()), provider: p, credits: func() []app.Credit { return a.App.SystemCredits(sys, b) }}
	if len(missing) > 0 {
		s.notes = []app.ScheduleOnly{{System: id, Vars: missing}}
	}
	return s, nil
}

func (a *api) resolve(ctx context.Context, id string) (directory.System, directory.Block, error) {
	if strings.HasPrefix(id, "f-") && a.App.Dir != nil && a.App.Dir.TransitlandKey == "" {
		return directory.System{}, directory.Block{}, newProblem(http.StatusUnprocessableEntity, a.words().notSet([]string{directory.TransitlandKeyVar}))
	}
	return a.App.ResolveSystem(ctx, id)
}

type systemBody struct {
	directory.System
	Title string `json:"title"`
	// Via is how it is read, where that is known without opening it.
	Via app.Via `json:"via,omitempty"`
	// Unset and OptionalUnset are variables that are not in the environment.
	Unset         []string `json:"unset,omitempty"`
	OptionalUnset []string `json:"optional_unset,omitempty"`
	// ScheduleWithout is set when its timetable works without those in Unset.
	ScheduleWithout bool         `json:"schedule_without,omitempty"`
	InfoURL         string       `json:"info_url,omitempty"`
	Credits         []app.Credit `json:"credits,omitempty"`
}

func (a *api) systemBody(sys directory.System, b directory.Block) systemBody {
	missing := a.App.MissingFor(a.File, sys, b)
	body := systemBody{
		System: sys, Title: display.Clean(sys.Title()), Via: app.ViaOf("", b.Settings()), InfoURL: sys.InfoURL,
		Unset: missing, OptionalUnset: a.App.UnsetOptional(b), ScheduleWithout: len(missing) > 0 && app.HasSchedule("", b.Settings()),
	}
	if a.Guest {
		return body.forGuest()
	}
	return body
}

// forGuest leaves out the keys, which a guest cannot set.
func (b systemBody) forGuest() systemBody {
	b.Unset, b.OptionalUnset, b.Needs, b.KeyInfo = nil, nil, nil, ""
	return b
}

func (a *api) listSystems(r *http.Request) (any, error) {
	all, err := a.App.Offered()
	if err != nil {
		return nil, err
	}
	out := make([]systemBody, 0, len(all))
	for _, s := range all {
		sys, b, err := a.App.ResolveSystem(r.Context(), s.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, a.systemBody(sys, b))
	}
	return map[string]any{"systems": out}, nil
}

func (a *api) showSystem(r *http.Request) (any, error) {
	id := r.PathValue("id")
	if err := checkID(id, "system"); err != nil {
		return nil, err
	}
	if err := a.App.Allowed(a.File, id); err != nil {
		return nil, err
	}
	if _, ok := a.File.Blocks()[id]; ok {
		title, settings, missing := titleOf(a.File, id), a.File.Blocks()[id], a.App.MissingIn(a.File, id)
		return systemBody{
			System: directory.System{ID: id, Agency: title, Source: directory.SourceGiven},
			Title:  title, Via: app.ViaOf(id, settings), InfoURL: app.InfoURL(id, settings),
			Unset: missing, ScheduleWithout: len(missing) > 0 && app.HasSchedule(id, settings),
			Credits: a.App.Credits(a.File, a.Saved.Providers, []string{id}),
		}, nil
	}
	sys, b, err := a.resolve(r.Context(), id)
	if err != nil {
		return nil, err
	}
	body := a.systemBody(sys, b)
	body.Credits = a.App.SystemCredits(sys, b)
	return body, nil
}

type agenciesBody struct {
	Systems    []systemBody `json:"systems"`
	More       int          `json:"more"`
	Suggestion string       `json:"suggestion,omitempty"`
	Problems   []string     `json:"problems,omitempty"`
	// Transitland is false when it was not searched for want of a key.
	Transitland bool         `json:"transitland"`
	Credits     []app.Credit `json:"credits,omitempty"`
}

func (a *api) searchAgencies(r *http.Request) (any, error) {
	q, err := query(r)
	if err != nil {
		return nil, err
	}
	key := strings.ToLower(q)
	res, err := a.agencies.get(r.Context(), key, func(ctx context.Context) (directory.Results, error) {
		return a.App.Search(ctx, q)
	})
	if err != nil {
		return nil, err
	}
	body := agenciesBody{Systems: make([]systemBody, len(res.Systems)), More: res.More, Suggestion: res.Suggestion, Transitland: !res.NoTransitland}
	for i, s := range res.Systems {
		body.Systems[i] = systemBody{System: s, Title: display.Clean(s.Title()), InfoURL: s.InfoURL, Unset: a.App.MissingFor(a.File, s, directory.Block{System: s.ID})}
		if a.Guest {
			body.Systems[i] = body.Systems[i].forGuest()
		}
	}
	if slices.ContainsFunc(res.Systems, func(s directory.System) bool { return s.Source == directory.SourceTransitland }) {
		body.Credits = []app.Credit{app.SearchCredit}
	}
	if len(res.Problems) > 0 {
		// The next search tries the directory again.
		a.agencies.forget(key)
		for _, err := range res.Problems {
			a.Log.WarnContext(r.Context(), "directory not searched", logs.Err(err))
			body.Problems = append(body.Problems, a.words().explain(err, "Some agencies may be missing: a directory did not answer."))
		}
	}
	return body, nil
}

type stopsBody struct {
	Stops      []stopBody `json:"stops"`
	More       int        `json:"more"`
	Suggestion string     `json:"suggestion,omitempty"`
}

type stopBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Station is set when the stop covers several platforms.
	Station bool           `json:"station,omitempty"`
	Lines   []stopLineBody `json:"lines,omitempty"`
}

type stopLineBody struct {
	lineBody
	Headsigns []string `json:"headsigns,omitempty"`
}

func (a *api) searchStops(r *http.Request) (any, error) {
	q, err := query(r)
	if err != nil {
		return nil, err
	}
	sys, err := a.system(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	searcher, ok := sys.provider.(transit.StopSearcher)
	if !ok {
		return nil, newProblem(http.StatusUnprocessableEntity, "This system's stops cannot be searched.")
	}
	return a.stops.get(r.Context(), r.PathValue("id")+"\x00"+strings.ToLower(q), func(ctx context.Context) (stopsBody, error) {
		stops, err := searcher.SearchStops(ctx, q)
		if err != nil {
			return stopsBody{}, err
		}
		stops = slices.Clone(stops)
		app.RankStops(stops, q)
		body := stopsBody{Stops: []stopBody{}, More: max(len(stops)-maxStops, 0)}
		if len(stops) == 0 {
			body.Suggestion = app.SuggestStops(ctx, sys.provider, q)
		}
		stops = stops[:min(len(stops), maxStops)]
		lines := app.SharedNameLines(ctx, sys.provider, stops, a.App.Now())
		for _, s := range stops {
			sb := stopBody{ID: s.ID, Name: display.Clean(cmp.Or(s.Name, s.ID)), Station: s.Station}
			for _, l := range lines[s.ID] {
				sb.Lines = append(sb.Lines, stopLineBody{lineFor(l.Line), l.Headsigns})
			}
			body.Stops = append(body.Stops, sb)
		}
		return body, nil
	})
}

package transit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// fixedProvider answers every query with deps cut to the query's window,
// and err.
type fixedProvider struct {
	deps []transit.Departure
	err  error
	got  []transit.Query
}

func (p *fixedProvider) Departures(_ context.Context, q transit.Query) ([]transit.Departure, error) {
	p.got = append(p.got, q)
	var out []transit.Departure
	for _, d := range p.deps {
		if q.Contains(d.Time()) {
			out = append(out, d)
		}
	}
	return out, p.err
}

func TestNext(t *testing.T) {
	soon, later := dep("1", "A", 5, false), dep("2", "B", 6*60, false)
	tooFar := dep("1", "A", 25*60, false)
	failed := errors.New("down")
	tests := map[string]struct {
		deps    []transit.Departure
		err     error
		filter  transit.Filter
		want    transit.Departure
		wantOK  bool
		wantErr error
	}{
		"first":            {deps: []transit.Departure{soon, later}, want: soon, wantOK: true},
		"filtered":         {deps: []transit.Departure{soon, later}, filter: transit.Filter{Lines: []string{"2"}}, want: later, wantOK: true},
		"beyond lookahead": {deps: []transit.Departure{tooFar}},
		"none":             {},
		"partial":          {deps: []transit.Departure{later}, err: &transit.PartialError{Err: failed}, want: later, wantOK: true},
		"partial, empty":   {err: &transit.PartialError{Err: failed}, wantErr: failed},
		"failed":           {deps: []transit.Departure{soon}, err: failed, wantErr: failed},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p := &fixedProvider{deps: tt.deps, err: tt.err}
			got, ok, err := transit.Next(t.Context(), p, "s1", now, tt.filter)
			if !errors.Is(err, tt.wantErr) || (err == nil) != (tt.wantErr == nil) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if ok != tt.wantOK {
				t.Errorf("ok = %v, want %v", ok, tt.wantOK)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Next (-want +got):\n%s", diff)
			}
			want := transit.Query{StopID: "s1", Now: now, Window: transit.Lookahead}
			if diff := cmp.Diff([]transit.Query{want}, p.got); diff != "" {
				t.Errorf("queries (-want +got):\n%s", diff)
			}
		})
	}
}

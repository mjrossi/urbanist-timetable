package source

import (
	"sync"
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
)

// block opens settings as the section called name.
func block(t *testing.T, h *Hold, name string, settings map[string]any) transit.Provider {
	t.Helper()
	provs, err := Opener{Hold: h}.OpenBlocks(map[string]map[string]any{name: settings})
	if err != nil {
		t.Fatal(err)
	}
	return provs[name]
}

func bart(t *testing.T, h *Hold) transit.Provider {
	t.Helper()
	p, err := Opener{Hold: h}.Open(t.Context(), &config.File{}, "bart")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPoolSharesASystem(t *testing.T) {
	var pool Pool
	p := bart(t, pool.Hold())
	if block(t, pool.Hold(), "b", map[string]any{"system": "bart"}) != p {
		t.Error("a section for the same system opened another")
	}
	sys, err := Opener{Hold: pool.Hold()}.OpenSystem(t.Context(), &config.File{}, directory.System{ID: "bart", Source: directory.SourceCatalog}, directory.Block{System: "bart"})
	if err != nil || sys != p {
		t.Errorf("a system that was looked up opened another, %v", err)
	}
}

func TestPoolKeepsSystemsApart(t *testing.T) {
	const static, live = "https://town.example/gtfs.zip", "https://town.example/rt"
	var pool, other Pool
	same := func() map[string]any { return map[string]any{"static_url": static, "realtime_urls": []any{live}} }
	with := func(k string, v any) map[string]any { m := same(); m[k] = v; return m }
	keyed := func(key string) map[string]any { m := with("api_key", key); m["api_key_param"] = "k"; return m }
	tl := func(quota any) map[string]any {
		return map[string]any{"type": "transitland", "feed": "f-x", "api_key": "k", "monthly_quota": quota}
	}
	opened := map[transit.Provider]string{}
	for name, p := range map[string]transit.Provider{
		"plain":                block(t, pool.Hold(), "a", same()),
		"another schedule":     block(t, pool.Hold(), "a", with("static_url", static+"2")),
		"another feed":         block(t, pool.Hold(), "a", with("realtime_urls", []any{live + "2"})),
		"a header":             block(t, pool.Hold(), "a", with("headers", map[string]any{"X-Key": "1"})),
		"another header":       block(t, pool.Hold(), "a", with("headers", map[string]any{"X-Key": "2"})),
		"a key":                block(t, pool.Hold(), "a", keyed("1")),
		"another key":          block(t, pool.Hold(), "a", keyed("2")),
		"a number":             block(t, pool.Hold(), "a", tl(50000)),
		"a key of other bytes": block(t, pool.Hold(), "a", keyed("a\xff")),
		"a key of more bytes":  block(t, pool.Hold(), "a", keyed("a\xfe")),
		"another pool":         block(t, other.Hold(), "a", same()),
		"no pool":              block(t, nil, "a", same()),
		"no pool, once more":   block(t, nil, "a", same()),
	} {
		if earlier, dup := opened[p]; dup {
			t.Errorf("%s and %s share a provider", name, earlier)
		}
		opened[p] = name
	}
	// A number with a point is a mistake, also when one without is open.
	if _, err := (Opener{Hold: pool.Hold()}).OpenBlocks(map[string]map[string]any{"a": tl(5e4)}); err == nil {
		t.Error("the mistake is hidden by what is open")
	}
}

func TestPoolLetsGo(t *testing.T) {
	var pool Pool
	a, b := pool.Hold(), pool.Hold()
	p := bart(t, a)
	_, _ = bart(t, a), bart(t, b)
	a.Close()
	a.Close()
	c := pool.Hold()
	if bart(t, c) != p {
		t.Error("let go while it was held")
	}
	b.Close()
	c.Close()
	if n := len(pool.entries); n != 0 {
		t.Errorf("%d systems are open that nothing holds", n)
	}
	if bart(t, pool.Hold()) == p {
		t.Error("kept when nothing held it")
	}
	(*Hold)(nil).Close()
}

func TestPoolDoesNotKeepFailures(t *testing.T) {
	var pool Pool
	h := pool.Hold()
	for range 2 {
		if _, err := (Opener{Hold: h}).OpenBlocks(map[string]map[string]any{"x": {"type": "gtfsrt", "bogus": 1}}); err == nil {
			t.Error("no error")
		}
	}
	if len(pool.entries) != 0 {
		t.Error("a failure was kept")
	}
}

func TestPoolAtOnce(t *testing.T) {
	var pool Pool
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			h := pool.Hold()
			defer h.Close()
			for _, name := range []string{"bart", "hsl", "bart"} {
				if _, err := (Opener{Hold: h}).Open(t.Context(), &config.File{}, name); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if len(pool.entries) != 0 {
		t.Errorf("%d systems are still open", len(pool.entries))
	}
}

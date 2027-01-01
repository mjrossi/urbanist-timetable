package hosting

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
)

// limiter lets each key do something so many times a minute.
type limiter struct {
	most int

	mu     sync.Mutex
	since  time.Time
	counts map[string]int
}

func newLimiter(most int) *limiter { return &limiter{most: most} }

// allow counts one for key. If that is too many, it answers so and reports
// false.
func (l *limiter) allow(w http.ResponseWriter, key string) bool {
	wait := l.count(key)
	if wait == 0 {
		return true
	}
	w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
	httpapi.WriteProblem(w, http.StatusTooManyRequests, "That was too much at once. Try again in a minute.")
	return false
}

// count is how long key has to wait.
func (l *limiter) count(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.since) >= time.Minute {
		l.since, l.counts = now, map[string]int{}
	}
	if l.counts[key] >= l.most {
		return l.since.Add(time.Minute).Sub(now)
	}
	l.counts[key]++
	return 0
}

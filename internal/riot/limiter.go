package riot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Window allows Limit requests per Period.
type Window struct {
	Limit  int
	Period time.Duration
}

// DevKeyLimits are the limits of a free Riot development key.
var DevKeyLimits = []Window{{20, time.Second}, {100, 2 * time.Minute}}

// ParseLimits reads limits written like Riot's headers: "20:1,100:120"
// means 20 requests per second and 100 per 120 seconds.
func ParseLimits(s string) ([]Window, error) {
	var out []Window
	for _, part := range strings.Split(s, ",") {
		n, secs, ok := strings.Cut(strings.TrimSpace(part), ":")
		limit, err1 := strconv.Atoi(n)
		period, err2 := strconv.Atoi(secs)
		if !ok || err1 != nil || err2 != nil || limit <= 0 || period <= 0 {
			return nil, fmt.Errorf("bad rate limit %q, want like 20:1,100:120", part)
		}
		out = append(out, Window{limit, time.Duration(period) * time.Second})
	}
	return out, nil
}

// Limiter keeps requests under several sliding windows at once, so we never
// hit Riot's limits in the first place.
type Limiter struct {
	mu      sync.Mutex
	windows []Window
	sent    [][]time.Time // request times per window, oldest first
	now     func() time.Time
}

// NewLimiter returns a limiter enforcing every window.
func NewLimiter(windows []Window) *Limiter {
	return &Limiter{windows: windows, sent: make([][]time.Time, len(windows)), now: time.Now}
}

// Wait blocks until a request is allowed, then records it.
func (l *Limiter) Wait(ctx context.Context) error {
	for {
		l.mu.Lock()
		now := l.now()
		var wait time.Duration
		for i, w := range l.windows {
			times := l.sent[i]
			// Forget requests that have left the window.
			drop := 0
			for drop < len(times) && now.Sub(times[drop]) >= w.Period {
				drop++
			}
			times = times[drop:]
			l.sent[i] = times
			if len(times) >= w.Limit {
				if d := times[0].Add(w.Period).Sub(now); d > wait {
					wait = d
				}
			}
		}
		if wait == 0 {
			for i := range l.windows {
				l.sent[i] = append(l.sent[i], now)
			}
			l.mu.Unlock()
			return nil
		}
		l.mu.Unlock()

		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

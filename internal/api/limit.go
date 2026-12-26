package api

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// limiter allows perKey events for each key and total events overall, per window. Onboarding
// spends the operator's test funds and holds a lock while it waits for the ledger, so it needs
// both: the caller's IP comes from a header that can be forged, the total cannot be avoided.
type limiter struct {
	mu            sync.Mutex
	window        time.Duration
	perKey, total int
	now           func() time.Time
	start         time.Time
	counts        map[string]int
	sum           int
}

func newLimiter(perKey, total int, window time.Duration) *limiter {
	return &limiter{window: window, perKey: perKey, total: total, now: time.Now, counts: map[string]int{}}
}

// allow counts one attempt. When refused it returns how long until the window restarts.
func (l *limiter) allow(key string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.start) >= l.window {
		l.start, l.sum = now, 0
		clear(l.counts) // memory is bounded: at most `total` keys per window
	}
	if l.sum >= l.total || l.counts[key] >= l.perKey {
		return l.window - now.Sub(l.start), false
	}
	l.sum++
	l.counts[key]++
	return 0, true
}

// clientIP is the caller as reported by the hosting proxy, or the peer address without one.
func clientIP(r *http.Request) string {
	if first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ","); first != "" {
		if ip := net.ParseIP(strings.TrimSpace(first)); ip != nil {
			return ip.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

package fbhttp

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// loginRateLimiter limits failed login attempts per client IP using a
// sliding window. Successful logins clear the counter for that IP.
type loginRateLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
	max      int
	window   time.Duration
	now      func() time.Time
}

func newLoginRateLimiter(max int, window time.Duration) *loginRateLimiter {
	return &loginRateLimiter{
		failures: make(map[string][]time.Time),
		max:      max,
		window:   window,
		now:      time.Now,
	}
}

var defaultLoginLimiter = newLoginRateLimiter(5, time.Minute)

// prune drops failures outside the window; caller holds mu.
func (l *loginRateLimiter) prune(ip string, now time.Time) []time.Time {
	cutoff := now.Add(-l.window)
	kept := l.failures[ip][:0]
	for _, t := range l.failures[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.failures, ip)
	} else {
		l.failures[ip] = kept
	}
	return kept
}

// retryAfter reports whether ip is currently limited and, if so, how long
// until the oldest failure leaves the window.
func (l *loginRateLimiter) retryAfter(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	kept := l.prune(ip, now)
	if len(kept) < l.max {
		return false, 0
	}
	wait := kept[0].Add(l.window).Sub(now)
	if wait < time.Second {
		wait = time.Second
	}
	return true, wait
}

func (l *loginRateLimiter) recordFailure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.prune(ip, now)
	l.failures[ip] = append(l.failures[ip], now)
	// Opportunistic cleanup so the map cannot grow unboundedly.
	if len(l.failures) > 10000 {
		for other := range l.failures {
			l.prune(other, now)
		}
	}
}

func (l *loginRateLimiter) recordSuccess(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, ip)
}

// clientIP returns the IP used for rate limiting. X-Forwarded-For is only
// honored when the direct peer is loopback (our local reverse proxy, e.g.
// Caddy on the same host); then the last entry is used, which is the one
// the proxy itself appended, so a client-supplied spoofed prefix cannot
// change the key or frame a third party.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			last := strings.TrimSpace(parts[len(parts)-1])
			if parsed := net.ParseIP(last); parsed != nil {
				return parsed.String()
			}
		}
	}
	return host
}

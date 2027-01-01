package fbhttp

import (
	"net/http"
	"testing"
	"time"
)

func TestLoginRateLimiterLimitAndWindow(t *testing.T) {
	now := time.Unix(1700000000, 0)
	l := newLoginRateLimiter(5, time.Minute)
	l.now = func() time.Time { return now }

	for i := 0; i < 5; i++ {
		if limited, _ := l.retryAfter("1.2.3.4"); limited {
			t.Fatalf("limited after %d failures, want not limited", i)
		}
		l.recordFailure("1.2.3.4")
	}
	limited, wait := l.retryAfter("1.2.3.4")
	if !limited {
		t.Fatal("not limited after 5 failures")
	}
	if wait <= 0 || wait > time.Minute {
		t.Fatalf("wait = %v, want (0, 1m]", wait)
	}
	// Other IPs unaffected.
	if limited, _ := l.retryAfter("5.6.7.8"); limited {
		t.Fatal("other IP limited")
	}
	// After the window passes, attempts are allowed again.
	now = now.Add(time.Minute + time.Second)
	if limited, _ := l.retryAfter("1.2.3.4"); limited {
		t.Fatal("still limited after window")
	}
}

func TestLoginRateLimiterSuccessResets(t *testing.T) {
	l := newLoginRateLimiter(5, time.Minute)
	for i := 0; i < 5; i++ {
		l.recordFailure("1.2.3.4")
	}
	if limited, _ := l.retryAfter("1.2.3.4"); !limited {
		t.Fatal("not limited after 5 failures")
	}
	l.recordSuccess("1.2.3.4")
	if limited, _ := l.retryAfter("1.2.3.4"); limited {
		t.Fatal("still limited after success reset")
	}
}

func TestClientIPForwardedFor(t *testing.T) {
	cases := []struct {
		remote string
		xff    string
		want   string
	}{
		{"1.2.3.4:1234", "", "1.2.3.4"},
		// Direct (non-loopback) peer: XFF ignored, cannot spoof.
		{"1.2.3.4:1234", "9.9.9.9", "1.2.3.4"},
		// Local proxy: last XFF entry (appended by proxy) wins over spoofed prefix.
		{"127.0.0.1:1234", "9.9.9.9, 5.6.7.8", "5.6.7.8"},
		{"127.0.0.1:1234", "5.6.7.8", "5.6.7.8"},
		{"[::1]:1234", "5.6.7.8", "5.6.7.8"},
		// Garbage XFF from local proxy falls back to peer.
		{"127.0.0.1:1234", "not-an-ip", "127.0.0.1"},
		{"127.0.0.1:1234", "", "127.0.0.1"},
	}
	for _, c := range cases {
		r, _ := http.NewRequest(http.MethodPost, "/api/login", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := clientIP(r); got != c.want {
			t.Errorf("clientIP(remote=%s xff=%q) = %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
}

package server

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type requestBucket struct {
	started time.Time
	count   int
}

type requestLimiter struct {
	mu      sync.Mutex
	buckets map[string]requestBucket
	limit   int
	window  time.Duration
	maxKeys int
}

func (l *requestLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if bucket, exists := l.buckets[key]; exists && now.Sub(bucket.started) < l.window {
		if bucket.count >= l.limit {
			return false
		}
		bucket.count++
		l.buckets[key] = bucket
		return true
	}
	if len(l.buckets) >= l.maxKeys {
		for existing, bucket := range l.buckets {
			if now.Sub(bucket.started) >= l.window {
				delete(l.buckets, existing)
			}
		}
		if len(l.buckets) >= l.maxKeys {
			return false
		}
	}
	l.buckets[key] = requestBucket{started: now, count: 1}
	return true
}

func limitRequests(next http.Handler) http.Handler {
	general := &requestLimiter{buckets: make(map[string]requestBucket), limit: 300, window: time.Minute, maxKeys: 4096}
	account := &requestLimiter{buckets: make(map[string]requestBucket), limit: 30, window: time.Minute, maxKeys: 4096}
	messages := &requestLimiter{buckets: make(map[string]requestBucket), limit: 60, window: time.Minute, maxKeys: 4096}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid remote address")
			return
		}
		// Forwarded headers are deliberately ignored until trusted proxies are
		// configured. A caller must not choose its own rate-limit identity.
		now := time.Now()
		allowed := general.allow(host, now)
		if allowed && (strings.HasPrefix(r.URL.Path, "/v1/auth/") || (r.Method == http.MethodPost &&
			(r.URL.Path == "/v1/oauth/authorize" || r.URL.Path == "/nav/auth" || r.URL.Path == "/native/reg/bindAccount.action"))) {
			allowed = account.allow(host, now)
		}
		if allowed && r.Method == http.MethodPost && r.URL.Path == "/v1/messages" {
			allowed = messages.allow(host, now)
		}
		if !allowed {
			w.Header().Set("Retry-After", "60")
			writeError(w, http.StatusTooManyRequests, "request rate exceeded")
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

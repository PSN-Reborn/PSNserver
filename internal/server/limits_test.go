package server

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLimiterConcurrentBound(t *testing.T) {
	limiter := &requestLimiter{buckets: make(map[string]requestBucket), limit: 10, window: time.Minute, maxKeys: 2}
	now := time.Unix(100, 0)
	var allowed atomic.Int32
	var workers sync.WaitGroup
	for range 100 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if limiter.allow("client", now) {
				allowed.Add(1)
			}
		}()
	}
	workers.Wait()
	if allowed.Load() != 10 {
		t.Fatalf("allowed %d requests, want 10", allowed.Load())
	}
	if !limiter.allow("second", now) || limiter.allow("third", now) {
		t.Fatal("key capacity not enforced")
	}
	if !limiter.allow("third", now.Add(time.Minute)) {
		t.Fatal("expired buckets not reclaimed")
	}
}

func TestForwardedHeaderCannotBypassLimiter(t *testing.T) {
	handler := limitRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for index := range 31 {
		request := httptest.NewRequest(http.MethodPost, "/v1/auth/login", nil)
		request.RemoteAddr = "127.0.0.1:1234"
		request.Header.Set("X-Forwarded-For", time.Unix(int64(index), 0).String())
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		want := http.StatusNoContent
		if index == 30 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Fatalf("request %d got %d want %d", index, response.Code, want)
		}
	}
}

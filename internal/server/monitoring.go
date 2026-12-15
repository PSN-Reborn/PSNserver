package server

import (
	"bufio"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type requestMetrics struct {
	completed [6]atomic.Uint64
	inFlight  atomic.Int64
	mu        sync.Mutex
	errors    []adminRequestError
}

type adminRequestError struct {
	At       time.Time `json:"at"`
	Route    string    `json:"route"`
	Status   int       `json:"status"`
	Duration int64     `json:"duration_ms"`
}

type monitoredResponse struct {
	http.ResponseWriter
	status int
}

func (w *monitoredResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *monitoredResponse) WriteHeader(status int) {
	if w.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *monitoredResponse) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}
func (w *monitoredResponse) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func (m *requestMetrics) observe(logger *slog.Logger, handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		m.inFlight.Add(1)
		defer m.inFlight.Add(-1)
		response := &monitoredResponse{ResponseWriter: w}
		handler.ServeHTTP(response, r)
		if response.status == 0 {
			response.status = http.StatusOK
		}
		class := response.status / 100
		if class < len(m.completed) {
			m.completed[class].Add(1)
		}
		logger.Debug("request completed", "route", r.Pattern, "status", response.status, "duration_ms", time.Since(start).Milliseconds())
		if response.status >= 400 {
			route := r.Pattern
			if route == "" {
				route = "unmatched"
			}
			m.mu.Lock()
			m.errors = append(m.errors, adminRequestError{time.Now().UTC(), route, response.status, time.Since(start).Milliseconds()})
			if len(m.errors) > 100 {
				m.errors = m.errors[len(m.errors)-100:]
			}
			m.mu.Unlock()
		}
	})
}

func (s *server) metrics(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	stats := s.db.Stat()
	if _, err := fmt.Fprintf(w, `# TYPE psn_http_requests_total counter
psn_http_requests_total{class="1xx"} %d
psn_http_requests_total{class="2xx"} %d
psn_http_requests_total{class="3xx"} %d
psn_http_requests_total{class="4xx"} %d
psn_http_requests_total{class="5xx"} %d
# TYPE psn_http_requests_in_flight gauge
psn_http_requests_in_flight %d
# TYPE psn_websocket_connections gauge
psn_websocket_connections %d
# TYPE psn_database_connections gauge
psn_database_connections{state="acquired"} %d
psn_database_connections{state="idle"} %d
`, s.requestMetrics.completed[1].Load(), s.requestMetrics.completed[2].Load(),
		s.requestMetrics.completed[3].Load(), s.requestMetrics.completed[4].Load(), s.requestMetrics.completed[5].Load(),
		s.requestMetrics.inFlight.Load(), len(s.socketSlots), stats.AcquiredConns(), stats.IdleConns()); err != nil {
		s.logger.Debug("metrics response failed")
	}
}

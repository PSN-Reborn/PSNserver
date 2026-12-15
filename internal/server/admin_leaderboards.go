package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (s *server) adminLeaderboards(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.panelAdmin(w, r); !ok {
		return
	}
	if s.cfg.AdminRankingURL == "" {
		writeError(w, http.StatusServiceUnavailable, "Источник лидербордов не подключён")
		return
	}
	path := "/internal/rankings/boards?all=1"
	if board := r.URL.Query().Get("board"); board != "" {
		if len(board) > 200 || board == "." || board == ".." || strings.ContainsAny(board, "/\\\x00") {
			writeError(w, http.StatusBadRequest, "invalid board")
			return
		}
		offset := 0
		if value := r.URL.Query().Get("offset"); value != "" {
			var err error
			offset, err = strconv.Atoi(value)
			if err != nil || offset < 0 || offset > 1000000 {
				writeError(w, http.StatusBadRequest, "invalid offset")
				return
			}
		}
		path = "/internal/rankings/boards/" + url.PathEscape(board) + "?limit=50&offset=" + strconv.Itoa(offset)
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, s.cfg.AdminRankingURL+path, nil)
	if err != nil {
		writeError(w, 503, "Ranking unavailable")
		return
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		writeError(w, 503, "Ranking unavailable")
		return
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
	if err != nil || len(data) > 2<<20 || response.StatusCode != http.StatusOK || !json.Valid(data) {
		writeError(w, 503, "Ranking returned an invalid response")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

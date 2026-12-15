package server

import (
	"net/http"
	"runtime"
	"runtime/debug"
	"sort"
	"time"
)

// Report effective configuration, never private registry credentials.
func (s *server) adminOperations(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.panelAdmin(w, r); !ok {
		return
	}
	type game struct {
		ID                  string `json:"id"`
		Matching            bool   `json:"matching"`
		Ranking             bool   `json:"ranking"`
		MatchingMaintenance bool   `json:"matching_maintenance"`
		RankingMaintenance  bool   `json:"ranking_maintenance"`
	}
	games := map[string]*game{}
	for _, id := range s.cfg.MatchingTitles {
		games[id] = &game{ID: id, Matching: s.cfg.MatchingAgentHost != "" && s.cfg.MatchingAgentPort != 0}
	}
	for _, id := range s.cfg.RankingTitles {
		if games[id] == nil {
			games[id] = &game{ID: id}
		}
		games[id].Ranking = s.cfg.RankingServiceHost != ""
	}
	items := []*game{}
	rows, err := s.db.Query(r.Context(), `SELECT title_id,service,enabled FROM game_maintenance`)
	if err != nil {
		writeError(w, 503, "maintenance state unavailable")
		return
	}
	for rows.Next() {
		var id, service string
		var enabled bool
		if rows.Scan(&id, &service, &enabled) != nil {
			rows.Close()
			writeError(w, 503, "maintenance state unavailable")
			return
		}
		if g := games[id]; g != nil {
			if service == "matching" {
				g.MatchingMaintenance = enabled
			} else {
				g.RankingMaintenance = enabled
			}
		}
	}
	if rows.Err() != nil {
		rows.Close()
		writeError(w, 503, "maintenance state unavailable")
		return
	}
	rows.Close()
	for _, g := range games {
		items = append(items, g)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	revision := "unknown"
	modified := false
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				revision = setting.Value
			}
			if setting.Key == "vcs.modified" {
				modified = setting.Value == "true"
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sampled_at": time.Now().UTC(), "games": items,
		"build":         map[string]any{"revision": revision, "modified": modified, "go": runtime.Version(), "platform": runtime.GOOS + "/" + runtime.GOARCH},
		"database":      "reachable", // panelAdmin completed an authenticated database query.
		"matching_host": s.cfg.MatchingAgentHost, "matching_port": s.cfg.MatchingAgentPort,
		"ranking_host": s.cfg.RankingServiceHost, "xmpp_configured": s.cfg.NativeXMPPAddr != "",
		"rooms": nil, "leaderboards": nil,
	})
}

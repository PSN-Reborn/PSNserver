package server

import (
	"context"
	"fmt"
	"io"
	"net"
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
	matchingTitles, rankingTitles := s.cfg.MatchingTitles, s.cfg.RankingTitles
	if state := s.registryAdmin; state != nil {
		state.mu.Lock()
		matchingTitles, rankingTitles = state.registry.DiscoveryTitles()
		state.mu.Unlock()
	}
	for _, id := range matchingTitles {
		games[id] = &game{ID: id, Matching: s.cfg.MatchingAgentHost != "" && s.cfg.MatchingAgentPort != 0}
	}
	for _, id := range rankingTitles {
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
	s.requestMetrics.mu.Lock()
	recentErrors := append([]adminRequestError{}, s.requestMetrics.errors...)
	s.requestMetrics.mu.Unlock()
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
		"recent_errors": recentErrors,
	})
}

func (s *server) adminServiceProbes(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.panelAdmin(w, r); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	checks := map[string]string{}
	applicationChecks := map[string]string{"Ranking HTTP readiness": "not_configured"}
	if s.cfg.AdminRankingURL != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.AdminRankingURL+"/healthz", nil)
		if err == nil {
			client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			response, err := client.Do(req)
			applicationChecks["Ranking HTTP readiness"] = "unreachable"
			if err == nil {
				io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
				response.Body.Close()
				applicationChecks["Ranking HTTP readiness"] = fmt.Sprintf("HTTP %d", response.StatusCode)
			}
		}
	}
	for name, address := range map[string]string{"XMPP": s.cfg.NativeXMPPAddr, "Matching2": net.JoinHostPort(s.cfg.MatchingAgentHost, fmt.Sprint(s.cfg.MatchingAgentPort)), "Ranking": net.JoinHostPort(s.cfg.RankingServiceHost, "443")} {
		if (name == "Matching2" && s.cfg.MatchingAgentHost == "") || (name == "Ranking" && s.cfg.RankingServiceHost == "") || address == "" {
			checks[name] = "not_configured"
			continue
		}
		connection, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", address)
		if err != nil {
			checks[name] = "unreachable"
		} else {
			checks[name] = "tcp_connected"
			connection.Close()
		}
	}
	protocolCtx, protocolCancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer protocolCancel()
	protocolChecks := map[string]string{"XMPP": probeXMPP(protocolCtx, s.cfg.NativeXMPPAddr, s.cfg.NativeProfileHost), "Matching2": "authenticated_game_exchange_not_tested", "Score": "authenticated_game_exchange_not_tested"}
	scoreCtx, scoreCancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer scoreCancel()
	protocolChecks["Score"] = s.probeScore(scoreCtx)
	matchingCtx, matchingCancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer matchingCancel()
	protocolChecks["Matching2"] = probeMatching(matchingCtx, s.cfg.AdminMatchingProbeAddr)
	writeJSON(w, 200, map[string]any{"checks": checks, "application_checks": applicationChecks, "protocol_checks": protocolChecks, "sampled_at": time.Now().UTC(), "scope": "XMPP TLS and stream features only; game authentication and gameplay not validated"})
}

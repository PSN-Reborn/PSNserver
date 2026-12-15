package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/gameadmin"
)

type registryAdministration struct {
	mu          sync.Mutex
	coordinator *gameadmin.Coordinator
	discovery   atomic.Pointer[http.ServeMux]
	registry    config.GameRegistry
}

func (s *server) initRegistryAdministration(ctx context.Context) error {
	if s.cfg.GameRegistryHelper == "" {
		return nil
	}
	if !filepath.IsAbs(s.cfg.GameRegistryHelper) || !filepath.IsAbs(s.cfg.GameRegistryGenerations) {
		return errors.New("registry administration paths must be absolute")
	}
	state := &registryAdministration{}
	s.registryAdmin = state
	journal := &gameadmin.DatabaseJournal{DB: s.db}
	state.coordinator = &gameadmin.Coordinator{Journal: journal, Backends: []gameadmin.Backend{
		gameadmin.CommandBackend{Helper: s.cfg.GameRegistryHelper, Service: "matching"},
		gameadmin.CommandBackend{Helper: s.cfg.GameRegistryHelper, Service: "ranking"},
	}}
	state.coordinator.Publish = func(ctx context.Context, generation string) error {
		if !gameadmin.ValidGeneration(generation) {
			return errors.New("invalid generation")
		}
		registry, err := config.LoadGameRegistry(filepath.Join(s.cfg.GameRegistryGenerations, generation, "registry.json"))
		if err != nil {
			return errors.New("generation unavailable")
		}
		matching, ranking := registry.DiscoveryTitles()
		mux := http.NewServeMux()
		compat.RegisterDiscoveryResourcesWithPolicy(mux, s.cfg.TrophyResourceKey, s.cfg.MatchingResourceKey, s.cfg.TrophyServiceHost, s.cfg.MatchingAgentHost, s.cfg.MatchingAgentPort, s.gameAvailable("matching"), matching...)
		compat.RegisterRankingDiscoveryWithPolicy(mux, s.cfg.RankingServiceHost, s.cfg.RankingResourceKey, s.gameAvailable("ranking"), ranking...)
		state.registry = registry
		state.discovery.Store(mux)
		return nil
	}
	startup, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err := state.coordinator.Recover(startup); err != nil {
		return err
	}
	if state.discovery.Load() != nil {
		return nil
	}
	var generation string
	err := s.db.QueryRow(startup, `SELECT CASE WHEN state='applied' THEN next_generation ELSE previous_generation END FROM game_registry_apply WHERE state<>'pending' ORDER BY id DESC LIMIT 1`).Scan(&generation)
	if err != nil {
		// Only an empty journal permits bootstrap from the operator's registry.
		var count int
		if err = s.db.QueryRow(startup, `SELECT count(*) FROM game_registry_apply`).Scan(&count); err != nil || count != 0 {
			return errors.New("registry journal unavailable")
		}
		registry, err := config.LoadGameRegistry(s.cfg.GameRegistryPath)
		if err != nil {
			return err
		}
		raw, _ := json.Marshal(registry)
		generation, err = gameadmin.Stage(s.cfg.GameRegistryGenerations, raw)
		if err != nil {
			return err
		}
	}
	if err := state.coordinator.Publish(startup, generation); err != nil {
		return err
	}
	state.coordinator.Current = generation
	return nil
}

func (s *server) adminReadGameRegistry(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.panelAdmin(w, r); !ok {
		return
	}
	state := s.registryAdmin
	if state == nil {
		writeError(w, 503, "registry editing is not configured")
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	// Copy before redacting credentials: the running configuration stays private.
	raw, _ := json.Marshal(state.registry)
	var public config.GameRegistry
	json.Unmarshal(raw, &public)
	for _, services := range public {
		if services.Matching != nil {
			services.Matching.Passphrase = ""
		}
		if services.Ranking != nil {
			services.Ranking.Passphrase = ""
		}
	}
	writeJSON(w, 200, map[string]any{"generation": state.coordinator.Current, "registry": public})
}

func (s *server) adminWriteGameRegistry(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.panelAdmin(w, r)
	if !ok {
		return
	}
	state := s.registryAdmin
	if state == nil {
		writeError(w, 503, "registry editing is not configured")
		return
	}
	var input struct {
		Expected string          `json:"expected_generation"`
		Reason   string          `json:"reason"`
		Registry json.RawMessage `json:"registry"`
	}
	// Registry requests have their own bounded envelope, larger than profile requests.
	r.Body = http.MaxBytesReader(w, r.Body, (4<<20)+4096)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&input); err != nil {
		writeError(w, 400, "invalid registry request")
		return
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		writeError(w, 400, "expected one registry request")
		return
	}
	input.Reason = strings.TrimSpace(input.Reason)
	if len(input.Reason) == 0 || len(input.Reason) > 500 || !gameadmin.ValidGeneration(input.Expected) {
		writeError(w, 400, "invalid registry reason or generation")
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if input.Expected != state.coordinator.Current {
		writeError(w, 409, "configuration generation changed")
		return
	}
	var registry config.GameRegistry
	decoder := json.NewDecoder(strings.NewReader(string(input.Registry)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&registry); err != nil || registry == nil {
		writeError(w, 400, "invalid registry")
		return
	}
	for id, services := range registry {
		old := state.registry[id]
		if services.Matching != nil && services.Matching.Passphrase == "" && old.Matching != nil {
			services.Matching.Passphrase = old.Matching.Passphrase
		}
		if services.Ranking != nil && services.Ranking.Passphrase == "" && old.Ranking != nil {
			services.Ranking.Passphrase = old.Ranking.Passphrase
		}
	}
	raw, err := json.Marshal(registry)
	if err != nil {
		writeError(w, 400, "invalid registry")
		return
	}
	generation, err := gameadmin.Stage(s.cfg.GameRegistryGenerations, raw)
	if err != nil {
		writeError(w, 400, "registry validation or staging failed")
		return
	}
	// Keep administrator and session locks until the audited application completes.
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "registry authorization unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	var id string
	err = tx.QueryRow(ctx, `SELECT u.id FROM users u JOIN sessions s ON s.user_id=u.id WHERE u.id=$1 AND u.administrator AND u.status='active' AND s.token_hash=$2 AND s.oauth_client_id IS NULL AND s.revoked_at IS NULL AND s.expires_at>clock_timestamp() FOR NO KEY UPDATE OF u,s`, actor, auth.TokenHash(bearer(r))).Scan(&id)
	if err != nil {
		writeError(w, 403, "administrator session required")
		return
	}
	if generation == input.Expected {
		writeJSON(w, 200, map[string]string{"generation": generation, "state": "unchanged"})
		return
	}
	state.coordinator.Journal = &gameadmin.DatabaseJournal{DB: s.db, Actor: actor, Reason: input.Reason}
	err = state.coordinator.Apply(ctx, input.Expected, generation)
	if err != nil {
		writeError(w, 503, "registry application failed; inspect application journal before retrying")
		return
	}
	writeJSON(w, 200, map[string]string{"generation": generation, "state": "applied"})
}

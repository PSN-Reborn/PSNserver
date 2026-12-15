package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
	"github.com/PSN-Reborn/PSNserver/internal/gameadmin"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRegistryAPIApplyRollbackRecovery(t *testing.T) {
	dsn := os.Getenv("PSN_DATABASE_URL")
	if dsn == "" || runtime.GOOS == "windows" {
		t.Skip("PostgreSQL and POSIX helper required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	base, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	schema := fmt.Sprintf("registry_api_%d", time.Now().UnixNano())
	if _, err = base.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer base.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	pc, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pc.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	actor := "00000000-0000-0000-0000-000000000001"
	token := "registry-api-fixture-token"
	_, err = pool.Exec(ctx, `INSERT INTO users(id,online_id,online_id_normalized,email,email_normalized,password_hash,display_name,administrator) VALUES($1,'fixture','fixture','fixture@example.invalid','fixture@example.invalid','unused','Fixture',true)`, actor)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO sessions(id,user_id,token_hash,client_id,expires_at) VALUES('00000000-0000-0000-0000-000000000002',$1,$2,'fixture',now()+interval '1 hour')`, actor, auth.TokenHash(token))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	helper := filepath.Join(root, "helper")
	// Real subprocess boundary, deterministic fixture backend. Failure happens after
	// writing state, exercising recovery of a partially modified adapter.
	script := `#!/bin/sh
set -eu
dir=$(dirname "$0")
printf '%s' "$3" > "$dir/$2.current"
if [ "$2" = ranking ] && [ -f "$dir/fail" ]; then
 rm "$dir/fail"
 exit 1
fi
`
	if err = os.WriteFile(helper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	secret := strings.Repeat("ab", 128)
	registry := config.GameRegistry{"NPWR05636_00": {Ranking: &config.RankingTitle{Name: "initial", Passphrase: secret, Boards: map[string]config.ScoreBoard{"1": {RankLimit: 100}}}}}
	raw, _ := json.Marshal(registry)
	source := filepath.Join(root, "source.json")
	if err = os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{GameRegistryPath: source, GameRegistryHelper: helper, GameRegistryGenerations: filepath.Join(root, "generations"), RankingServiceHost: "ranking.example.invalid", RankingResourceKey: bytes.Repeat([]byte{0x42}, 20)}
	s := &server{db: pool, cfg: cfg}
	if err = s.initRegistryAdministration(ctx); err != nil {
		t.Fatal(err)
	}
	request := func(method string, input any, want int) map[string]any {
		t.Helper()
		body, _ := json.Marshal(input)
		r := httptest.NewRequest(method, "/v1/admin/game-registry", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		if method == http.MethodGet {
			s.adminReadGameRegistry(w, r)
		} else {
			s.adminWriteGameRegistry(w, r)
		}
		if w.Code != want {
			t.Fatalf("%s status %d want %d: %s", method, w.Code, want, w.Body.String())
		}
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("secret exposed")
		}
		var result map[string]any
		json.Unmarshal(w.Body.Bytes(), &result)
		return result
	}
	before := request("GET", nil, 200)["generation"].(string)
	registry["NPWR05636_00"].Ranking.Name = "updated"
	registry["NPWR05636_00"].Ranking.Passphrase = ""
	applied := request("PUT", map[string]any{"expected_generation": before, "reason": "integration apply", "registry": registry}, 200)["generation"].(string)
	if applied == before {
		t.Fatal("generation unchanged")
	}
	stored, err := config.LoadGameRegistry(filepath.Join(cfg.GameRegistryGenerations, applied, "registry.json"))
	if err != nil || stored["NPWR05636_00"].Ranking.Passphrase != secret {
		t.Fatal("stored secret not retained")
	}
	request("PUT", map[string]any{"expected_generation": before, "reason": "stale", "registry": registry}, 409)
	if err = os.WriteFile(filepath.Join(root, "fail"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	registry["NPWR05636_00"].Ranking.Name = "failed"
	request("PUT", map[string]any{"expected_generation": applied, "reason": "integration rollback", "registry": registry}, 503)
	for _, service := range []string{"matching", "ranking"} {
		b, err := os.ReadFile(filepath.Join(root, service+".current"))
		if err != nil || string(b) != applied {
			t.Fatalf("%s not restored", service)
		}
	}
	if request("GET", nil, 200)["generation"] != applied {
		t.Fatal("failed generation advertised")
	}
	journal := &gameadmin.DatabaseJournal{DB: pool, Actor: actor, Reason: "crash fixture"}
	if err = journal.Begin(ctx, applied, before); err != nil {
		t.Fatal(err)
	}
	restarted := &server{db: pool, cfg: cfg}
	if err = restarted.initRegistryAdministration(ctx); err != nil {
		t.Fatal(err)
	}
	if restarted.registryAdmin.coordinator.Current != applied || restarted.registryAdmin.discovery.Load() == nil {
		t.Fatal("startup recovery incomplete")
	}
	var pending, audits int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM game_registry_apply WHERE state='pending'`).Scan(&pending); err != nil || pending != 0 {
		t.Fatal("pending recovery remains")
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE action LIKE 'registry.apply.%'`).Scan(&audits); err != nil || audits != 6 {
		t.Fatalf("audit count=%d error=%v", audits, err)
	}
	w := httptest.NewRecorder()
	restarted.registryAdmin.discovery.Load().ServeHTTP(w, httptest.NewRequest("GET", "/np/resource/title/NPWR05636_00/ranking/NPWR05636_00-ranking.xml", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `status="alive"`) {
		t.Fatalf("recovered Discovery unavailable: status=%d body=%s", w.Code, w.Body.String())
	}
}

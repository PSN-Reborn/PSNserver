package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestScoreModerationHTTP(t *testing.T) {
	dsn := os.Getenv("PSN_DATABASE_URL")
	if dsn == "" {
		t.Skip("PSN_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	base, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	name := fmt.Sprintf("score_http_%d", time.Now().UnixNano())
	if _, err = base.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer base.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `CREATE TABLE public.entries(title_key text,board_id text,account uuid,sub integer,score bigint,updated timestamptz,display_name text,PRIMARY KEY(title_key,board_id,account,sub))`)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../deploy/score-moderation.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(raw)); err != nil {
		t.Fatal(err)
	}
	actor := "00000000-0000-0000-0000-000000000001"
	token := "score-http-fixture"
	_, err = pool.Exec(ctx, `INSERT INTO users(id,online_id,online_id_normalized,email,email_normalized,password_hash,display_name,administrator) VALUES($1,'fixture','fixture','fixture@example.invalid','fixture@example.invalid','unused','Fixture',false)`, actor)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO sessions(id,user_id,token_hash,client_id,expires_at) VALUES('00000000-0000-0000-0000-000000000002',$1,$2,'fixture',now()+interval '1 hour')`, actor, auth.TokenHash(token))
	if err != nil {
		t.Fatal(err)
	}
	when := time.Now().UTC().Truncate(time.Microsecond)
	_, err = pool.Exec(ctx, `INSERT INTO entries VALUES('game','1',$1,7,9223372036854775806,$2,'Fixture')`, actor, when)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{db: pool, cfg: config.Config{AdminScoreDatabaseURL: u.String()}}
	input := map[string]any{"title": "game", "board": "1", "account": actor, "sub": 7, "score": "9223372036854775806", "updated": when, "reason": "disputed result"}
	request := func(method, bearer string, want int) map[string]any {
		t.Helper()
		data, _ := json.Marshal(input)
		r := httptest.NewRequest(method, "/v1/admin/score/entries", bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		if method == "GET" {
			s.adminScoreEntries(w, r)
		} else {
			s.adminDeleteScore(w, r)
		}
		if w.Code != want {
			t.Fatalf("%s got %d want %d: %s", method, w.Code, want, w.Body.String())
		}
		var result map[string]any
		json.Unmarshal(w.Body.Bytes(), &result)
		return result
	}
	request("POST", "", 401)
	request("POST", token, 403)
	request("GET", token, 403)
	if _, err = pool.Exec(ctx, `UPDATE users SET administrator=true WHERE id=$1`, actor); err != nil {
		t.Fatal(err)
	}
	result := request("GET", token, 200)
	items := result["items"].([]any)
	if len(items) != 1 {
		t.Fatal("reader missing entry")
	}
	entry := items[0].(map[string]any)
	if entry["score"] != input["score"] || entry["sub"] != float64(7) {
		t.Fatal("score precision or full key lost")
	}
	input["updated"] = entry["updated"]
	input["reason"] = " "
	request("POST", token, 400)
	input["reason"] = "disputed result"
	request("POST", token, 200)
	request("POST", token, 409)
	var count int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM score_moderation_audit WHERE actor=$1 AND sub=7 AND score=9223372036854775806 AND reason='disputed result'`, actor).Scan(&count); err != nil || count != 1 {
		t.Fatalf("audit missing %d %v", count, err)
	}
	if len(request("GET", token, 200)["items"].([]any)) != 0 {
		t.Fatal("deleted score still visible")
	}
	if _, err = pool.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE user_id=$1`, actor); err != nil {
		t.Fatal(err)
	}
	request("POST", token, 401)
}

package server

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestScoreModerationAtomicAudit(t *testing.T) {
	dsn := os.Getenv("PSN_DATABASE_URL")
	if dsn == "" {
		t.Skip("PSN_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	schema := fmt.Sprintf("score_moderation_%d", time.Now().UnixNano())
	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	_, err = conn.Exec(ctx, `CREATE TABLE `+schema+`.entries(title_key text,board_id text,account uuid,sub integer,score bigint,updated timestamptz,PRIMARY KEY(title_key,board_id,account,sub))`)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../deploy/score-moderation.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, strings.ReplaceAll(string(raw), "public.", schema+".")); err != nil {
		t.Fatal(err)
	}
	actor := "00000000-0000-0000-0000-000000000001"
	when := time.Now().UTC().Truncate(time.Microsecond)
	_, err = conn.Exec(ctx, `INSERT INTO `+schema+`.entries VALUES('game','1',$1,0,100,$2),('game','1',$1,1,200,$2)`, actor, when)
	if err != nil {
		t.Fatal(err)
	}
	query := `SELECT ` + schema + `.admin_delete_score($1,$2,'game','1',$1,0,$3,$4)`
	var audit *int64
	if err = conn.QueryRow(ctx, query, actor, "stale", int64(99), when).Scan(&audit); err != nil || audit != nil {
		t.Fatalf("stale deletion: %v %v", audit, err)
	}
	if err = conn.QueryRow(ctx, query, actor, " ", int64(100), when).Scan(&audit); err == nil {
		t.Fatal("empty reason accepted")
	}
	// Failed audit must restore the deleted row within the same statement.
	if _, err = conn.Exec(ctx, `ALTER TABLE `+schema+`.score_moderation_audit ADD CONSTRAINT simulate_failure CHECK (reason <> 'audit failure')`); err != nil {
		t.Fatal(err)
	}
	if err = conn.QueryRow(ctx, query, actor, "audit failure", int64(100), when).Scan(&audit); err == nil {
		t.Fatal("audit failure ignored")
	}
	if err = conn.QueryRow(ctx, query, actor, "disputed result", int64(100), when).Scan(&audit); err != nil || audit == nil {
		t.Fatalf("deletion failed: %v", err)
	}
	var entries, audits int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM `+schema+`.entries`).Scan(&entries); err != nil || entries != 1 {
		t.Fatalf("other sub affected: %d %v", entries, err)
	}
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM `+schema+`.score_moderation_audit WHERE actor=$1 AND reason='disputed result' AND sub=0 AND score=100`, actor).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("audit missing: %d %v", audits, err)
	}
	if err = conn.QueryRow(ctx, query, actor, "retry", int64(100), when).Scan(&audit); err != nil || audit != nil {
		t.Fatal("duplicate deletion audited")
	}
}

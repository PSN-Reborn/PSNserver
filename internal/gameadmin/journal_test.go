package gameadmin

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDatabaseJournalAtomicAuditAndRecovery(t *testing.T) {
	dsn := os.Getenv("PSN_DATABASE_URL")
	if dsn == "" {
		t.Skip("PSN_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	base, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	schema := fmt.Sprintf("registry_test_%d", time.Now().UnixNano())
	if _, err = base.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer base.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	actor := "00000000-0000-0000-0000-000000000001"
	_, err = pool.Exec(ctx, `INSERT INTO users(id,online_id,online_id_normalized,email,email_normalized,password_hash,display_name,administrator) VALUES($1,'fixture','fixture','fixture@example.invalid','fixture@example.invalid','unused','Fixture',true)`, actor)
	if err != nil {
		t.Fatal(err)
	}
	j := &DatabaseJournal{DB: pool, Actor: actor, Reason: "integration apply"}
	if err = j.Begin(ctx, "old", "new"); err != nil {
		t.Fatal(err)
	}
	other := &DatabaseJournal{DB: pool, Actor: actor, Reason: "conflict"}
	if err = other.Begin(ctx, "old", "other"); err == nil {
		t.Fatal("parallel pending operation accepted")
	}
	recovered := &DatabaseJournal{DB: pool}
	previous, next, err := recovered.Pending(ctx)
	if err != nil || previous != "old" || next != "new" {
		t.Fatalf("pending operation missing: %v", err)
	}
	if err = recovered.Finish(ctx, "rolled_back"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE action IN ('registry.apply.started','registry.apply.rolled_back')`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("audit count=%d error=%v", count, err)
	}
	if err = j.Begin(ctx, "old", "new"); err != nil {
		t.Fatal(err)
	}
	if err = j.Finish(ctx, "applied"); err != nil {
		t.Fatal(err)
	}
	_, next, err = j.Pending(ctx)
	if err != nil || next != "" {
		t.Fatal("completed operation remains pending")
	}
}

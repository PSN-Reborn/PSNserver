package database

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestMigrations(t *testing.T) {
	url := os.Getenv("PSN_DATABASE_URL")
	if url == "" {
		t.Fatal("PSN_DATABASE_URL required for integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal("repeat migration:", err)
	}
	if err := CheckSchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
}

package sessions

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/database"
)

func TestConcurrentRefreshRevokesFamily(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, os.Getenv("PSN_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	id, err := auth.NewID()
	if err != nil {
		t.Fatal(err)
	}
	// Store tests do not authenticate passwords; the HTTP tests cover Argon2.
	hash := "test-only stored verifier"
	if _, err := pool.Exec(ctx, `INSERT INTO users(id,online_id,online_id_normalized,email,email_normalized,password_hash,display_name) VALUES($1,$2,$2,$3,$3,$4,'Session Test')`, id, "S"+id[:8], id+"@example.test", hash); err != nil {
		t.Fatal(err)
	}
	store := Store{Pool: pool, AccessTTL: 15 * time.Minute}
	credentials, err := store.Create(ctx, id, "test", hash)
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	results := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			_, err := store.Rotate(ctx, credentials.RefreshToken)
			results <- err
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	successes, invalid := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrInvalid) {
			invalid++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || invalid != 1 {
		t.Fatalf("refresh results: successes=%d invalid=%d", successes, invalid)
	}
	var revoked bool
	if err := pool.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM sessions WHERE id=$1`, credentials.SessionID).Scan(&revoked); err != nil {
		t.Fatal(err)
	}
	if !revoked {
		t.Fatal("replay did not revoke family")
	}
}

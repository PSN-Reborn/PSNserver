package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

func socialCursor(w http.ResponseWriter, r *http.Request) (string, bool) {
	cursor := r.URL.Query().Get("after")
	if cursor == "" {
		return "00000000-0000-0000-0000-000000000000", true
	}
	if !validUserID(cursor) {
		writeError(w, http.StatusBadRequest, "invalid pagination cursor")
		return "", false
	}
	return cursor, true
}

// Every relationship mutation takes the same transaction lock, including block.
// Hash collisions only serialize unrelated pairs; they cannot weaken isolation.
func lockSocialPair(ctx context.Context, tx pgx.Tx, first, second string) error {
	if first > second {
		first, second = second, first
	}
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, first+":"+second)
	return err
}

func validUserID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index, character := range value {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			if character != '-' {
				return false
			}
		} else if !strings.ContainsRune("0123456789abcdef", character) {
			return false
		}
	}
	return true
}

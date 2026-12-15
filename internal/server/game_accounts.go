package server

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NewGameAccounts serves the private Unix socket used by the game protocol adapters.
// Keep this handler off the public HTTP listener.
func NewGameAccounts(db *pgxpool.Pool, signer *compat.NativeTicketSigner) http.Handler {
	type account struct {
		AccountID string `json:"account"`
		OnlineID  string `json:"online"`
	}
	writeAccount := func(w http.ResponseWriter, row pgx.Row, missing int) {
		var result account
		switch err := row.Scan(&result.AccountID, &result.OnlineID); {
		case errors.Is(err, pgx.ErrNoRows):
			http.Error(w, http.StatusText(missing), missing)
		case err != nil:
			http.Error(w, "account service unavailable", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, result)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ticket", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 0x800))
		if err != nil {
			http.Error(w, "invalid ticket", http.StatusUnauthorized)
			return
		}
		id, err := signer.Verify(raw, time.Now())
		if err != nil {
			http.Error(w, "invalid ticket", http.StatusUnauthorized)
			return
		}
		writeAccount(w, db.QueryRow(r.Context(), `SELECT id,online_id FROM users
			WHERE id=$1 AND online_id=$2 AND account_epoch=$3 AND status='active'`,
			id.AccountID, id.OnlineID, id.Epoch), http.StatusUnauthorized)
	})
	mux.HandleFunc("GET /account/{id}", func(w http.ResponseWriter, r *http.Request) {
		var id pgtype.UUID
		if err := id.Scan(r.PathValue("id")); err != nil || !id.Valid {
			http.NotFound(w, r)
			return
		}
		writeAccount(w, db.QueryRow(r.Context(), `SELECT id,online_id FROM users WHERE id=$1 AND status='active'`, id), http.StatusNotFound)
	})
	mux.HandleFunc("GET /online/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !onlineIDPattern.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		writeAccount(w, db.QueryRow(r.Context(), `SELECT id,online_id FROM users WHERE online_id_normalized=$1 AND status='active'`, strings.ToLower(id)), http.StatusNotFound)
	})
	return mux
}

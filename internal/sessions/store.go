package sessions

import (
	"context"
	"errors"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalid = errors.New("invalid session credential")

const refreshLifetime = 30 * 24 * time.Hour

type Credentials struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	SessionID    string `json:"session_id"`
}

type Store struct {
	Pool      *pgxpool.Pool
	AccessTTL time.Duration
}

func (s Store) credentials(sessionID string) (Credentials, error) {
	access, err := auth.NewToken()
	if err != nil {
		return Credentials{}, err
	}
	refresh, err := auth.NewToken()
	if err != nil {
		return Credentials{}, err
	}
	return Credentials{AccessToken: access, RefreshToken: refresh, TokenType: "Bearer", ExpiresIn: int64(s.AccessTTL.Seconds()), SessionID: sessionID}, nil
}

// Create rechecks the password hash under the account lock. A concurrent
// password change or suspension cannot issue a session from stale credentials.
func (s Store) Create(ctx context.Context, userID, clientID, verifiedHash string) (Credentials, error) {
	id, err := auth.NewID()
	if err != nil {
		return Credentials{}, err
	}
	credentials, err := s.credentials(id)
	if err != nil {
		return Credentials{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Credentials{}, err
	}
	defer tx.Rollback(context.Background())
	var currentHash, status string
	if err := tx.QueryRow(ctx, `SELECT password_hash,status FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&currentHash, &status); err != nil {
		return Credentials{}, err
	}
	if status != "active" || currentHash != verifiedHash {
		return Credentials{}, ErrInvalid
	}
	now := time.Now()
	if _, err := tx.Exec(ctx, `INSERT INTO sessions(id,user_id,token_hash,client_id,expires_at,refresh_expires_at) VALUES($1,$2,$3,$4,$5,$6)`, id, userID, auth.TokenHash(credentials.AccessToken), clientID, now.Add(s.AccessTTL), now.Add(refreshLifetime)); err != nil {
		return Credentials{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO session_refresh_tokens(token_hash,session_id) VALUES($1,$2)`, auth.TokenHash(credentials.RefreshToken), id); err != nil {
		return Credentials{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Credentials{}, err
	}
	return credentials, nil
}

// Rotate retains consumed verifiers until the session is removed so replay
// revokes the entire family, including the most recently issued access token.
func (s Store) Rotate(ctx context.Context, token string) (Credentials, error) {
	if len(token) != 43 {
		return Credentials{}, ErrInvalid
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Credentials{}, err
	}
	defer tx.Rollback(context.Background())
	var sessionID string
	var consumed *time.Time
	var valid bool
	err = tx.QueryRow(ctx, `SELECT s.id,t.consumed_at,s.revoked_at IS NULL AND s.refresh_expires_at>now() AND u.status='active' FROM session_refresh_tokens t JOIN sessions s ON s.id=t.session_id JOIN users u ON u.id=s.user_id WHERE t.token_hash=$1 FOR UPDATE OF s,t`, auth.TokenHash(token)).Scan(&sessionID, &consumed, &valid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credentials{}, ErrInvalid
	}
	if err != nil {
		return Credentials{}, err
	}
	if consumed != nil {
		if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at=COALESCE(revoked_at,now()) WHERE id=$1`, sessionID); err != nil {
			return Credentials{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Credentials{}, err
		}
		return Credentials{}, ErrInvalid
	}
	if !valid {
		return Credentials{}, ErrInvalid
	}
	credentials, err := s.credentials(sessionID)
	if err != nil {
		return Credentials{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE session_refresh_tokens SET consumed_at=now() WHERE token_hash=$1`, auth.TokenHash(token)); err != nil {
		return Credentials{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO session_refresh_tokens(token_hash,session_id) VALUES($1,$2)`, auth.TokenHash(credentials.RefreshToken), sessionID); err != nil {
		return Credentials{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE sessions SET token_hash=$1,expires_at=$2,last_activity_at=now() WHERE id=$3`, auth.TokenHash(credentials.AccessToken), time.Now().Add(s.AccessTTL), sessionID); err != nil {
		return Credentials{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Credentials{}, err
	}
	return credentials, nil
}

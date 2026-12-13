package server

import (
	"context"
	"errors"
	"strings"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/PSN-Reborn/PSNserver/internal/database"
)

func registrationOnlineIDValid(onlineID string) bool {
	reserved := strings.Contains("|admin|administrator|system|support|moderator|sony|playstation|psn|", "|"+strings.ToLower(onlineID)+"|")
	return onlineIDPattern.MatchString(onlineID) && !reserved
}

func (s *server) createAccount(ctx context.Context, id string, request registerRequest, hash string, name compat.NativeName) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	result, err := tx.Exec(ctx, `INSERT INTO users(id, online_id, online_id_normalized, email, email_normalized, password_hash, display_name, native_first_name, native_last_name)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (id) DO NOTHING`, id, request.OnlineID, strings.ToLower(request.OnlineID), request.Email, request.Email, hash, request.DisplayName, name.First, name.Last)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		// A retry after an uncertain commit must refer to the same account.
		var matches bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users JOIN profiles ON profiles.user_id=users.id
			WHERE users.id=$1 AND online_id=$2 AND email=$3 AND password_hash=$4 AND display_name=$5
			AND native_first_name=$6 AND native_last_name=$7)`, id, request.OnlineID, request.Email, hash, request.DisplayName, name.First, name.Last).Scan(&matches)
		if err != nil {
			return err
		}
		if !matches {
			return errors.New("account creation retry does not match existing account")
		}
		return tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO profiles(user_id) VALUES($1)`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *server) nativeRegistration() *compat.NativeRegistration {
	return &compat.NativeRegistration{
		HashPassword: func(password string) (string, error) {
			select {
			case s.passwordSlots <- struct{}{}:
				defer s.releasePasswordSlot()
				return auth.HashPassword(password)
			default:
				return "", errPasswordBusy
			}
		},
		OnlineIDAvailable: func(ctx context.Context, onlineID string) (bool, error) {
			if !registrationOnlineIDValid(onlineID) {
				return false, nil
			}
			var available bool
			err := s.db.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM users WHERE online_id_normalized=$1)`, strings.ToLower(onlineID)).Scan(&available)
			return available, err
		},
		CreateAccount: func(ctx context.Context, id, email, onlineID, hash string, name compat.NativeName) error {
			if !registrationOnlineIDValid(onlineID) {
				return compat.ErrNativeRegistrationConflict
			}
			request := registerRequest{Email: email, OnlineID: onlineID, DisplayName: name.First + " " + name.Last}
			err := s.createAccount(ctx, id, request, hash, name)
			if database.IsUniqueViolation(err) {
				return compat.ErrNativeRegistrationConflict
			}
			return err
		},
	}
}

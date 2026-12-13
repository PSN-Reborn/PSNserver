package server

import (
	"context"
	"errors"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

func (s *server) nativeAccountPreferences(ctx context.Context, accountID string, epoch int64, flags compat.NativeOptIn) (bool, bool, error) {
	var row pgx.Row
	if flags.PlayStation == nil && flags.Affiliates == nil {
		row = s.db.QueryRow(ctx, `SELECT native_scex_opt_in, native_affiliates_opt_in
			FROM users WHERE id=$1 AND account_epoch=$2 AND status='active'`, accountID, epoch)
	} else {
		row = s.db.QueryRow(ctx, `UPDATE users SET native_scex_opt_in=COALESCE($3, native_scex_opt_in),
			native_affiliates_opt_in=COALESCE($4, native_affiliates_opt_in)
			WHERE id=$1 AND account_epoch=$2 AND status='active'
			RETURNING native_scex_opt_in, native_affiliates_opt_in`, accountID, epoch, flags.PlayStation, flags.Affiliates)
	}
	var playStation, affiliates bool
	err := row.Scan(&playStation, &affiliates)
	if errors.Is(err, pgx.ErrNoRows) {
		err = compat.ErrNativeCredentials
	}
	return playStation, affiliates, err
}

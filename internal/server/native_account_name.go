package server

import (
	"context"
	"errors"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

func (s *server) nativeAccountName(ctx context.Context, accountID string, epoch int64, update *compat.NativeName) (compat.NativeName, error) {
	var row pgx.Row
	if update == nil {
		row = s.db.QueryRow(ctx, `SELECT native_first_name, native_last_name FROM users
			WHERE id=$1 AND account_epoch=$2 AND status='active'`, accountID, epoch)
	} else {
		row = s.db.QueryRow(ctx, `UPDATE users SET native_first_name=$3, native_last_name=$4
			WHERE id=$1 AND account_epoch=$2 AND status='active'
			RETURNING native_first_name, native_last_name`, accountID, epoch, update.First, update.Last)
	}
	var name compat.NativeName
	err := row.Scan(&name.First, &name.Last)
	if errors.Is(err, pgx.ErrNoRows) {
		err = compat.ErrNativeCredentials
	}
	return name, err
}

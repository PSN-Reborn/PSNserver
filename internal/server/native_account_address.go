package server

import (
	"context"
	"errors"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

func (s *server) nativeAccountAddress(ctx context.Context, accountID string, epoch int64, update *compat.NativeAddress) (compat.NativeAddress, error) {
	const fields = `native_address_1, native_address_2, native_address_3, native_address_city, native_address_province, native_address_postal`
	const activeAccount = ` WHERE id=$1 AND account_epoch=$2 AND status='active'`
	var row pgx.Row
	if update == nil {
		row = s.db.QueryRow(ctx, `SELECT `+fields+` FROM users`+activeAccount, accountID, epoch)
	} else {
		row = s.db.QueryRow(ctx, `UPDATE users SET native_address_1=$3, native_address_2=$4, native_address_3=$5,
			native_address_city=$6, native_address_province=$7, native_address_postal=$8`+activeAccount+` RETURNING `+fields,
			accountID, epoch, update.Lines[0], update.Lines[1], update.Lines[2], update.City, update.Province, update.Postal)
	}
	var address compat.NativeAddress
	err := row.Scan(&address.Lines[0], &address.Lines[1], &address.Lines[2], &address.City, &address.Province, &address.Postal)
	if errors.Is(err, pgx.ErrNoRows) {
		err = compat.ErrNativeCredentials
	}
	return address, err
}

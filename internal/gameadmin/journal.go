package gameadmin

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DatabaseJournal owns one operation. Actor and Reason are supplied by the
// authenticated administrative request; they are never taken from registry JSON.
type DatabaseJournal struct {
	DB            *pgxpool.Pool
	Actor, Reason string
	id            int64
}

func (j *DatabaseJournal) Begin(ctx context.Context, previous, next string) error {
	return j.DB.QueryRow(ctx, `WITH started AS (
	 INSERT INTO game_registry_apply(actor_id,reason,previous_generation,next_generation)
	 VALUES($1,$2,$3,$4) RETURNING id,actor_id,reason
	), audited AS (
	 INSERT INTO admin_audit(actor_id,action,reason) SELECT actor_id,'registry.apply.started',reason FROM started
	) SELECT id FROM started`, j.Actor, j.Reason, previous, next).Scan(&j.id)
}

func (j *DatabaseJournal) Finish(ctx context.Context, state string) error {
	if state != "applied" && state != "rolled_back" {
		return errors.New("invalid journal result")
	}
	result, err := j.DB.Exec(ctx, `WITH finished AS (
	 UPDATE game_registry_apply SET state=$2,finished_at=now() WHERE id=$1 AND state='pending'
	 RETURNING actor_id,reason
	) INSERT INTO admin_audit(actor_id,action,reason) SELECT actor_id,'registry.apply.'||$2,reason FROM finished`, j.id, state)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return errors.New("pending operation not found")
	}
	return nil
}

func (j *DatabaseJournal) Pending(ctx context.Context) (string, string, error) {
	var previous, next string
	err := j.DB.QueryRow(ctx, `SELECT id,previous_generation,next_generation FROM game_registry_apply WHERE state='pending'`).Scan(&j.id, &previous, &next)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return previous, next, err
}

package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

var trophyGameID = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{2,31}$`)

const trophyBatchLimit = 100

type trophyUnlock struct {
	TrophyID   *int      `json:"trophy_id"`
	UnlockedAt time.Time `json:"unlocked_at"`
}

func (s *server) syncTrophies(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	gameID := r.PathValue("game")
	var request struct {
		Unlocks []trophyUnlock `json:"unlocks"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if !trophyGameID.MatchString(gameID) || len(request.Unlocks) == 0 || len(request.Unlocks) > trophyBatchLimit {
		writeError(w, http.StatusBadRequest, "invalid game or unlock batch size")
		return
	}
	latest := time.Now().Add(5 * time.Minute)
	ids := make(map[int]struct{}, len(request.Unlocks))
	for _, unlock := range request.Unlocks {
		if unlock.TrophyID == nil || *unlock.TrophyID < 0 || *unlock.TrophyID > 65535 || unlock.UnlockedAt.IsZero() || unlock.UnlockedAt.After(latest) {
			writeError(w, http.StatusBadRequest, "invalid trophy ID or unlock time")
			return
		}
		if _, duplicate := ids[*unlock.TrophyID]; duplicate {
			writeError(w, http.StatusBadRequest, "duplicate trophy ID within batch")
			return
		}
		ids[*unlock.TrophyID] = struct{}{}
	}
	// Overlapping batches acquire unique index entries in the same order.
	slices.SortFunc(request.Unlocks, func(a, b trophyUnlock) int { return *a.TrophyID - *b.TrophyID })
	ctx := r.Context()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start synchronization")
		return
	}
	defer tx.Rollback(context.Background())
	var inserted int64
	for _, unlock := range request.Unlocks {
		result, err := tx.Exec(ctx, `INSERT INTO trophy_unlocks(user_id,game_id,trophy_id,unlocked_at)
VALUES($1,$2,$3,$4) ON CONFLICT (user_id,game_id,trophy_id) DO NOTHING`, userID, gameID, *unlock.TrophyID, unlock.UnlockedAt)
		if err != nil {
			var postgresError *pgconn.PgError
			if errors.As(err, &postgresError) && postgresError.ConstraintName == "trophy_unlocks_game_id_trophy_id_fkey" {
				writeError(w, http.StatusNotFound, "unknown trophy definition")
				return
			}
			writeError(w, http.StatusInternalServerError, "could not store trophy unlock")
			return
		}
		inserted += result.RowsAffected()
	}
	if err := tx.Commit(ctx); err != nil {
		writeError(w, http.StatusInternalServerError, "could not commit trophy unlocks")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Inserted int64 `json:"inserted"`
		Existing int64 `json:"existing"`
	}{Inserted: inserted, Existing: int64(len(request.Unlocks)) - inserted})
}

type trophyEntry struct {
	ID         int        `json:"trophy_id"`
	Title      string     `json:"title"`
	Grade      string     `json:"grade"`
	UnlockedAt *time.Time `json:"unlocked_at"`
}

func (s *server) listTrophies(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	gameID := r.PathValue("game")
	if !trophyGameID.MatchString(gameID) {
		writeError(w, http.StatusBadRequest, "invalid game ID")
		return
	}
	after := -1
	if value := r.URL.Query().Get("after"); value != "" {
		var err error
		after, err = strconv.Atoi(value)
		if err != nil || after < 0 || after > 65535 {
			writeError(w, http.StatusBadRequest, "invalid trophy cursor")
			return
		}
	}
	response := struct {
		GameID   string        `json:"game_id"`
		Title    string        `json:"title"`
		Total    int           `json:"total"`
		Unlocked int           `json:"unlocked"`
		Trophies []trophyEntry `json:"trophies"`
	}{GameID: gameID, Trophies: make([]trophyEntry, 0)}
	// A single snapshot keeps counts and unlock entries consistent during sync.
	rows, err := s.db.Query(r.Context(), `WITH catalog AS (
SELECT d.trophy_id,d.title,d.grade,u.unlocked_at FROM trophy_definitions d
LEFT JOIN trophy_unlocks u ON u.game_id=d.game_id AND u.trophy_id=d.trophy_id AND u.user_id=$2
WHERE d.game_id=$1
), summary AS (
SELECT count(*) AS total,count(unlocked_at) AS unlocked FROM catalog
)
SELECT g.title,s.total,s.unlocked,p.trophy_id,p.title,p.grade,p.unlocked_at
FROM trophy_games g CROSS JOIN summary s LEFT JOIN LATERAL (
    SELECT * FROM catalog WHERE trophy_id>$3 ORDER BY trophy_id LIMIT 100
) p ON true WHERE g.id=$1 ORDER BY p.trophy_id`, gameID, userID, after)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read trophies")
		return
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		found = true
		var id *int
		var title, grade *string
		var unlocked *time.Time
		if err := rows.Scan(&response.Title, &response.Total, &response.Unlocked, &id, &title, &grade, &unlocked); err != nil {
			writeError(w, http.StatusInternalServerError, "could not read trophies")
			return
		}
		if id != nil {
			response.Trophies = append(response.Trophies, trophyEntry{ID: *id, Title: *title, Grade: *grade, UnlockedAt: unlocked})
		}
	}
	if rows.Err() != nil {
		writeError(w, http.StatusInternalServerError, "could not read trophies")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "game not found")
		return
	}
	writeJSON(w, http.StatusOK, response)
}

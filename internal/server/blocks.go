package server

import "net/http"

type blockedUser struct {
	ID       string `json:"id"`
	OnlineID string `json:"online_id"`
}

func (s *server) listBlocks(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	cursor, ok := socialCursor(w, r)
	if !ok {
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT u.id,u.online_id FROM blocked_users b JOIN users u ON u.id=b.blocked_id WHERE b.blocker_id=$1 AND u.id>$2 ORDER BY u.id LIMIT 100`, id, cursor)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list blocks")
		return
	}
	defer rows.Close()
	result := make([]blockedUser, 0)
	for rows.Next() {
		var user blockedUser
		if err := rows.Scan(&user.ID, &user.OnlineID); err != nil {
			writeError(w, http.StatusInternalServerError, "could not list blocks")
			return
		}
		result = append(result, user)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list blocks")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Blocks []blockedUser `json:"blocks"`
	}{Blocks: result})
}

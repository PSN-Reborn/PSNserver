package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type message struct {
	ID              int64      `json:"id,string"`
	SenderID        string     `json:"sender_id"`
	RecipientID     string     `json:"recipient_id"`
	ClientMessageID string     `json:"client_message_id"`
	Body            string     `json:"body"`
	CreatedAt       time.Time  `json:"created_at"`
	ReadAt          *time.Time `json:"read_at"`
}

func (s *server) sendMessage(w http.ResponseWriter, r *http.Request) {
	sender, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	var request struct {
		RecipientID     string `json:"recipient_id"`
		ClientMessageID string `json:"client_message_id"`
		Body            string `json:"body"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if !validUserID(request.RecipientID) || !validUserID(request.ClientMessageID) || sender == request.RecipientID || len(request.Body) > 4096 || strings.TrimSpace(request.Body) == "" {
		writeError(w, http.StatusBadRequest, "invalid message")
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not store message")
		return
	}
	defer tx.Rollback(context.Background())
	// Share the relationship lock with block/removal so a committed block
	// cannot race with acceptance of a new message.
	if err := lockSocialPair(r.Context(), tx, sender, request.RecipientID); err != nil {
		writeError(w, http.StatusInternalServerError, "could not lock conversation")
		return
	}
	var allowed bool
	err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM friendships f JOIN users u ON u.id=f.friend_id WHERE f.user_id=$1 AND f.friend_id=$2 AND u.status='active') AND NOT EXISTS(SELECT 1 FROM blocked_users WHERE (blocker_id=$1 AND blocked_id=$2) OR (blocker_id=$2 AND blocked_id=$1))`, sender, request.RecipientID).Scan(&allowed)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not authorize message")
		return
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "messages require an unblocked friendship")
		return
	}
	var stored message
	err = tx.QueryRow(r.Context(), `INSERT INTO messages(sender_id,recipient_id,client_message_id,body) VALUES($1,$2,$3,$4) ON CONFLICT(sender_id,client_message_id) DO NOTHING RETURNING id,sender_id,recipient_id,client_message_id,body,created_at,read_at`, sender, request.RecipientID, request.ClientMessageID, request.Body).Scan(&stored.ID, &stored.SenderID, &stored.RecipientID, &stored.ClientMessageID, &stored.Body, &stored.CreatedAt, &stored.ReadAt)
	status := http.StatusCreated
	if errors.Is(err, pgx.ErrNoRows) {
		status = http.StatusOK
		err = tx.QueryRow(r.Context(), `SELECT id,sender_id,recipient_id,client_message_id,body,created_at,read_at FROM messages WHERE sender_id=$1 AND client_message_id=$2`, sender, request.ClientMessageID).Scan(&stored.ID, &stored.SenderID, &stored.RecipientID, &stored.ClientMessageID, &stored.Body, &stored.CreatedAt, &stored.ReadAt)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not store message")
		return
	}
	if stored.RecipientID != request.RecipientID || stored.Body != request.Body {
		writeError(w, http.StatusConflict, "client_message_id already used for different content")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "could not commit message")
		return
	}
	if status == http.StatusCreated {
		s.notify(stored.RecipientID, "message.received", strconv.FormatInt(stored.ID, 10))
	}
	writeJSON(w, status, stored)
}

func (s *server) messageHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	peer := r.PathValue("id")
	if !validUserID(peer) || peer == id {
		writeError(w, http.StatusBadRequest, "invalid conversation user")
		return
	}
	after := int64(0)
	if value := r.URL.Query().Get("after"); value != "" {
		var err error
		after, err = strconv.ParseInt(value, 10, 64)
		if err != nil || after < 0 {
			writeError(w, http.StatusBadRequest, "invalid message cursor")
			return
		}
	}
	rows, err := s.db.Query(r.Context(), `SELECT id,sender_id,recipient_id,client_message_id,body,created_at,read_at FROM messages WHERE LEAST(sender_id,recipient_id)=LEAST($1::uuid,$2::uuid) AND GREATEST(sender_id,recipient_id)=GREATEST($1::uuid,$2::uuid) AND id>$3 ORDER BY id LIMIT 100`, id, peer, after)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read messages")
		return
	}
	defer rows.Close()
	result := make([]message, 0)
	for rows.Next() {
		var stored message
		if err := rows.Scan(&stored.ID, &stored.SenderID, &stored.RecipientID, &stored.ClientMessageID, &stored.Body, &stored.CreatedAt, &stored.ReadAt); err != nil {
			writeError(w, http.StatusInternalServerError, "could not read messages")
			return
		}
		result = append(result, stored)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not read messages")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Messages []message `json:"messages"`
	}{Messages: result})
}

func (s *server) readMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	messageID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || messageID < 1 {
		writeError(w, http.StatusBadRequest, "invalid message ID")
		return
	}
	result, err := s.db.Exec(r.Context(), `UPDATE messages SET read_at=COALESCE(read_at,now()) WHERE id=$1 AND recipient_id=$2`, messageID, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not mark message read")
		return
	}
	if result.RowsAffected() != 1 {
		writeError(w, http.StatusNotFound, "message not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) unreadMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	var count int64
	if err := s.db.QueryRow(r.Context(), `SELECT count(*) FROM messages WHERE recipient_id=$1 AND read_at IS NULL`, id).Scan(&count); err != nil {
		writeError(w, http.StatusInternalServerError, "could not count unread messages")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Count int64 `json:"count"`
	}{Count: count})
}

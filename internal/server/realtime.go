package server

import (
	"context"
	"net/http"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/realtime"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const realtimeProtocol = "psn-reborn.v1"

func (s *server) notify(userID, eventType, resourceID string) {
	s.hub.Publish(userID, realtime.Event{Version: 1, Type: eventType, Data: struct {
		ID string `json:"id"`
	}{ID: resourceID}})
	if eventType == "message.received" {
		s.nativeEvents.Publish(userID, realtime.Event{Type: eventType})
	}
}

func (s *server) nativeSocialChanged(first, second string) {
	event := realtime.Event{Type: "social.changed"}
	s.nativeEvents.Publish(first, event)
	s.nativeEvents.Publish(second, event)
}

func (s *server) realtime(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	select {
	case s.socketSlots <- struct{}{}:
		defer func() { <-s.socketSlots }()
	default:
		writeError(w, http.StatusTooManyRequests, "connection capacity reached")
		return
	}
	connection, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{realtimeProtocol}})
	if err != nil {
		return
	}
	defer connection.CloseNow()
	if connection.Subprotocol() != realtimeProtocol {
		connection.Close(websocket.StatusPolicyViolation, "subprotocol required")
		return
	}
	client := s.hub.Connect(userID)
	if client == nil {
		connection.Close(websocket.StatusTryAgainLater, "too many connections")
		return
	}
	defer func() {
		s.hub.Disconnect(client)
		s.nativePresenceChanged(userID, true)
	}()
	s.nativePresenceChanged(userID, false)
	ctx := connection.CloseRead(s.shutdown)
	if !writeRealtime(ctx, connection, realtime.Event{Version: 1, Type: "ready"}) {
		return
	}
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-client.Done():
			return
		case <-heartbeat.C:
			if !s.sessionStillActive(ctx, r, userID) {
				return
			}
			pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := connection.Ping(pingCtx)
			cancel()
			if err != nil {
				return
			}
		case event := <-client.Events():
			if !s.sessionStillActive(ctx, r, userID) || !writeRealtime(ctx, connection, event) {
				return
			}
		}
	}
}

func writeRealtime(ctx context.Context, connection *websocket.Conn, event realtime.Event) bool {
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return wsjson.Write(deadline, connection, event) == nil
}

func (s *server) sessionStillActive(ctx context.Context, r *http.Request, expected string) bool {
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	id, ok := s.authenticate(r.WithContext(deadline))
	return ok && id == expected
}

func (s *server) presence(w http.ResponseWriter, r *http.Request) {
	viewer, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	target := r.PathValue("id")
	if !validUserID(target) {
		writeError(w, http.StatusBadRequest, "invalid user ID")
		return
	}
	var visible bool
	err := s.db.QueryRow(r.Context(), `SELECT EXISTS (
SELECT 1 FROM users u JOIN profiles p ON p.user_id=u.id
WHERE u.id=$2 AND u.status='active' AND (u.id=$1 OR (p.privacy<>'private'
AND EXISTS (SELECT 1 FROM friendships WHERE user_id=$1 AND friend_id=$2)
AND NOT EXISTS (SELECT 1 FROM blocked_users WHERE (blocker_id=$1 AND blocked_id=$2) OR (blocker_id=$2 AND blocked_id=$1))))
)`, viewer, target).Scan(&visible)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read presence")
		return
	}
	if !visible {
		writeError(w, http.StatusNotFound, "presence not available")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Online bool `json:"online"`
	}{Online: s.hub.Online(target)})
}

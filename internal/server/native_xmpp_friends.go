package server

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

func (s *server) nativeFriendPresence(conn net.Conn, stanza nativeXMPPStanza, id compat.TicketIdentity) bool {
	switch stanza.Type {
	case "subscribe", "subscribed", "unsubscribe", "unsubscribed":
	default:
		return true
	}
	err := s.mutateNativeFriend(id, stanza.To, stanza.Type)
	if err == nil {
		return true
	}
	condition := "service-unavailable"
	if errors.Is(err, pgx.ErrNoRows) {
		condition = "not-allowed"
	}
	return sendXMPP(conn, `<presence type="error"><error type="cancel"><`+condition+` xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></presence>`)
}

func (s *server) mutateNativeFriend(id compat.TicketIdentity, address, operation string) error {
	address, _, _ = strings.Cut(address, "/")
	name, domain, _ := strings.Cut(address, "@")
	if !onlineIDPattern.MatchString(name) || !nativeProfileDomain.MatchString(domain) || strings.EqualFold(name, id.OnlineID) {
		return pgx.ErrNoRows
	}
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var target string
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE online_id_normalized=$1 AND status='active'`, strings.ToLower(name)).Scan(&target); err != nil {
		return err
	}
	if err := lockSocialPair(ctx, tx, id.AccountID, target); err != nil {
		return err
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT true FROM users WHERE id=$1 AND account_epoch=$2 AND status='active' FOR SHARE`, id.AccountID, id.Epoch).Scan(&active); err != nil {
		return err
	}
	var blocked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM blocked_users WHERE (blocker_id=$1 AND blocked_id=$2) OR (blocker_id=$2 AND blocked_id=$1))`, id.AccountID, target).Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return pgx.ErrNoRows
	}
	var event, resource string
	switch operation {
	case "subscribe":
		requestID, err := auth.NewID()
		if err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `INSERT INTO friend_requests(id,sender_id,recipient_id)
			SELECT $3,$1,$2 WHERE NOT EXISTS (SELECT 1 FROM friendships WHERE user_id=$1 AND friend_id=$2) ON CONFLICT DO NOTHING`, id.AccountID, target, requestID)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 1 {
			event, resource = "friend.requested", requestID
		}
	case "subscribed":
		result, err := tx.Exec(ctx, `DELETE FROM friend_requests WHERE recipient_id=$1 AND sender_id=$2`, id.AccountID, target)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 1 {
			if _, err := tx.Exec(ctx, `INSERT INTO friendships(user_id,friend_id) VALUES($1,$2),($2,$1) ON CONFLICT DO NOTHING`, id.AccountID, target); err != nil {
				return err
			}
			event, resource = "friend.accepted", id.AccountID
		}
	case "unsubscribe", "unsubscribed":
		if _, err := tx.Exec(ctx, `DELETE FROM friendships WHERE (user_id=$1 AND friend_id=$2) OR (user_id=$2 AND friend_id=$1)`, id.AccountID, target); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM friend_requests WHERE (sender_id=$1 AND recipient_id=$2) OR (sender_id=$2 AND recipient_id=$1)`, id.AccountID, target); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if event != "" {
		s.notify(target, event, resource)
	}
	return nil
}

func (s *server) nativePendingFriends(conn net.Conn, id compat.TicketIdentity, previous map[string]string) (map[string]string, bool) {
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT f.id,u.online_id FROM friend_requests f JOIN users u ON u.id=f.sender_id
		WHERE f.recipient_id=$1 AND u.status='active' AND NOT EXISTS (
		SELECT 1 FROM blocked_users b WHERE (b.blocker_id=$1 AND b.blocked_id=u.id) OR (b.blocker_id=u.id AND b.blocked_id=$1))
		ORDER BY f.created_at DESC, f.id LIMIT 100`, id.AccountID)
	if err != nil {
		return previous, false
	}
	current := make(map[string]string)
	defer rows.Close()
	for rows.Next() {
		var requestID, name string
		if err := rows.Scan(&requestID, &name); err != nil {
			return previous, false
		}
		current[requestID] = name
	}
	if rows.Err() != nil {
		return previous, false
	}
	for key, name := range current {
		if previous[key] == "" && !sendXMPP(conn, `<presence from="`+xmppEscape(name)+`@us.np.np.playstation.net" type="subscribe"/>`) {
			return previous, false
		}
	}
	return current, true
}

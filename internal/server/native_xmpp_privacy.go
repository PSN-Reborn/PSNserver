package server

import (
	"context"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/PSN-Reborn/PSNserver/internal/realtime"
	"github.com/jackc/pgx/v5"
)

const (
	xmppPrivacy     = "jabber:iq:privacy"
	xmppSonyPrivacy = "http://playstation.net/np/rt/iq/privacy"
)

type nativePrivacyQuery struct {
	List    *nativePrivacyList `xml:"list"`
	Active  *nativePrivacyList `xml:"active"`
	Default *nativePrivacyList `xml:"default"`
}

type nativePrivacyList struct {
	Name  string              `xml:"name,attr"`
	Items []nativePrivacyItem `xml:"item"`
}

type nativePrivacyItem struct {
	Type   string `xml:"type,attr"`
	Value  string `xml:"value,attr"`
	Action string `xml:"action,attr"`
	Order  string `xml:"order,attr"`
}

type nativePrivacyPush struct {
	stanza string
	source net.Conn
}

func (s *server) nativePrivacyIQ(conn net.Conn, stanza nativeXMPPStanza, id compat.TicketIdentity, namespace string, query *nativePrivacyQuery) bool {
	// Typed privacy queries are decoded separately from the generic IQ children.
	s.logger.Info("native XMPP privacy IQ", "type", stanza.Type, "namespace", namespace,
		"has_list", query.List != nil, "has_active", query.Active != nil, "has_default", query.Default != nil)
	reply := `<iq type="result" id="` + xmppEscape(stanza.ID) + `">`
	if stanza.Type == "get" {
		payload, err := s.nativePrivacyList(id, namespace, query.List)
		if err == nil {
			return sendXMPP(conn, reply+payload+`</iq>`)
		}
	} else if stanza.Type == "set" {
		switch {
		case query.List != nil && query.Active == nil && query.Default == nil:
			err := s.setNativePrivacy(id, query.List)
			s.logger.Info("native XMPP privacy update", "named", query.List.Name != "", "items", len(query.List.Items),
				"has_remove", slices.ContainsFunc(query.List.Items, func(item nativePrivacyItem) bool { return item.Action == "remove" }), "applied", err == nil)
			if err == nil {
				// XEP-0016 §2.6: acknowledge the edit, then announce the list change.
				push := `<iq type="set" id="privacy-` + xmppEscape(stanza.ID) + `"><query xmlns="` + namespace + `"><list name="` + xmppEscape(query.List.Name) + `"/></query></iq>`
				ok := sendXMPP(conn, reply+`</iq>`+push)
				s.nativeEvents.Publish(id.AccountID, realtime.Event{Type: "privacy.changed", Data: nativePrivacyPush{stanza: push, source: conn}})
				return ok
			}
		case query.List == nil && (query.Active != nil || query.Default != nil):
			// Reborn always enforces the account block list; selection cannot disable it.
			return sendXMPP(conn, reply+`</iq>`)
		}
	}
	return sendXMPP(conn, `<iq type="error" id="`+xmppEscape(stanza.ID)+`"><error type="cancel"><not-acceptable xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`)
}

func (s *server) nativePrivacyList(id compat.TicketIdentity, namespace string, list *nativePrivacyList) (string, error) {
	payload := `<query xmlns="` + namespace + `">`
	if list == nil {
		return payload + `<active name="block"/><default name="block"/><list name="block"/></query>`, nil
	}
	ctx, cancel := context.WithTimeout(s.shutdown, 3*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT u.online_id FROM blocked_users b JOIN users u ON u.id=b.blocked_id WHERE b.blocker_id=$1 ORDER BY u.online_id`, id.AccountID)
	if err != nil {
		return "", err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	var result strings.Builder
	result.WriteString(payload + `<list name="` + xmppEscape(list.Name) + `">`)
	for i, name := range names {
		result.WriteString(`<item type="jid" action="deny" order="` + strconv.Itoa(i+1) + `" value="` + xmppEscape(name) + `@us.np.np.playstation.net"/>`)
	}
	result.WriteString(`</list></query>`)
	return result.String(), nil
}

func (s *server) setNativePrivacy(id compat.TicketIdentity, list *nativePrivacyList) error {
	if list.Name == "" || len(list.Name) > 128 || len(list.Items) > 100 {
		return pgx.ErrNoRows
	}
	ctx, cancel := context.WithTimeout(s.shutdown, 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	type change struct{ action, target string }
	changes := make([]change, 0, len(list.Items))
	// VSH 4.93 serializes an empty block list as this single catch-all item.
	if len(list.Items) == 1 && list.Items[0] == (nativePrivacyItem{Action: "allow", Order: "0"}) {
		rows, err := tx.Query(ctx, `SELECT blocked_id FROM blocked_users WHERE blocker_id=$1`, id.AccountID)
		if err != nil {
			return err
		}
		targets, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, target := range targets {
			changes = append(changes, change{"remove", target})
		}
	}
	for _, item := range list.Items {
		if item.Type == "" && item.Action == "allow" && item.Value == "" {
			continue
		}
		name, domain, _ := strings.Cut(item.Value, "@")
		if item.Type != "jid" || !onlineIDPattern.MatchString(name) || !nativeProfileDomain.MatchString(domain) || strings.EqualFold(name, id.OnlineID) ||
			(item.Action != "deny" && item.Action != "remove" && item.Action != "allow") {
			return pgx.ErrNoRows
		}
		var target string
		if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE online_id_normalized=$1`, strings.ToLower(name)).Scan(&target); err != nil {
			return err
		}
		changes = append(changes, change{item.Action, target})
	}
	slices.SortStableFunc(changes, func(a, b change) int { return strings.Compare(a.target, b.target) })
	for _, item := range changes {
		if err := lockSocialPair(ctx, tx, id.AccountID, item.target); err != nil {
			return err
		}
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT true FROM users WHERE id=$1 AND account_epoch=$2 AND status='active' FOR SHARE`, id.AccountID, id.Epoch).Scan(&active); err != nil {
		return err
	}
	for _, item := range changes {
		if item.action == "deny" {
			err = blockSocialPair(ctx, tx, id.AccountID, item.target)
		} else {
			_, err = tx.Exec(ctx, `DELETE FROM blocked_users WHERE blocker_id=$1 AND blocked_id=$2`, id.AccountID, item.target)
		}
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for _, item := range changes {
		s.nativeSocialChanged(id.AccountID, item.target)
	}
	return nil
}

package server

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/compat"
	"github.com/jackc/pgx/v5"
)

var nativeTrophyGame = regexp.MustCompile(`^NPWR[0-9]{5}_[0-9]{2}$`)

type nativeTrophySet struct {
	Game    string         `xml:"npcommid,attr"`
	Updated string         `xml:"last-updated,omitempty"`
	Entries []nativeTrophy `xml:"trophies>trophy"`
}

type nativeTrophy struct {
	ID        int    `xml:"id,attr"`
	Grade     string `xml:"type,attr"`
	Timestamp string `xml:",chardata"`
}

var nativeTrophyGrades = [...]string{"bronze", "silver", "gold", "platinum"}

type nativeTrophyCounts struct {
	Bronze   int `xml:"bronze,attr"`
	Silver   int `xml:"silver,attr"`
	Gold     int `xml:"gold,attr"`
	Platinum int `xml:"platinum,attr"`
}

type nativeTrophyLevel struct {
	Number int `xml:",chardata"`
	Base   int `xml:"base,attr"`
	Next   int `xml:"next,attr"`
}

type nativeTrophyTitle struct {
	Game    string             `xml:"npcommid,attr"`
	Updated time.Time          `xml:"last-updated"`
	Counts  nativeTrophyCounts `xml:"types"`
}

const nativeVisibleTrophyAccount = `WITH viewer AS (
	SELECT id FROM users WHERE id=$1 AND account_epoch=$2 AND online_id=$3 AND status='active'
), target AS (
	SELECT u.id FROM users u JOIN profiles p ON p.user_id=u.id CROSS JOIN viewer v
	WHERE u.online_id_normalized=$4 AND u.status='active'
	AND (u.id=v.id OR p.privacy='public' OR (p.privacy='friends' AND EXISTS (
		SELECT 1 FROM friendships f WHERE f.user_id=v.id AND f.friend_id=u.id
	))) AND NOT EXISTS (SELECT 1 FROM blocked_users b WHERE
		(b.blocker_id=v.id AND b.blocked_id=u.id) OR (b.blocker_id=u.id AND b.blocked_id=v.id))
)`

func (s *server) nativeTrophyRead(w http.ResponseWriter, r *http.Request, signer *compat.NativeTicketSigner, route string) {
	request, id, ok := readNativeTicket(w, r, signer)
	if !ok {
		return
	}
	if request.XMLName != (xml.Name{Local: "nptrophy"}) {
		http.Error(w, "invalid trophy request", http.StatusBadRequest)
		return
	}
	const maxTitles = 1024
	titleList := route == "get_title_list_privacy"
	if titleList && (request.TrophyStart < 0 || request.TrophyMax < 0 || request.TrophyMax > maxTitles) {
		http.Error(w, "invalid trophy page", http.StatusBadRequest)
		return
	}
	start := max(request.TrophyStart-1, 0)
	limit := request.TrophyMax
	if limit == 0 {
		limit = maxTitles
	}
	target := id.OnlineID
	if request.JID != "" {
		target, _, _ = strings.Cut(request.JID, "@")
		if raw, err := base64.StdEncoding.DecodeString(request.JID); err == nil && len(raw) >= 16 {
			target = strings.TrimRight(string(raw[:16]), "\x00")
		}
		if !onlineIDPattern.MatchString(target) {
			http.Error(w, "invalid trophy JID", http.StatusBadRequest)
			return
		}
	}
	if route == "get_trophies_privacy" {
		s.nativeTrophyDetails(w, r, request, id, strings.ToLower(target))
		return
	}
	if route == "get_latest_trophies_privacy" {
		s.nativeLatestTrophies(w, r, request, id, strings.ToLower(target))
		return
	}
	var active, visible bool
	var counts nativeTrophyCounts
	var titles []nativeTrophyTitle
	err := s.db.QueryRow(r.Context(), nativeVisibleTrophyAccount+`, unlocks AS (
		SELECT u.game_id,d.grade,u.unlocked_at FROM target t JOIN trophy_unlocks u ON u.user_id=t.id
		JOIN trophy_definitions d USING (game_id,trophy_id)
		WHERE u.game_id ~ '^NPWR[0-9]{5}_[0-9]{2}$' AND u.trophy_id<1024
	), page AS (
		SELECT game_id AS "Game",max(unlocked_at) AS "Updated",jsonb_build_object(
			'bronze', count(*) FILTER (WHERE grade='bronze'), 'silver', count(*) FILTER (WHERE grade='silver'),
			'gold', count(*) FILTER (WHERE grade='gold'), 'platinum', count(*) FILTER (WHERE grade='platinum')
		) AS "Counts" FROM unlocks WHERE $5
		GROUP BY game_id ORDER BY game_id LIMIT $6 OFFSET $7
	) SELECT EXISTS (SELECT 1 FROM viewer), EXISTS (SELECT 1 FROM target),
		count(*) FILTER (WHERE d.grade='bronze'), count(*) FILTER (WHERE d.grade='silver'),
		count(*) FILTER (WHERE d.grade='gold'), count(*) FILTER (WHERE d.grade='platinum'),
		COALESCE((SELECT jsonb_agg(page ORDER BY page."Game") FROM page), '[]'::jsonb)
	FROM unlocks d`, id.AccountID, id.Epoch, id.OnlineID, strings.ToLower(target), titleList, limit, start).
		Scan(&active, &visible, &counts.Bronze, &counts.Silver, &counts.Gold, &counts.Platinum, &titles)
	if err != nil {
		http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
		return
	}
	if !active {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return
	}
	if !visible {
		http.NotFound(w, r)
		return
	}
	if route != "get_multi_user_info_privacy" {
		for i := range titles {
			titles[i].Updated = titles[i].Updated.UTC().Truncate(time.Second)
		}
		writeNativeXML(w, struct {
			XMLName xml.Name            `xml:"nptrophy"`
			Result  string              `xml:"result,attr"`
			Titles  []nativeTrophyTitle `xml:"list>info"`
		}{Result: "00", Titles: titles})
		return
	}
	points := counts.Bronze*15 + counts.Silver*30 + counts.Gold*90 + counts.Platinum*180
	type summary struct {
		JID    string             `xml:"jid,attr"`
		Points int                `xml:"point"`
		Level  nativeTrophyLevel  `xml:"level"`
		Counts nativeTrophyCounts `xml:"types"`
	}
	writeNativeXML(w, struct {
		XMLName xml.Name `xml:"nptrophy"`
		Result  string   `xml:"result,attr"`
		Info    summary  `xml:"list>info"`
	}{Result: "00", Info: summary{JID: request.JID, Points: points, Level: legacyTrophyLevel(points), Counts: counts}})
}

func (s *server) nativeLatestTrophies(w http.ResponseWriter, r *http.Request, request nativeXMLRequest, id compat.TicketIdentity, target string) {
	const maxRecent = 8
	if request.TrophyMax < 0 {
		http.Error(w, "invalid trophy page", http.StatusBadRequest)
		return
	}
	limit := maxRecent
	if request.TrophyMax > 0 {
		limit = min(limit, request.TrophyMax)
	}
	rows, err := s.db.Query(r.Context(), nativeVisibleTrophyAccount+`
	SELECT EXISTS (SELECT 1 FROM viewer), EXISTS (SELECT 1 FROM target), recent.*
	FROM (SELECT 1) AS base LEFT JOIN LATERAL (
		SELECT u.game_id,u.trophy_id,d.grade,u.unlocked_at FROM target t
		JOIN trophy_unlocks u ON u.user_id=t.id JOIN trophy_definitions d USING (game_id,trophy_id)
		WHERE u.game_id ~ '^NPWR[0-9]{5}_[0-9]{2}$' AND u.trophy_id<1024
		ORDER BY u.unlocked_at DESC,u.game_id,u.trophy_id LIMIT $5
	) recent ON true
	ORDER BY recent.unlocked_at DESC,recent.game_id,recent.trophy_id`, id.AccountID, id.Epoch, id.OnlineID, target, limit)
	if err != nil {
		http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	type recentTrophy struct {
		Game string `xml:"npcommid,attr"`
		nativeTrophy
	}
	result := struct {
		XMLName xml.Name       `xml:"nptrophy"`
		Result  string         `xml:"result,attr"`
		Entries []recentTrophy `xml:"trophies>trophy"`
	}{Result: "00"}
	for rows.Next() {
		var active, visible bool
		var game, grade *string
		var trophyID *int
		var unlockedAt *time.Time
		if err := rows.Scan(&active, &visible, &game, &trophyID, &grade, &unlockedAt); err != nil {
			http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
			return
		}
		if !active {
			http.Error(w, "invalid ticket", http.StatusUnauthorized)
			return
		}
		if !visible {
			http.NotFound(w, r)
			return
		}
		if game != nil {
			result.Entries = append(result.Entries, recentTrophy{Game: *game, nativeTrophy: nativeTrophy{
				ID: *trophyID + 1, Grade: strconv.Itoa(slices.Index(nativeTrophyGrades[:], *grade)), Timestamp: unlockedAt.UTC().Format(time.RFC3339),
			}})
		}
	}
	if rows.Err() != nil {
		http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
		return
	}
	writeNativeXML(w, result)
}

func (s *server) nativeTrophyDetails(w http.ResponseWriter, r *http.Request, request nativeXMLRequest, id compat.TicketIdentity, target string) {
	if len(request.Trophies) == 0 || len(request.Trophies) > 64 {
		http.Error(w, "invalid trophy request", http.StatusBadRequest)
		return
	}
	games := make([]string, 0, len(request.Trophies))
	for _, set := range request.Trophies {
		if !nativeTrophyGame.MatchString(set.Game) || slices.Contains(games, set.Game) {
			http.Error(w, "invalid trophy set", http.StatusBadRequest)
			return
		}
		games = append(games, set.Game)
	}
	type title struct {
		nativeTrophySet
		Counts nativeTrophyCounts `xml:"types"`
	}
	expected := make(map[string]*title, len(games))
	result := struct {
		XMLName xml.Name `xml:"nptrophy"`
		Result  string   `xml:"result,attr"`
		Titles  []*title `xml:"list>info"`
	}{Result: "00"}
	for _, game := range games {
		t := &title{nativeTrophySet: nativeTrophySet{Game: game, Updated: time.Unix(0, 0).UTC().Format(time.RFC3339)}}
		expected[game] = t
		result.Titles = append(result.Titles, t)
	}
	rows, err := s.db.Query(r.Context(), nativeVisibleTrophyAccount+`
	SELECT EXISTS (SELECT 1 FROM viewer), t.id IS NOT NULL, u.game_id, u.trophy_id, d.grade, u.unlocked_at
	FROM (SELECT 1) AS base LEFT JOIN target t ON true
	LEFT JOIN trophy_unlocks u ON u.user_id=t.id AND u.game_id=ANY($5) AND u.trophy_id<1024
	LEFT JOIN trophy_definitions d USING (game_id,trophy_id)
	ORDER BY u.game_id,u.unlocked_at,u.trophy_id`, id.AccountID, id.Epoch, id.OnlineID, target, games)
	if err != nil {
		http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var active, visible bool
		var game, grade *string
		var trophyID *int
		var unlockedAt *time.Time
		if err := rows.Scan(&active, &visible, &game, &trophyID, &grade, &unlockedAt); err != nil {
			http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
			return
		}
		if !active {
			http.Error(w, "invalid ticket", http.StatusUnauthorized)
			return
		}
		if !visible {
			http.NotFound(w, r)
			return
		}
		if game == nil {
			continue
		}
		t := expected[*game]
		t.Updated = unlockedAt.UTC().Format(time.RFC3339)
		t.Entries = append(t.Entries, nativeTrophy{ID: *trophyID + 1, Grade: strconv.Itoa(slices.Index(nativeTrophyGrades[:], *grade)), Timestamp: t.Updated})
		switch *grade {
		case "bronze":
			t.Counts.Bronze++
		case "silver":
			t.Counts.Silver++
		case "gold":
			t.Counts.Gold++
		case "platinum":
			t.Counts.Platinum++
		}
	}
	if rows.Err() != nil {
		http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
		return
	}
	writeNativeXML(w, result)
}

func legacyTrophyLevel(points int) nativeTrophyLevel {
	thresholds := [...]int{0, 200, 600, 1200, 2400, 4000, 6000, 8000, 10000, 12000, 14000, 16000}
	for index, next := range thresholds[1:] {
		if points < next {
			return nativeTrophyLevel{Number: index + 1, Base: thresholds[index], Next: next}
		}
	}
	extra := (points - 16000) / 8000
	return nativeTrophyLevel{Number: 12 + extra, Base: 16000 + extra*8000, Next: 24000 + extra*8000}
}

func (s *server) nativeSyncTrophies(w http.ResponseWriter, r *http.Request, signer *compat.NativeTicketSigner) {
	request, id, ok := readNativeTicket(w, r, signer)
	if !ok {
		return
	}
	if request.XMLName != (xml.Name{Local: "nptrophy"}) || len(request.Trophies) > 64 {
		http.Error(w, "invalid trophy request", http.StatusBadRequest)
		return
	}
	sets := slices.Clone(request.Trophies)
	slices.SortFunc(sets, func(a, b nativeTrophySet) int { return strings.Compare(a.Game, b.Game) })
	ctx := r.Context()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback(context.Background())
	var account string
	err = tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 AND account_epoch=$2 AND online_id=$3 AND status='active' FOR SHARE`, id.AccountID, id.Epoch, id.OnlineID).Scan(&account)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "invalid ticket", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
		return
	}
	now := time.Now().UTC()
	for i, set := range sets {
		if !nativeTrophyGame.MatchString(set.Game) || len(set.Entries) > 1024 || (i > 0 && sets[i-1].Game == set.Game) {
			http.Error(w, "invalid trophy set", http.StatusBadRequest)
			return
		}
		slices.SortFunc(set.Entries, func(a, b nativeTrophy) int { return cmp.Compare(a.ID, b.ID) })
		for j, entry := range set.Entries {
			grade := slices.Index([]string{"0", "1", "2", "3"}, entry.Grade)
			stamp, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(entry.Timestamp))
			if entry.ID < 1 || entry.ID > 1024 || grade < 0 || parseErr != nil || stamp.Unix() < 0 || stamp.After(now.Add(5*time.Minute)) || (j > 0 && set.Entries[j-1].ID == entry.ID) {
				http.Error(w, "invalid trophy entry", http.StatusBadRequest)
				return
			}
			var defined bool
			err = tx.QueryRow(ctx, `WITH definition AS (
				SELECT game_id,trophy_id FROM trophy_definitions WHERE game_id=$2 AND trophy_id=$3 AND grade=$5
			), saved AS (
				INSERT INTO trophy_unlocks(user_id,game_id,trophy_id,unlocked_at)
				SELECT $1,game_id,trophy_id,$4 FROM definition ON CONFLICT DO NOTHING
			) SELECT EXISTS (SELECT 1 FROM definition)`, account, set.Game, entry.ID-1, stamp, nativeTrophyGrades[grade]).Scan(&defined)
			if err != nil {
				http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
				return
			}
			if !defined {
				http.Error(w, "unknown trophy definition or grade", http.StatusNotFound)
				return
			}
		}
	}
	result := struct {
		XMLName xml.Name          `xml:"nptrophy"`
		Result  string            `xml:"result,attr"`
		Sets    []nativeTrophySet `xml:"list>info"`
	}{Result: "00"}
	for _, set := range request.Trophies {
		answer := nativeTrophySet{Game: set.Game, Updated: now.Format(time.RFC3339)}
		rows, err := tx.Query(ctx, `SELECT u.trophy_id,d.grade,u.unlocked_at FROM trophy_unlocks u JOIN trophy_definitions d USING (game_id,trophy_id)
			WHERE u.user_id=$1 AND u.game_id=$2 AND u.trophy_id<1024 ORDER BY u.trophy_id`, account, set.Game)
		if err != nil {
			http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
			return
		}
		entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (nativeTrophy, error) {
			var entry nativeTrophy
			var grade string
			var stamp time.Time
			err := row.Scan(&entry.ID, &grade, &stamp)
			entry.ID++
			entry.Grade = strconv.Itoa(slices.Index(nativeTrophyGrades[:], grade))
			entry.Timestamp = stamp.UTC().Format(time.RFC3339)
			return entry, err
		})
		if err != nil {
			http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
			return
		}
		answer.Entries = entries
		result.Sets = append(result.Sets, answer)
	}
	if err := tx.Commit(ctx); err != nil {
		http.Error(w, "trophy service unavailable", http.StatusServiceUnavailable)
		return
	}
	writeNativeXML(w, result)
}

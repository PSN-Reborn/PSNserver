package server

import (
	"cmp"
	"context"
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

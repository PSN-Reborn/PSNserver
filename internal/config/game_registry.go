package config

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// GameRegistry is the shared source for Discovery and native service configs.
// Passphrases are private provisioning data; never log registry contents.
type GameRegistry map[string]GameServices

type GameServices struct {
	Matching *MatchingTitle `json:"matching,omitempty"`
	Ranking  *RankingTitle  `json:"ranking,omitempty"`
}

type MatchingTitle struct {
	Title      string `json:"title"`
	Passphrase string `json:"passphrase"`
	Compat     string `json:"compat"`
	Status     byte   `json:"status"`
}

type RankingTitle struct {
	Name       string                `json:"name"`
	Passphrase string                `json:"passphrase"`
	Boards     map[string]ScoreBoard `json:"boards"`
}

type ScoreBoard struct {
	Name         string `json:"name,omitempty"`
	Ascending    bool   `json:"ascending"`
	Force        bool   `json:"force_update"`
	RankLimit    uint32 `json:"rank_limit"`
	DataLimit    uint32 `json:"data_limit"`
	SizeLimit    uint32 `json:"size_limit"`
	CrossNetwork *bool  `json:"cross_network,omitempty"`
}

func LoadGameRegistry(path string) (GameRegistry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read game registry: %w", err)
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, (4<<20)+1))
	if err != nil {
		return nil, fmt.Errorf("read game registry: %w", err)
	}
	return ParseGameRegistry(raw)
}

// ParseGameRegistry validates private provisioning data before it is staged.
// Errors intentionally exclude submitted values, including communication keys.
func ParseGameRegistry(raw []byte) (GameRegistry, error) {
	if len(raw) > 4<<20 {
		return nil, fmt.Errorf("game registry exceeds 4 MiB")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var registry GameRegistry
	if err := d.Decode(&registry); err != nil {
		return nil, fmt.Errorf("invalid game registry JSON")
	}
	var extra any
	if d.Decode(&extra) != io.EOF || registry == nil {
		return nil, fmt.Errorf("expected one game registry object")
	}
	if len(registry) > 4096 {
		return nil, fmt.Errorf("game registry exceeds 4096 titles")
	}
	validLabel := func(value string) bool {
		return len(value) <= 256 && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
	}
	for id, services := range registry {
		ids, err := parseServiceTitles(id)
		if err != nil || len(ids) != 1 || ids[0] != id {
			return nil, fmt.Errorf("invalid game registry title ID")
		}
		validPass := func(value string) bool {
			key, err := hex.DecodeString(value)
			return err == nil && len(key) == 128
		}
		if m := services.Matching; m != nil {
			if strings.TrimSpace(m.Title) == "" || strings.TrimSpace(m.Compat) == "" || !validLabel(m.Title) || !validLabel(m.Compat) || !validPass(m.Passphrase) {
				return nil, fmt.Errorf("%s: matching requires title, compatibility group and 128-byte passphrase", id)
			}
		}
		if r := services.Ranking; r != nil && !validPass(r.Passphrase) {
			return nil, fmt.Errorf("%s: ranking requires 128-byte passphrase", id)
		}
		if r := services.Ranking; r != nil {
			if !validLabel(r.Name) || len(r.Boards) > 4096 {
				return nil, fmt.Errorf("invalid ranking name or board count")
			}
			for boardID, policy := range r.Boards {
				n, err := strconv.ParseUint(boardID, 10, 31)
				if err != nil || strconv.FormatUint(n, 10) != boardID {
					return nil, fmt.Errorf("board ID must be a canonical nonnegative 31-bit integer")
				}
				// Zero retains the backend defaults. PostgreSQL stores limits as signed INTEGER.
				if !validLabel(policy.Name) || policy.RankLimit > 2147483647 || policy.DataLimit > 2147483647 || policy.SizeLimit > 2147483647 {
					return nil, fmt.Errorf("invalid Score policy name or limit")
				}
			}
		}
	}
	return registry, nil
}

func (r GameRegistry) DiscoveryTitles() (matching, ranking []string) {
	matching, ranking = []string{}, []string{}
	for id, services := range r {
		if services.Matching != nil {
			matching = append(matching, id)
		}
		if services.Ranking != nil {
			ranking = append(ranking, id)
		}
	}
	sort.Strings(matching)
	sort.Strings(ranking)
	return
}

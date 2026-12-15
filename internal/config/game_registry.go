package config

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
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
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read game registry: %w", err)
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
			if m.Title == "" || m.Compat == "" || !validPass(m.Passphrase) {
				return nil, fmt.Errorf("%s: matching requires title, compatibility group and 128-byte passphrase", id)
			}
		}
		if r := services.Ranking; r != nil && !validPass(r.Passphrase) {
			return nil, fmt.Errorf("%s: ranking requires 128-byte passphrase", id)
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

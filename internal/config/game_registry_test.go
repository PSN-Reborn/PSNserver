package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRegistryScorePolicyValidation(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		limit    uint32
		valid    bool
	}{
		{"defaults", "0", 0, true}, {"explicit", "12", 100000, true},
		{"maximum", "2147483647", 2147483647, true},
		{"overflow", "1", 2147483648, false}, {"negative", "-1", 0, false},
		{"leading-zero", "01", 0, false}, {"board-overflow", "2147483648", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := GameRegistry{"NPWR05636_00": {Ranking: &RankingTitle{Passphrase: strings.Repeat("ab", 128), Boards: map[string]ScoreBoard{tc.id: {RankLimit: tc.limit}}}}}
			raw, err := json.Marshal(registry)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ParseGameRegistry(raw)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
		})
	}
}

func TestRegistryValidationDoesNotExposeSecrets(t *testing.T) {
	secret := "private-invalid-passphrase"
	_, err := ParseGameRegistry([]byte(`{"NPWR05636_00":{"ranking":{"passphrase":"` + secret + `"}}}`))
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatal("expected redacted validation error")
	}
	for _, raw := range []string{`null`, `{} {}`, `{"NPWR05636_00":{"unexpected":true}}`, strings.Repeat(" ", (4<<20)+1)} {
		if _, err := ParseGameRegistry([]byte(raw)); err == nil {
			t.Fatal("invalid registry accepted")
		}
	}
}

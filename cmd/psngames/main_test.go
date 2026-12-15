package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PSN-Reborn/PSNserver/internal/config"
)

func TestExportSharedRegistry(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.json")
	registry := config.GameRegistry{
		"NPWR00001_00": {Matching: &config.MatchingTitle{Title: "first", Compat: "first-v1", Passphrase: strings.Repeat("ab", 128)}},
		"NPWR00002_00": {Ranking: &config.RankingTitle{Passphrase: strings.Repeat("cd", 128), Boards: map[string]config.ScoreBoard{"1": {Ascending: true}}}},
	}
	raw, _ := json.Marshal(registry)
	if err := os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "generation")
	if err := export(source, out); err != nil {
		t.Fatal(err)
	}
	r, err := config.LoadGameRegistry(filepath.Join(out, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, s := r.DiscoveryTitles()
	if len(m) != 1 || m[0] != "NPWR00001_00" || len(s) != 1 || s[0] != "NPWR00002_00" {
		t.Fatalf("wrong discovery: %v %v", m, s)
	}
	for file, id := range map[string]string{"matching.json": m[0], "ranking.json": s[0]} {
		data, err := os.ReadFile(filepath.Join(out, file))
		if err != nil {
			t.Fatal(err)
		}
		var titles map[string]json.RawMessage
		if err := json.Unmarshal(data, &titles); err != nil {
			t.Fatal(err)
		}
		if len(titles) != 1 || titles[id] == nil {
			t.Fatalf("wrong titles in %s", file)
		}
	}
	if err := export(source, out); err == nil {
		t.Fatal("overwrote existing generation")
	}
}

func TestExportRejectsInvalidRegistry(t *testing.T) {
	for _, input := range []string{`null`, `{ "NPWR00001_00": {"unknown":true}}`, `{"NPWR00001_00":{"ranking":{"passphrase":"bad"}}}`, `{} {}`} {
		dir := t.TempDir()
		source := filepath.Join(dir, "source.json")
		if err := os.WriteFile(source, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, "out")
		if err := export(source, out); err == nil {
			t.Fatal("accepted invalid registry")
		}
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Fatal("published invalid configuration")
		}
	}
}

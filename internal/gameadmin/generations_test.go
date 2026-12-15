package gameadmin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStagePublishesConsistentGeneration(t *testing.T) {
	root := t.TempDir()
	raw := []byte(`{"NPWR05636_00":{"ranking":{"passphrase":"` + strings.Repeat("ab", 128) + `","boards":{"1":{"ascending":true}}}}}`)
	id, err := Stage(root, raw)
	if err != nil {
		t.Fatal(err)
	}
	if !ValidGeneration(id) {
		t.Fatal("invalid generation")
	}
	for _, name := range []string{"registry.json", "matching.json", "ranking.json"} {
		data, err := os.ReadFile(filepath.Join(root, id, name))
		if err != nil || !json.Valid(data) {
			t.Fatalf("invalid %s: %v", name, err)
		}
	}
	again, err := Stage(root, raw)
	if err != nil || again != id {
		t.Fatal("generation is not deterministic")
	}
	if _, err = Stage(root, []byte(`{"invalid":{}}`)); err == nil {
		t.Fatal("invalid registry staged")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatal("invalid stage left files")
	}
	if err := os.WriteFile(filepath.Join(root, id, "ranking.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Stage(root, raw); err == nil {
		t.Fatal("corrupt backend generation reused")
	}
}

func TestCommandAdapterRejectsUntrustedArguments(t *testing.T) {
	for _, adapter := range []CommandBackend{{Helper: "relative", Service: "matching"}, {Helper: filepath.Join(t.TempDir(), "helper"), Service: "arbitrary"}} {
		if err := adapter.Install(context.Background(), strings.Repeat("a", 64)); err == nil {
			t.Fatal("invalid adapter accepted")
		}
	}
	if ValidGeneration("../generation") || ValidGeneration(strings.Repeat("A", 64)) {
		t.Fatal("noncanonical generation accepted")
	}
}

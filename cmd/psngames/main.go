// psngames exports backend configuration from the shared private game registry.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/PSN-Reborn/PSNserver/internal/config"
)

func main() {
	registryPath := flag.String("registry", "", "private game registry JSON")
	output := flag.String("out", "", "new output directory; must not exist")
	flag.Parse()
	if err := export(*registryPath, *output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func export(source, destination string) error {
	if source == "" || destination == "" {
		return fmt.Errorf("both -registry and -out are required")
	}
	r, err := config.LoadGameRegistry(source)
	if err != nil {
		return err
	}
	matching := map[string]*config.MatchingTitle{}
	ranking := map[string]*config.RankingTitle{}
	for id, services := range r {
		if services.Matching != nil {
			matching[id] = services.Matching
		}
		if services.Ranking != nil {
			ranking[id] = services.Ranking
		}
	}
	// Stage all files before publishing one immutable configuration generation.
	temp, err := os.MkdirTemp(filepath.Dir(destination), ".psngames-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	for name, value := range map[string]any{"registry.json": r, "matching.json": matching, "ranking.json": ranking} {
		data, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return fmt.Errorf("encode %s", name)
		}
		if err := os.WriteFile(filepath.Join(temp, name), data, 0600); err != nil {
			return err
		}
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		return fmt.Errorf("output directory must not exist")
	}
	return os.Rename(temp, destination)
}

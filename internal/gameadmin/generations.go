package gameadmin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/PSN-Reborn/PSNserver/internal/config"
)

// Stage writes an immutable, private generation containing all backend configs.
// The generation ID is derived from canonical validated contents.
func Stage(root string, raw []byte) (string, error) {
	registry, err := config.ParseGameRegistry(raw)
	if err != nil {
		return "", err
	}
	canonical, err := json.Marshal(registry)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	id := hex.EncodeToString(sum[:])
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	destination := filepath.Join(root, id)
	matching := map[string]*config.MatchingTitle{}
	ranking := map[string]*config.RankingTitle{}
	for title, services := range registry {
		if services.Matching != nil {
			matching[title] = services.Matching
		}
		if services.Ranking != nil {
			ranking[title] = services.Ranking
		}
	}
	if existing, err := os.ReadFile(filepath.Join(destination, "registry.json")); err == nil {
		if string(existing) != string(canonical) {
			return "", errors.New("generation integrity mismatch")
		}
		for name, value := range map[string]any{"matching.json": matching, "ranking.json": ranking} {
			want, _ := json.Marshal(value)
			got, err := os.ReadFile(filepath.Join(destination, name))
			if err != nil || string(got) != string(want) {
				return "", errors.New("backend generation integrity mismatch")
			}
		}
		return id, nil
	}
	temp, err := os.MkdirTemp(root, ".stage-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	for name, value := range map[string]any{"registry.json": registry, "matching.json": matching, "ranking.json": ranking} {
		data, err := json.Marshal(value)
		if err != nil {
			return "", err
		}
		file, err := os.OpenFile(filepath.Join(temp, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
		_, err = file.Write(data)
		if err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	if err = os.Rename(temp, destination); err != nil {
		return "", err
	}
	return id, nil
}

func ValidGeneration(id string) bool {
	decoded, err := hex.DecodeString(id)
	return err == nil && len(decoded) == 32 && hex.EncodeToString(decoded) == id
}

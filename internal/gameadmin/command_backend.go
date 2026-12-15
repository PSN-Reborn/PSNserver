package gameadmin

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
)

// CommandBackend invokes an operator-installed helper without a shell. The helper
// must validate the generation, install its fixed service config, restart the
// service and verify readiness. Output is withheld because it may contain keys.
type CommandBackend struct{ Helper, Service string }

func (b CommandBackend) Install(ctx context.Context, generation string) error {
	if !filepath.IsAbs(b.Helper) || !ValidGeneration(generation) || (b.Service != "matching" && b.Service != "ranking") {
		return errors.New("invalid backend adapter configuration")
	}
	command := exec.CommandContext(ctx, b.Helper, "install", b.Service, generation)
	if err := command.Run(); err != nil {
		return errors.New("backend helper failed")
	}
	return nil
}

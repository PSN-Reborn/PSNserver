// Package gameadmin coordinates configuration generations across game services.
package gameadmin

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Backend must atomically install one generation and confirm readiness before
// returning success. Install must be idempotent, including after partial failure.
type Backend interface {
	Install(context.Context, string) error
}

type Coordinator struct {
	mu       sync.Mutex
	Current  string
	Backends []Backend
	// Publish changes Discovery only after every backend accepts the generation.
	// A failed Publish must leave Discovery unchanged.
	Publish func(context.Context, string) error
	// A failed rollback leaves the coordinator blocked until operator recovery.
	blocked bool
}

var ErrConflict = errors.New("configuration generation changed")
var ErrRecoveryRequired = errors.New("backend rollback failed; recovery required")

func (c *Coordinator) Apply(ctx context.Context, expected, next string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.blocked {
		return ErrRecoveryRequired
	}
	if expected != c.Current {
		return ErrConflict
	}
	if next == "" || next == expected || c.Publish == nil || len(c.Backends) == 0 {
		return errors.New("invalid configuration transition")
	}
	attempted := 0
	var failure error
	for _, backend := range c.Backends {
		attempted++ // A failing install may already have changed backend state.
		if err := backend.Install(ctx, next); err != nil {
			failure = errors.New("backend configuration apply failed")
			break
		}
	}
	if failure == nil {
		if err := c.Publish(ctx, next); err != nil {
			failure = errors.New("Discovery publication failed")
		}
	}
	if failure == nil {
		c.Current = next
		return nil
	}
	// Browser disconnects must not cancel recovery of the previous generation.
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	for i := attempted - 1; i >= 0; i-- {
		if err := c.Backends[i].Install(recovery, expected); err != nil {
			c.blocked = true
		}
	}
	if c.blocked {
		return fmt.Errorf("%w: %w", failure, ErrRecoveryRequired)
	}
	return failure
}

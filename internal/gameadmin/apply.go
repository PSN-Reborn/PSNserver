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

// Journal must durably store transitions before returning. Finish must be atomic:
// an error leaves the operation pending, so restart recovery can retry it.
type Journal interface {
	Begin(context.Context, string, string) error
	Finish(context.Context, string) error
	Pending(context.Context) (previous, next string, err error)
}

type Coordinator struct {
	mu       sync.Mutex
	Current  string
	Backends []Backend
	Journal  Journal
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
	if c.Journal != nil {
		if err := c.Journal.Begin(ctx, expected, next); err != nil {
			return errors.New("configuration journal unavailable")
		}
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
		if c.Journal != nil {
			if err := c.Journal.Finish(ctx, "applied"); err != nil {
				c.blocked = true
				return ErrRecoveryRequired
			}
		}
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
	if c.Journal != nil {
		if err := c.Journal.Finish(recovery, "rolled_back"); err != nil {
			c.blocked = true
			return ErrRecoveryRequired
		}
	}
	return failure
}

// Recover restores the previous generation for every pending operation. Call
// before serving administrative writes or advertising Discovery on startup.
func (c *Coordinator) Recover(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Journal == nil {
		return errors.New("durable journal required for recovery")
	}
	previous, next, err := c.Journal.Pending(ctx)
	if err != nil {
		c.blocked = true
		return ErrRecoveryRequired
	}
	if next == "" {
		return nil
	}
	c.blocked = true
	if previous == "" || len(c.Backends) == 0 || c.Publish == nil {
		return ErrRecoveryRequired
	}
	for i := len(c.Backends) - 1; i >= 0; i-- {
		if err := c.Backends[i].Install(ctx, previous); err != nil {
			return ErrRecoveryRequired
		}
	}
	if err := c.Publish(ctx, previous); err != nil {
		return ErrRecoveryRequired
	}
	if err := c.Journal.Finish(ctx, "rolled_back"); err != nil {
		return ErrRecoveryRequired
	}
	c.Current = previous
	c.blocked = false
	return nil
}

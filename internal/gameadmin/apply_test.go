package gameadmin

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type installer func(context.Context, string) error

func (f installer) Install(ctx context.Context, g string) error { return f(ctx, g) }

func TestApplyRollbackIncludesFailingBackend(t *testing.T) {
	var calls []string
	ctx, cancel := context.WithCancel(context.Background())
	makeBackend := func(name string, fail bool) Backend {
		return installer(func(ctx context.Context, g string) error {
			if ctx.Err() != nil {
				t.Fatal("recovery inherited cancellation")
			}
			calls = append(calls, name+":"+g)
			if fail && g == "new" {
				cancel()
				return errors.New("private backend details")
			}
			return nil
		})
	}
	c := Coordinator{Current: "old", Backends: []Backend{makeBackend("matching", false), makeBackend("ranking", true)}, Publish: func(context.Context, string) error { t.Fatal("published failed generation"); return nil }}
	if err := c.Apply(ctx, "old", "new"); err == nil {
		t.Fatal("failure lost")
	}
	if !reflect.DeepEqual(calls, []string{"matching:new", "ranking:new", "ranking:old", "matching:old"}) {
		t.Fatal(calls)
	}
	if c.Current != "old" {
		t.Fatal("advanced current generation")
	}
}

func TestApplyPublishesLastAndRejectsStaleGeneration(t *testing.T) {
	var calls []string
	c := Coordinator{Current: "old", Backends: []Backend{installer(func(_ context.Context, g string) error { calls = append(calls, "backend:"+g); return nil })}, Publish: func(_ context.Context, g string) error { calls = append(calls, "publish:"+g); return nil }}
	if err := c.Apply(context.Background(), "old", "new"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"backend:new", "publish:new"}) {
		t.Fatal(calls)
	}
	if err := c.Apply(context.Background(), "old", "other"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestApplyPublicationFailureAndBrokenRollback(t *testing.T) {
	c := Coordinator{Current: "old", Backends: []Backend{installer(func(_ context.Context, g string) error {
		if g == "old" {
			return errors.New("rollback failure")
		}
		return nil
	})}, Publish: func(context.Context, string) error { return errors.New("publication failure") }}
	if err := c.Apply(context.Background(), "old", "new"); !errors.Is(err, ErrRecoveryRequired) {
		t.Fatal(err)
	}
	if err := c.Apply(context.Background(), "old", "other"); !errors.Is(err, ErrRecoveryRequired) {
		t.Fatal(err)
	}
}

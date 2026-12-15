package gameadmin

import (
	"context"
	"errors"
	"testing"
)

type memoryJournal struct {
	previous, next, state string
	failBegin, failFinish bool
}

func (j *memoryJournal) Begin(_ context.Context, p, n string) error {
	if j.failBegin {
		return errors.New("disk unavailable")
	}
	j.previous = p
	j.next = n
	return nil
}
func (j *memoryJournal) Finish(_ context.Context, s string) error {
	if j.failFinish {
		return errors.New("disk unavailable")
	}
	j.state = s
	j.next = ""
	return nil
}
func (j *memoryJournal) Pending(context.Context) (string, string, error) {
	return j.previous, j.next, nil
}

func TestJournalFailurePreventsBackendMutation(t *testing.T) {
	c := Coordinator{Current: "old", Journal: &memoryJournal{failBegin: true}, Backends: []Backend{installer(func(context.Context, string) error { t.Fatal("backend changed before journal"); return nil })}, Publish: func(context.Context, string) error { return nil }}
	if err := c.Apply(context.Background(), "old", "new"); err == nil {
		t.Fatal("journal failure ignored")
	}
}

func TestRestartRecoversPublishedButUncommittedGeneration(t *testing.T) {
	j := &memoryJournal{failFinish: true}
	backend, discovery := "old", "old"
	install := installer(func(_ context.Context, g string) error { backend = g; return nil })
	publish := func(_ context.Context, g string) error { discovery = g; return nil }
	c := Coordinator{Current: "old", Journal: j, Backends: []Backend{install}, Publish: publish}
	if err := c.Apply(context.Background(), "old", "new"); !errors.Is(err, ErrRecoveryRequired) {
		t.Fatal(err)
	}
	if backend != "new" || discovery != "new" || j.next != "new" {
		t.Fatal("fixture did not reach commit uncertainty")
	}
	j.failFinish = false
	restarted := Coordinator{Current: "new", Journal: j, Backends: []Backend{install}, Publish: publish}
	if err := restarted.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if backend != "old" || discovery != "old" || j.state != "rolled_back" || restarted.Current != "old" {
		t.Fatal("restart did not restore previous generation")
	}
}

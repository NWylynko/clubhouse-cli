package conductor_test

import (
	"context"
	"sync"
	"testing"

	"github.com/nwylynko/clubhouse-cli/conductor"
)

type blockingRole struct {
	entered chan struct{}
	release chan struct{}

	mu      sync.Mutex
	started int
}

func (b *blockingRole) Name() string { return "setup" }

func (b *blockingRole) Tick(ctx context.Context) error {
	b.mu.Lock()
	b.started++
	b.mu.Unlock()
	b.entered <- struct{}{}
	<-b.release
	return nil
}

func (b *blockingRole) startCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.started
}

type signallingRole struct{ ticked chan struct{} }

func (s *signallingRole) Name() string { return "merger" }

func (s *signallingRole) Tick(ctx context.Context) error {
	s.ticked <- struct{}{}
	return nil
}

func TestASlowRoleDoesNotFreezeTheMergeHotPath(t *testing.T) {
	slow := &blockingRole{entered: make(chan struct{}), release: make(chan struct{})}
	fleet := &conductor.Fleet{Detached: []conductor.Role{slow}}
	ctx := context.Background()

	if err := fleet.TickRoles(ctx); err != nil {
		t.Fatalf("tick 1: %v", err)
	}
	<-slow.entered

	fast := &signallingRole{ticked: make(chan struct{}, 1)}
	fleet.Roles = append(fleet.Roles, fast)

	if err := fleet.TickRoles(ctx); err != nil {
		t.Fatalf("tick 2: %v", err)
	}
	<-fast.ticked

	if got := slow.startCount(); got != 1 {
		t.Fatalf("the setup role was started %d times while its first run was still going, want 1", got)
	}

	close(slow.release)
}

func TestAWorkTreeRoleIsStillWaitedOn(t *testing.T) {
	done := make(chan struct{})
	fleet := &conductor.Fleet{Roles: []conductor.Role{&closingRole{name: "merger", done: done}}}

	if err := fleet.TickRoles(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	select {
	case <-done:
	default:
		t.Fatal("TickRoles returned before the merger finished — a role that holds Host.Work must not outlive its tick")
	}
}

func TestTickRolesToCompletionWaitsForDetachedRolesToo(t *testing.T) {
	done := make(chan struct{})
	fleet := &conductor.Fleet{Detached: []conductor.Role{&closingRole{name: "setup", done: done}}}

	if err := fleet.TickRolesToCompletion(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	select {
	case <-done:
	default:
		t.Fatal("TickRolesToCompletion returned before the setup role finished — the one-shot door has to wait")
	}
}

type closingRole struct {
	name string
	done chan struct{}
}

func (c *closingRole) Name() string { return c.name }

func (c *closingRole) Tick(ctx context.Context) error {
	close(c.done)
	return nil
}

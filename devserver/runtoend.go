package devserver

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

const leftoverGrace = time.Second

// RunToEnd runs c, which must come from exec.CommandContext, and stops what it
// started. On cancel that is the whole process tree. When c exits by itself, or
// club dies, it is c's process group: a child that left the group can survive.
func RunToEnd(c *exec.Cmd) error {
	if c.Err != nil {
		return c.Err
	}
	g, err := guardCommand(c, false)
	if err != nil {
		return err
	}
	var cancelled time.Time
	var tree []proc
	c.Cancel = func() error {
		cancelled = time.Now()
		tree = descendants(c.Process.Pid)
		stopGroup(c.Process)
		stopProcs(tree)
		return nil
	}
	c.WaitDelay = killGrace
	if err := c.Start(); err != nil {
		g.release()
		return err
	}
	g.started()
	err = c.Wait()
	g.release()
	if cancelled.IsZero() {
		endGroup(c.Process, time.Now().Add(leftoverGrace))
		if errors.Is(err, exec.ErrWaitDelay) {
			return nil
		}
		return err
	}
	deadline := cancelled.Add(killGrace)
	endGroup(c.Process, deadline)
	endProcs(tree, deadline)
	return err
}

// RunUntil runs c until it exits or ctx ends, and only then stops everything c
// started, also when c itself is gone and a child of it holds its output open.
// What c leaves running when it exits by itself is left alone.
func RunUntil(ctx context.Context, c *exec.Cmd) error {
	if c.Err != nil {
		return c.Err
	}
	if c.Env == nil {
		c.Env = os.Environ()
	}
	g, err := guardCommand(c, true)
	if err != nil {
		return err
	}
	defer g.release()
	if err := c.Start(); err != nil {
		return err
	}
	g.started()
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	deadline := time.Now().Add(killGrace)
	tree := descendants(c.Process.Pid)
	stopGroup(c.Process)
	stopProcs(tree)
	endGroup(c.Process, deadline)
	endProcs(tree, deadline)
	return ctx.Err()
}

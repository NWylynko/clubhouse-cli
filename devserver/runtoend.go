package devserver

import (
	"errors"
	"os/exec"
	"time"
)

const leftoverGrace = time.Second

// RunToEnd runs c, which must come from exec.CommandContext, and returns once
// nothing it started is left: on its own exit, on cancel, or when club dies.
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

package git

import (
	"os/exec"
	"sync"
	"syscall"
	"time"
)

const stopGrace = 5 * time.Second

var inflight = struct {
	sync.Mutex
	cmds map[*exec.Cmd]struct{}
}{cmds: map[*exec.Cmd]struct{}{}}

// RunProcess needs a cmd made with exec.CommandContext: it sets cmd.Cancel,
// and exec refuses to start a Cmd from exec.Command with Cancel set.
func RunProcess(cmd *exec.Cmd) error {
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = stopGrace
	inflight.Lock()
	err := cmd.Start()
	if err == nil {
		inflight.cmds[cmd] = struct{}{}
	}
	inflight.Unlock()
	if err != nil {
		return err
	}
	defer func() {
		inflight.Lock()
		delete(inflight.cmds, cmd)
		inflight.Unlock()
	}()
	return cmd.Wait()
}

func StopAll(grace time.Duration) {
	deadline := time.Now().Add(grace)
	signalled := map[*exec.Cmd]bool{}
	for {
		inflight.Lock()
		if len(inflight.cmds) == 0 {
			inflight.Unlock()
			return
		}
		late := time.Now().After(deadline)
		for cmd := range inflight.cmds {
			switch {
			case late:
				_ = cmd.Process.Kill()
			case !signalled[cmd]:
				_ = cmd.Process.Signal(syscall.SIGTERM)
				signalled[cmd] = true
			}
		}
		inflight.Unlock()
		if late && time.Now().After(deadline.Add(time.Second)) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

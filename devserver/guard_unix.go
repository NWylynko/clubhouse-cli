//go:build unix

package devserver

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

const guardEnv = "CLUB_DEVSERVER_GUARD"

func init() {
	if os.Getenv(guardEnv) == "" {
		return
	}
	os.Exit(runGuard(os.Args[1:]))
}

func runGuard(args []string) int {
	_ = os.Unsetenv(guardEnv)
	if len(args) == 0 {
		return 2
	}
	if syscall.Getpgrp() != os.Getpid() {
		if err := syscall.Setpgid(0, 0); err != nil {
			_, _ = io.WriteString(os.Stderr, "dev guard: own process group: "+err.Error()+"\n")
			return 126
		}
	}
	child := exec.Command(args[0], args[1:]...)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		_, _ = io.WriteString(os.Stderr, err.Error()+"\n")
		return 127
	}
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = child.Wait()
		close(exited)
	}()

	parentGone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(parentGone)
	}()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	select {
	case <-exited:
		signal.Ignore(syscall.SIGTERM)
		_ = syscall.Kill(0, syscall.SIGTERM)
		return exitCode(waitErr)
	case <-parentGone:
	case <-sigs:
	}
	signal.Ignore(syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	_ = syscall.Kill(0, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(killGrace):
	}
	_ = syscall.Kill(0, syscall.SIGKILL)
	return 137
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if st, ok := ee.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			return 128 + int(st.Signal())
		}
		return ee.ExitCode()
	}
	return 1
}

type guarded struct {
	keepAlive *os.File
}

func guardCommand(cmd *exec.Cmd) (*guarded, error) {
	self, err := os.Executable()
	if err != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return &guarded{}, nil
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Args = append([]string{self}, cmd.Args...)
	cmd.Path = self
	cmd.Env = append(cmd.Env, guardEnv+"=1")
	cmd.Stdin = pr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &guarded{keepAlive: pw}, nil
}

func (g *guarded) started(readEnd io.Reader) {
	if f, ok := readEnd.(*os.File); ok {
		_ = f.Close()
	}
}

func (g *guarded) release() {
	if g != nil && g.keepAlive != nil {
		_ = g.keepAlive.Close()
		g.keepAlive = nil
	}
}

func signalGroup(p *os.Process, sig syscall.Signal) {
	if p == nil {
		return
	}
	if err := syscall.Kill(-p.Pid, sig); err != nil {
		_ = p.Signal(sig)
	}
}

func stopGroup(p *os.Process) { signalGroup(p, syscall.SIGTERM) }

func killGroup(p *os.Process) { signalGroup(p, syscall.SIGKILL) }

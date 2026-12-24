//go:build unix

package devserver

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

const guardEnv = "CLUB_DEVSERVER_GUARD"

const guardLeaveEnv = "CLUB_DEVSERVER_GUARD_LEAVE"

const keepAliveFD = 3

func init() {
	if !isGuardLaunch() {
		return
	}
	os.Exit(runGuard(os.Args[1:]))
}

func isGuardLaunch() bool {
	token := os.Getenv(guardEnv)
	if len(token) != 64 {
		return false
	}
	if _, err := hex.DecodeString(token); err != nil {
		return false
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(keepAliveFD, &st); err != nil {
		return false
	}
	return st.Mode&syscall.S_IFMT == syscall.S_IFIFO
}

func newGuardToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func runGuard(args []string) int {
	_ = os.Unsetenv(guardEnv)
	leave := os.Getenv(guardLeaveEnv) == "1"
	_ = os.Unsetenv(guardLeaveEnv)
	syscall.CloseOnExec(keepAliveFD)
	keepAlive := os.NewFile(keepAliveFD, "club-keepalive")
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
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		_, _ = io.WriteString(os.Stderr, err.Error()+"\n")
		return 127
	}
	_ = os.Stdin.Close()
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = child.Wait()
		close(exited)
	}()

	parentGone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, keepAlive)
		close(parentGone)
	}()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	select {
	case <-exited:
		if !leave {
			signal.Ignore(syscall.SIGTERM)
			_ = syscall.Kill(0, syscall.SIGTERM)
		}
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
	readEnd   *os.File
}

func guardCommand(cmd *exec.Cmd, leaveOnExit bool) (*guarded, error) {
	self, err := os.Executable()
	if err != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return &guarded{}, nil
	}
	token, err := newGuardToken()
	if err != nil {
		return nil, err
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Args = append([]string{self}, cmd.Args...)
	cmd.Path = self
	cmd.Env = append(cmd.Env, guardEnv+"="+token)
	if leaveOnExit {
		cmd.Env = append(cmd.Env, guardLeaveEnv+"=1")
	}
	cmd.ExtraFiles = []*os.File{pr}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return &guarded{keepAlive: pw, readEnd: pr}, nil
}

func (g *guarded) started() {
	if g != nil && g.readEnd != nil {
		_ = g.readEnd.Close()
		g.readEnd = nil
	}
}

func (g *guarded) release() {
	if g == nil {
		return
	}
	g.started()
	if g.keepAlive != nil {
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

func endGroup(p *os.Process, deadline time.Time) {
	if p == nil {
		return
	}
	for syscall.Kill(-p.Pid, 0) == nil {
		if time.Now().After(deadline) {
			_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

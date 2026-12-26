package flows_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// With this set to a file, the test binary runs the command in its arguments
// and lists there every path that the command and its children open. Watching
// the folder instead would also report every other process that reads it.
const traceOpensEnv = "CLUB_FLOWS_TRACE_OPENS"

func init() {
	if list := os.Getenv(traceOpensEnv); list != "" {
		os.Exit(runTracingOpens(list, os.Args[1], os.Args[2:]))
	}
}

type openTrace struct {
	t    *testing.T
	file string
}

// ptraceRefused is true only when the kernel says no. A trace that fails in any
// other way, or stays empty, is a failed test.
var ptraceRefused = sync.OnceValue(func() bool {
	cmd := exec.Command(os.Args[0], os.Args[0], os.Args[0], "-test.list=^$")
	cmd.Env = append(os.Environ(), traceOpensEnv+"="+os.DevNull)
	var exit *exec.ExitError
	return errors.As(cmd.Run(), &exit) && exit.ExitCode() == refusedExit
})

func traceOpens(t *testing.T) *openTrace {
	t.Helper()
	if ptraceRefused() {
		t.Skip("this machine refuses ptrace, so nothing can tell what club opens")
	}
	return &openTrace{t: t, file: filepath.Join(t.TempDir(), "opened")}
}

func (o *openTrace) of(cmd *exec.Cmd) *exec.Cmd {
	cmd.Args = append([]string{os.Args[0], cmd.Path}, cmd.Args...)
	cmd.Path = os.Args[0]
	cmd.Env = append(slices.Clone(cmd.Env), traceOpensEnv+"="+o.file)
	return cmd
}

func (o *openTrace) openedAny(dirs []string) bool {
	o.t.Helper()
	list, err := os.ReadFile(o.file)
	if err != nil || len(list) == 0 {
		o.t.Fatalf("club opened no file at all, so the trace doesn't work: %v", err)
	}
	opened := strings.Split(string(list), "\n")
	return slices.ContainsFunc(dirs, func(d string) bool { return slices.Contains(opened, d) })
}

// syscallInfo is struct ptrace_syscall_info from linux/ptrace.h.
type syscallInfo struct {
	op   uint8
	_    [3]uint8
	arch uint32
	_    [2]uint64
	data [8]uint64
}

const (
	ptraceGetSyscallInfo = 0x420e
	syscallEntry         = 1
	syscallExit          = 2

	refusedExit = 126
)

func opensAFile(nr uint64) bool {
	const amd64Open = 2
	return nr == unix.SYS_OPENAT || nr == unix.SYS_OPENAT2 || (runtime.GOARCH == "amd64" && nr == amd64Open)
}

func runTracingOpens(list, path string, args []string) int {
	code, err := traced(list, path, args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "trace opens:", err)
		if errors.Is(err, unix.EPERM) {
			return refusedExit
		}
		return 125
	}
	return code
}

func traced(list, path string, args []string) (int, error) {
	runtime.LockOSThread()
	out, err := os.OpenFile(list, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return 0, err
	}
	// The terminal's signals reach the command by themselves.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGINT, syscall.SIGHUP)

	cmd := &exec.Cmd{Path: path, Args: args, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		SysProcAttr: &syscall.SysProcAttr{Ptrace: true}}
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, traceOpensEnv+"=") })
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	child := cmd.Process.Pid
	var status unix.WaitStatus
	if _, err := unix.Wait4(child, &status, 0, nil); err != nil {
		return 0, err
	}
	if err := unix.PtraceSetOptions(child, unix.PTRACE_O_TRACESYSGOOD|unix.PTRACE_O_EXITKILL|unix.PTRACE_O_TRACEEXEC|
		unix.PTRACE_O_TRACECLONE|unix.PTRACE_O_TRACEFORK|unix.PTRACE_O_TRACEVFORK); err != nil {
		return 0, err
	}
	known, opening := map[int]bool{child: true}, map[int]bool{}
	pid, deliver := child, 0
	for {
		if err := unix.PtraceSyscall(pid, deliver); err != nil && !errors.Is(err, unix.ESRCH) {
			return 0, err
		}
		for {
			if pid, err = unix.Wait4(-1, &status, unix.WALL, nil); err == nil && status.Stopped() {
				break
			}
			if err != nil && !errors.Is(err, unix.EINTR) {
				return 0, err
			}
			if err == nil && pid == child {
				if status.Signaled() {
					return 128 + int(status.Signal()), nil
				}
				return status.ExitStatus(), nil
			}
		}
		deliver = 0
		switch sig := status.StopSignal(); {
		case sig == syscall.SIGTRAP|0x80:
			var info syscallInfo
			if _, _, errno := unix.Syscall6(unix.SYS_PTRACE, ptraceGetSyscallInfo, uintptr(pid),
				unsafe.Sizeof(info), uintptr(unsafe.Pointer(&info)), 0, 0); errno != 0 {
				if errno == unix.ESRCH {
					continue
				}
				return 0, errno
			}
			switch info.op {
			case syscallEntry:
				opening[pid] = opensAFile(info.data[0])
			case syscallExit:
				if fd := int64(info.data[0]); opening[pid] && fd >= 0 {
					if p, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%d", pid, fd)); err == nil {
						_, _ = out.Write(append(bytes.TrimSpace([]byte(p)), '\n'))
					}
				}
			}
		case sig == syscall.SIGTRAP && status.TrapCause() > 0:
		case sig == syscall.SIGSTOP && !known[pid]:
			known[pid] = true
		default:
			deliver = int(sig)
		}
	}
}

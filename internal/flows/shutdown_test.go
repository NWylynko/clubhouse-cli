package flows_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

func TestNoGitOutlivesAStoppedClub(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc to find processes working in the session folder")
	}
	files := make(map[string]string, 20000)
	for i := range 20000 {
		files[fmt.Sprintf("src/%03d/file%05d.txt", i/100, i)] = strings.Repeat(strconv.Itoa(i), 50) + "\n"
	}
	cp := fakecontrol.Start(t)
	host := newMachine(t, cp, "host")
	repo := newRepo(t, files)
	d := host.start(repo, "share", "--agent", "--foreground", "--yes")

	merge := ""
	waitFor(t, "the merger to start cloning main into .scratch/merge", 2*time.Minute, func() bool {
		if d.exited() {
			t.Fatalf("club share exited: %v\n%s", d.err, d.output())
		}
		found, _ := filepath.Glob(filepath.Join(host.home, "sessions", "*", ".scratch", "merge"))
		if len(found) == 1 {
			merge = found[0]
		}
		return merge != ""
	})

	if err := d.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.done:
	case <-time.After(time.Minute):
		t.Fatalf("club share did not exit within a minute of SIGTERM\n%s", d.output())
	}

	if left := gitProcessesUnder(host.home); len(left) > 0 {
		t.Fatalf("club share exited, but git is still running in its session folder:\n%s", strings.Join(left, "\n"))
	}
}

func gitProcessesUnder(dir string) []string {
	var out []string
	pids, _ := filepath.Glob("/proc/[0-9]*")
	for _, p := range pids {
		exe, err := os.Readlink(filepath.Join(p, "exe"))
		if err != nil || filepath.Base(exe) != "git" {
			continue
		}
		cwd, _ := os.Readlink(filepath.Join(p, "cwd"))
		raw, _ := os.ReadFile(filepath.Join(p, "cmdline"))
		args := strings.ReplaceAll(strings.TrimRight(string(raw), "\x00"), "\x00", " ")
		if strings.HasPrefix(cwd, dir) || strings.Contains(args, dir) {
			out = append(out, fmt.Sprintf("pid %s in %s: %s", filepath.Base(p), cwd, args))
		}
	}
	return out
}

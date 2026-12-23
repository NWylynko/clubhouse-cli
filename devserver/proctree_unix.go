//go:build unix

package devserver

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type proc struct {
	pid   int
	start string
}

type procInfo struct {
	parent int
	start  string
}

func descendants(root int) []proc { return descendantsIn(processes(), root) }

func descendantsIn(table map[int]procInfo, root int) []proc {
	children := map[int][]int{}
	for pid, p := range table {
		children[p.parent] = append(children[p.parent], pid)
	}
	var out []proc
	seen := map[int]bool{root: true}
	for queue := []int{root}; len(queue) > 0; queue = queue[1:] {
		for _, pid := range children[queue[0]] {
			if !seen[pid] {
				seen[pid] = true
				out = append(out, proc{pid, table[pid].start})
				queue = append(queue, pid)
			}
		}
	}
	return out
}

func stopProcs(procs []proc) {
	for _, p := range procs {
		_ = syscall.Kill(p.pid, syscall.SIGTERM)
	}
}

func endProcs(procs []proc, deadline time.Time) {
	for len(procs) > 0 {
		table := processes()
		var alive []proc
		for _, p := range procs {
			if now, ok := table[p.pid]; ok && now.start == p.start {
				alive = append(alive, p)
			}
		}
		if time.Now().After(deadline) {
			for _, p := range alive {
				for _, child := range descendantsIn(table, p.pid) {
					_ = syscall.Kill(child.pid, syscall.SIGKILL)
				}
				_ = syscall.Kill(p.pid, syscall.SIGKILL)
			}
			return
		}
		if procs = alive; len(procs) > 0 {
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func processes() map[int]procInfo {
	if runtime.GOOS == "linux" {
		return processesFromProc()
	}
	out, _ := exec.Command("ps", "-A", "-o", "pid=,ppid=,stat=,lstart=").Output()
	return parsePS(string(out))
}

func processesFromProc() map[int]procInfo {
	table := map[int]procInfo{}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range stats {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		if len(f) < 20 || f[0] == "Z" {
			continue
		}
		parent, _ := strconv.Atoi(f[1])
		table[pid] = procInfo{parent: parent, start: f[19]}
	}
	return table
}

func parsePS(out string) map[int]procInfo {
	table := map[int]procInfo{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || strings.HasPrefix(f[2], "Z") {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		parent, perr := strconv.Atoi(f[1])
		if err != nil || perr != nil {
			continue
		}
		table[pid] = procInfo{parent: parent, start: strings.Join(f[3:], " ")}
	}
	return table
}

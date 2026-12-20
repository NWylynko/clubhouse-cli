package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const SrtVersion = "0.0.84"

func ToolDir(clubHome string) string {
	return filepath.Join(clubHome, "tools", "srt", SrtVersion)
}

func Locate(clubHome string) string {
	if bin := pinnedBin(ToolDir(clubHome)); isExecutable(bin) && Verify(clubHome) == nil {
		return bin
	}
	if p, err := exec.LookPath("srt"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	return ""
}

func isExecutable(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0
}

type Status struct {
	Srt    string
	Usable bool
	Reason string
}

var (
	detectMu    sync.Mutex
	detectCache = map[string]detected{}
)

type detected struct {
	st Status
	at time.Time
}

var probeTimeout = 30 * time.Second

func Detect(ctx context.Context, clubHome string) Status {
	srt := Locate(clubHome)
	if srt == "" {
		return Status{Reason: "srt is not installed"}
	}
	key := clubHome + "\x00" + srt
	detectMu.Lock()
	defer detectMu.Unlock()
	if d, ok := detectCache[key]; ok && (d.st.Usable || time.Since(d.at) < detectRetry) {
		return d.st
	}
	st := Status{Srt: srt}
	if err := Probe(ctx, clubHome, srt); err != nil {
		st.Reason = err.Error()
	} else {
		st.Usable = true
	}
	detectCache[key] = detected{st: st, at: time.Now()}
	return st
}

func Probe(ctx context.Context, clubHome, srt string) error {
	dir := filepath.Join(clubHome, "sandbox")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	settings := Settings{
		Network:    Network{AllowedDomains: []string{}, DeniedDomains: []string{}, StrictAllowlist: true},
		Filesystem: Filesystem{DenyRead: []Path{}, AllowRead: []Path{}, AllowWrite: []Path{}, DenyWrite: []Path{}},
	}
	file := filepath.Join(dir, "probe.json")
	if err := writeJSON(file, settings); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, srt, "--settings", file, "--", "true")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Dir = dir
	cmd.WaitDelay = probeWaitDelay
	if err := cmd.Run(); err != nil {
		if msg := lastLines(out.String(), 3); msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return err
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.TrimSpace(strings.Join(lines, " "))
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after a successful rename; a leftover temp file is harmless
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// A failed check is rerun after this long, so a fixed machine or a fresh
// install takes effect mid-session without probing before every claude.
var detectRetry = time.Minute

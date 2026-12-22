package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const SrtVersion = "0.0.84"

func ToolDir(clubHome string) string {
	return filepath.Join(clubHome, "tools", "srt", SrtVersion)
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
// install takes effect mid-session without probing before every command.
var detectRetry = time.Minute

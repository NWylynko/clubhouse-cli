package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type Filesystem struct {
	DenyRead   []Path `json:"denyRead"`
	AllowRead  []Path `json:"allowRead"`
	AllowWrite []Path `json:"allowWrite"`
	DenyWrite  []Path `json:"denyWrite"`
}

type Path struct {
	Path    string `json:"path"`
	Literal bool   `json:"literal"`
}

var credentialPaths = []string{
	".ssh", ".aws", ".config/gh", ".kube", ".docker",
	".gnupg", ".netrc", ".git-credentials", ".npmrc", ".pypirc",
	".config/gcloud", ".azure",
}

func ClaudeConfigDir(home string) string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	return filepath.Join(home, ".claude")
}

func TempDirs(goos string) []string {
	dirs := []string{"/tmp", os.TempDir()}
	if goos == "darwin" {
		dirs = append(dirs, darwinUserTempDir())
	}
	return uniqueClean(dirs)
}

var darwinUserTempDir = func() string {
	out, err := exec.Command("/usr/bin/getconf", "DARWIN_USER_TEMP_DIR").Output()
	dir := strings.TrimSpace(string(out))
	if err != nil || !filepath.IsAbs(dir) {
		return ""
	}
	return dir
}

func srtPackage(srt string) string {
	if srt == "" {
		return ""
	}
	real, err := filepath.EvalSymlinks(srt)
	if err != nil {
		return ""
	}
	return filepath.Dir(filepath.Dir(real))
}

func uniqueClean(in []string) []string {
	var out []string
	for _, p := range in {
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func lit(p string) Path { return Path{Path: p, Literal: true} }

func resolved(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

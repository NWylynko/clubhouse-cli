package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var scrubbedEnv = []string{
	"SSH_AUTH_SOCK", "GH_TOKEN", "GITHUB_TOKEN",
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	"NPM_TOKEN", "NODE_AUTH_TOKEN",
}

func cacheEnv(cache string) []string {
	return []string{
		"npm_config_cache=" + filepath.Join(cache, "npm"),
		"YARN_CACHE_FOLDER=" + filepath.Join(cache, "yarn"),
		"BUN_INSTALL_CACHE_DIR=" + filepath.Join(cache, "bun"),
		"PIP_CACHE_DIR=" + filepath.Join(cache, "pip"),
		"UV_CACHE_DIR=" + filepath.Join(cache, "uv"),
		"GOMODCACHE=" + filepath.Join(cache, "go", "mod"),
		"GOCACHE=" + filepath.Join(cache, "go", "build"),
		"XDG_CACHE_HOME=" + filepath.Join(cache, "xdg"),
	}
}

func Wrap(spec Spec, settings Settings, bin string, args []string) (string, []string, error) {
	dir := settingsDir(spec)
	file := filepath.Join(dir, "settings.json")
	writable := make([]string, 0, len(settings.Filesystem.AllowWrite))
	for _, w := range settings.Filesystem.AllowWrite {
		writable = append(writable, resolved(w.Path))
	}
	guarded := map[string]string{"the settings file": file, "srt": spec.Srt}
	if pkg := srtPackage(spec.Srt); pkg != "" {
		guarded["srt's package"] = pkg
	}
	for what, p := range guarded {
		for _, w := range writable {
			if within(resolved(p), w) {
				return "", nil, fmt.Errorf("%s (%s) would be inside %s, which the sandbox can write", what, p, w)
			}
		}
	}
	if spec.ClubHome != "" {
		tools := resolved(filepath.Join(spec.ClubHome, "tools"))
		for _, w := range writable {
			if within(tools, w) || within(w, tools) {
				return "", nil, fmt.Errorf("club's tools folder (%s) would be writable from inside the sandbox (%s)", tools, w)
			}
		}
	}
	cache := cacheDir(spec)
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return "", nil, err
	}
	if spec.OwnTmp {
		if err := os.MkdirAll(tmpDir(spec), 0o700); err != nil {
			return "", nil, err
		}
	}
	if err := writeJSON(file, settings); err != nil {
		return "", nil, err
	}
	out := []string{"--settings", file, "--", "env"}
	for _, k := range scrubbedEnv {
		out = append(out, "-u", k)
	}
	out = append(out, cacheEnv(cache)...)
	if spec.OwnTmp {
		out = append(out, "TMPDIR="+tmpDir(spec), "CLAUDE_CODE_TMPDIR="+tmpDir(spec))
	}
	out = append(out, bin)
	out = append(out, args...)
	return spec.Srt, out, nil
}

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

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

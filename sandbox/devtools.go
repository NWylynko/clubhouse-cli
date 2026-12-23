package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var dockerLogins = []string{"auths", "credsStore", "credHelpers"}

func dockerConfigDir(home string) string {
	if d := os.Getenv("DOCKER_CONFIG"); d != "" {
		return d
	}
	return filepath.Join(home, ".docker")
}

// DevDocker gives the sandbox a Docker config folder without the member's
// registry logins: config.json minus its logins (empty when the member has
// none), and the real folder's other entries (contexts, plugins, Docker
// Desktop's socket) linked in. Docker also keeps its build state there.
func DevDocker(home, clubHome string) (string, error) {
	real := dockerConfigDir(home)
	b, err := os.ReadFile(filepath.Join(real, "config.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	cfg := map[string]json.RawMessage{}
	_ = json.Unmarshal(b, &cfg)
	for _, k := range dockerLogins {
		delete(cfg, k)
	}
	dir := filepath.Join(clubHome, "sandbox", "docker")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := writeJSON(filepath.Join(dir, "config.json"), cfg); err != nil {
		return "", err
	}
	return dir, linkEntries(real, dir, func(name string) bool {
		return name == "config.json" || name == "buildx" || strings.HasPrefix(name, ".")
	})
}

func linkEntries(real, dir string, skip func(name string) bool) error {
	entries, err := os.ReadDir(real)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if skip(name) {
			continue
		}
		link, target := filepath.Join(dir, name), filepath.Join(real, name)
		if cur, err := os.Readlink(link); err == nil && cur == target {
			continue
		}
		_ = os.Remove(link)
		if err := os.Symlink(target, link); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

var (
	pythonMarkers = []string{"requirements.txt", "pyproject.toml", "setup.py", "setup.cfg", "Pipfile"}
	rubyMarkers   = []string{"Gemfile", "gems.rb"}
)

const pythonProbe = `import sys
sys.path[:] = [p for p in sys.path if p not in ("", ".", __import__("os").getcwd())]
import json, os, sysconfig
out = {"write": [], "make": []}
shared = {os.path.realpath(p) for p in ("/", "/usr", "/usr/local", "/opt/homebrew", "/opt/local")}
def folders(scheme, base):
    get = (lambda k: sysconfig.get_path(k, scheme)) if scheme else sysconfig.get_path
    paths = [get("purelib"), get("platlib")]
    if base is None or os.path.realpath(base) not in shared:
        paths.append(get("scripts"))
    return paths
venv = sys.prefix != sys.base_prefix
if venv or not os.path.exists(os.path.join(sysconfig.get_path("stdlib"), "EXTERNALLY-MANAGED")):
    out["write"] = [p for p in folders(None, sys.prefix) if os.access(p, os.W_OK)]
    if not venv:
        if hasattr(sysconfig, "get_preferred_scheme"):
            user = sysconfig.get_preferred_scheme("user")
        elif sys.platform == "darwin" and getattr(sys, "_framework", ""):
            user = "osx_framework_user"
        else:
            user = "posix_user"
        out["make"] = folders(user, None)
print(json.dumps(out))
`

const rubyProbe = `require "rubygems"; puts Gem.dir, Gem.bindir, Gem.user_dir`

var toolchainProbeTimeout = 5 * time.Second

// DevToolchain lists the folders outside the project where its Python or
// Ruby installs packages, so `pip install` and `bundle install` work as they
// do outside the sandbox: the interpreter's own folders when the member can
// write them, and pip's user folder (created here, as pip would) for an
// interpreter that isn't a venv. A system-managed Python (PEP 668) gets
// nothing, since pip refuses to install there, and the scripts folder of a
// Python installed system-wide (/usr/local/bin, /opt/homebrew/bin) is left
// out; pip's user folder keeps its scripts folder (~/.local/bin), as
// `pip install --user` needs it. The probes
// run outside the sandbox, so the Python one drops the project folder from
// its import path before importing anything; Ruby doesn't load from it.
func DevToolchain(ctx context.Context, home, workDir string) []string {
	var out []string
	if hasAny(workDir, pythonMarkers) {
		var got struct{ Write, Make []string }
		b := probeTool(ctx, workDir, "python3", "-c", pythonProbe)
		if b != nil && json.Unmarshal(b, &got) == nil {
			for _, d := range got.Make {
				if d != "" && os.MkdirAll(d, 0o755) == nil {
					out = append(out, d)
				}
			}
			out = append(out, writableDirs(got.Write)...)
		}
	}
	if hasAny(workDir, rubyMarkers) || hasGemspec(workDir) {
		if b := probeTool(ctx, workDir, "ruby", "-e", rubyProbe); b != nil {
			out = append(out, writableDirs(strings.Fields(string(b)))...)
		}
	}
	var unique []string
	for _, d := range out {
		if !slices.Contains(unique, d) {
			unique = append(unique, d)
		}
	}
	return unique
}

func usesPackage(dir, name string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Dependencies    map[string]any `json:"dependencies"`
		DevDependencies map[string]any `json:"devDependencies"`
	}
	if json.Unmarshal(b, &pkg) != nil {
		return false
	}
	_, dep := pkg.Dependencies[name]
	_, devDep := pkg.DevDependencies[name]
	return dep || devDep
}

func probeTool(ctx context.Context, dir, name string, args ...string) []byte {
	if _, err := exec.LookPath(name); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, toolchainProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil
	}
	return out.Bytes()
}

func hasGemspec(dir string) bool {
	m, _ := filepath.Glob(filepath.Join(dir, "*.gemspec"))
	return len(m) > 0
}

func writableDirs(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if info, err := os.Stat(d); err == nil && info.IsDir() && writable(d) {
			out = append(out, d)
		}
	}
	return out
}

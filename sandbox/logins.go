package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type toolLogin struct {
	files []string
	// cmd and env are empty for a login no install reads.
	cmd *regexp.Regexp
	env string
}

var (
	composerCmd = regexp.MustCompile(`(^|[^\w.-])composer(\.phar)?($|[^\w.-])`)
	cargoCmd    = regexp.MustCompile(`(^|[^\w.-])cargo($|[^\w.-])`)
)

const cargoTokenEnv = "CARGO_REGISTRIES_<NAME>_TOKEN"

var cargoLogins = []string{"credentials.toml", "credentials"}

// DevCargo gives cargo a home without the member's logins, with the real
// home's other entries linked in, or returns "" when it isn't needed. On Linux
// a hidden file still exists but can't be opened, and cargo then refuses a
// private registry even when its token is in the environment. On macOS the
// file looks missing, which cargo accepts.
func DevCargo(goos, home, clubHome string, env []string) (string, error) {
	real := os.Getenv("CARGO_HOME")
	if real == "" {
		real = filepath.Join(home, ".cargo")
	}
	hidden := existing([]string{filepath.Join(real, cargoLogins[0]), filepath.Join(real, cargoLogins[1])})
	if goos != "linux" || !filepath.IsAbs(real) || len(hidden) == 0 || !hasEnv(env, cargoTokenEnv) {
		return "", nil
	}
	dir := filepath.Join(clubHome, "sandbox", "cargo")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, linkEntries(real, dir, func(name string) bool { return slices.Contains(cargoLogins, name) })
}

// toolLogins lists every place RubyGems (Gem::ConfigFile#credentials_path),
// Composer (Factory::getHomeDir) and cargo ($CARGO_HOME) can keep a login.
func toolLogins(home string) []toolLogin {
	in := func(names []string, dirs ...string) []string {
		var out []string
		for _, d := range uniqueClean(dirs) {
			if !filepath.IsAbs(d) {
				continue
			}
			for _, n := range names {
				out = append(out, filepath.Join(d, n))
			}
		}
		return out
	}
	under := func(env string, rel ...string) string {
		d := os.Getenv(env)
		if d == "" {
			return ""
		}
		return filepath.Join(append([]string{d}, rel...)...)
	}
	return []toolLogin{
		{files: in([]string{"credentials"},
			filepath.Join(home, ".gem"), under("XDG_DATA_HOME", "gem"), filepath.Join(home, ".local", "share", "gem"))},
		{files: in([]string{"auth.json"},
			under("COMPOSER_HOME"), under("XDG_CONFIG_HOME", "composer"), filepath.Join(home, ".config", "composer"), filepath.Join(home, ".composer")),
			cmd: composerCmd, env: "COMPOSER_AUTH"},
		{files: in(cargoLogins, under("CARGO_HOME"), filepath.Join(home, ".cargo")),
			cmd: cargoCmd, env: cargoTokenEnv},
	}
}

// HiddenLoginHint is the line to print when the install cmd failed in the dev
// sandbox and a login it may have needed is hidden there, or "".
func HiddenLoginHint(cmd, env []string) string {
	home, _ := os.UserHomeDir()
	text := strings.Join(cmd, " ")
	for _, l := range toolLogins(home) {
		if l.cmd == nil || !l.cmd.MatchString(text) || hasEnv(env, l.env) {
			continue
		}
		if found := existing(l.files); len(found) > 0 {
			file := found[0]
			if rel, ok := strings.CutPrefix(file, home+string(filepath.Separator)); ok {
				file = "~/" + filepath.ToSlash(rel)
			}
			return fmt.Sprintf("club's sandbox hides %s from installs. If this one needs that login, set %s before you start club.", file, l.env)
		}
	}
	return ""
}

func hasEnv(env []string, name string) bool {
	prefix, suffix, pattern := strings.Cut(name, "<NAME>")
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if v == "" {
			continue
		}
		if k == name || pattern && strings.HasPrefix(k, prefix) && strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

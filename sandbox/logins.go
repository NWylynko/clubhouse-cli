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
	// The rest is empty for a login no install reads: the tool's command, the
	// variable to name in a hint, and what a set one looks like.
	cmd *regexp.Regexp
	env string
	set *regexp.Regexp
}

func toolCommand(name string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^\w.-])` + name + `($|[^\w.-])`)
}

var (
	composerCmd = toolCommand(`composer(\.phar)?`)
	cargoCmd    = toolCommand(`cargo`)
	bundlerCmd  = toolCommand(`bundler?`)
	poetryCmd   = toolCommand(`poetry`)
	uvCmd       = toolCommand(`uv`)

	composerAuthSet = regexp.MustCompile(`^COMPOSER_AUTH=.`)
	cargoTokenSet   = regexp.MustCompile(`^CARGO_REGISTRIES_.+_TOKEN=.`)
	bundlerHostSet  = regexp.MustCompile(`^BUNDLE_[^=]+__[^=]+=.`)
	poetryLoginSet  = regexp.MustCompile(`^POETRY_HTTP_BASIC_.+_PASSWORD=.`)
	uvLoginSet      = regexp.MustCompile(`^UV_INDEX_.+_PASSWORD=.`)
)

var (
	cargoLogins  = []string{"credentials.toml", "credentials"}
	poetryLogins = []string{"auth.toml"}
)

// DevCargo gives cargo a home without the member's logins, or returns "" when
// it isn't needed. On Linux a hidden file still exists but can't be opened, and
// cargo then refuses a private registry even when its token is in the
// environment. On macOS the file looks missing, which cargo accepts.
func DevCargo(goos, home, clubHome string, env []string) (string, error) {
	real := os.Getenv("CARGO_HOME")
	if real == "" {
		real = filepath.Join(home, ".cargo")
	}
	if goos != "linux" || !slices.ContainsFunc(env, cargoTokenSet.MatchString) {
		return "", nil
	}
	return folderWithoutLogins(real, filepath.Join(clubHome, "sandbox", "cargo"), cargoLogins)
}

// DevPoetry gives Poetry a config folder without the member's logins, or
// returns "" when there are none. Poetry stops on a login file it can't open,
// even when every package is public.
func DevPoetry(goos, home, clubHome string) (string, error) {
	return folderWithoutLogins(poetryConfigDirs(goos, home)[0], filepath.Join(clubHome, "sandbox", "poetry"), poetryLogins)
}

// folderWithoutLogins links everything in real but its logins into dir. It
// returns "" when real holds no login.
func folderWithoutLogins(real, dir string, logins []string) (string, error) {
	if !filepath.IsAbs(real) || !hasAny(real, logins) {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, linkEntries(real, dir, func(name string) bool { return slices.Contains(logins, name) })
}

// poetryConfigDirs lists the folders Poetry's CONFIG_DIR can be, the one it
// uses here first.
func poetryConfigDirs(goos, home string) []string {
	dirs := []string{os.Getenv("POETRY_CONFIG_DIR"), underEnv("XDG_CONFIG_HOME", "pypoetry")}
	if goos == "darwin" {
		dirs = append(dirs, filepath.Join(home, "Library", "Application Support", "pypoetry"))
	}
	return uniqueClean(append(dirs, filepath.Join(home, ".config", "pypoetry")))
}

func underEnv(env string, rel ...string) string {
	d := os.Getenv(env)
	if d == "" {
		return ""
	}
	return filepath.Join(append([]string{d}, rel...)...)
}

// ToolLogins lists every place the package managers and wrangler can keep a
// login.
func ToolLogins(goos, home string) []string {
	var out []string
	for _, l := range toolLogins(goos, home) {
		out = append(out, l.files...)
	}
	return append(out, wranglerLoginFiles(goos, home)...)
}

// toolLogins follows each tool's own lookup: RubyGems
// (Gem::ConfigFile#credentials_path), Composer (Factory::getHomeDir), cargo
// ($CARGO_HOME), Bundler (Settings#global_config_file), Poetry (CONFIG_DIR)
// and uv (StateStore).
func toolLogins(goos, home string) []toolLogin {
	in := func(names []string, dirs ...string) []string {
		var out []string
		for _, d := range uniqueClean(dirs) {
			for _, n := range names {
				out = append(out, filepath.Join(d, n))
			}
		}
		return out
	}
	uvDirs := []string{os.Getenv("UV_CREDENTIALS_DIR"), underEnv("XDG_DATA_HOME", "uv", "credentials"), filepath.Join(home, ".local", "share", "uv", "credentials")}
	if goos == "darwin" {
		uvDirs = append(uvDirs, filepath.Join(home, "Library", "Application Support", "uv", "credentials"))
	}
	logins := []toolLogin{
		{files: in([]string{"credentials"},
			filepath.Join(home, ".gem"), underEnv("XDG_DATA_HOME", "gem"), filepath.Join(home, ".local", "share", "gem"))},
		{files: in([]string{"auth.json"},
			os.Getenv("COMPOSER_HOME"), underEnv("XDG_CONFIG_HOME", "composer"), filepath.Join(home, ".config", "composer"), filepath.Join(home, ".composer")),
			cmd: composerCmd, env: "COMPOSER_AUTH", set: composerAuthSet},
		{files: in(cargoLogins, os.Getenv("CARGO_HOME"), filepath.Join(home, ".cargo")),
			cmd: cargoCmd, env: "CARGO_REGISTRIES_<NAME>_TOKEN", set: cargoTokenSet},
		{files: uniqueClean([]string{os.Getenv("BUNDLE_CONFIG"), os.Getenv("BUNDLE_USER_CONFIG"), underEnv("BUNDLE_USER_HOME", "config"), filepath.Join(home, ".bundle", "config")}),
			cmd: bundlerCmd, env: "BUNDLE_GEMS__EXAMPLE__COM (for gems.example.com)", set: bundlerHostSet},
		{files: in(poetryLogins, poetryConfigDirs(goos, home)...),
			cmd: poetryCmd, env: "POETRY_HTTP_BASIC_<NAME>_USERNAME and _PASSWORD", set: poetryLoginSet},
		{files: in([]string{"credentials.toml"}, uvDirs...),
			cmd: uvCmd, env: "UV_INDEX_<NAME>_USERNAME and _PASSWORD", set: uvLoginSet},
	}
	for i := range logins {
		logins[i].files = slices.DeleteFunc(logins[i].files, func(f string) bool { return !filepath.IsAbs(f) })
	}
	return logins
}

// HiddenLoginHint is the line to print when the install cmd failed in the dev
// sandbox and a login it may have needed is hidden there, or "".
func HiddenLoginHint(cmd, env []string) string {
	home, _ := os.UserHomeDir()
	text := strings.Join(cmd, " ")
	for _, l := range toolLogins(goos(), home) {
		if l.cmd == nil || !l.cmd.MatchString(text) || slices.ContainsFunc(env, l.set.MatchString) {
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

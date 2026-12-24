package sandbox_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

func policyFile(t *testing.T, spec sandbox.DevSpec) (machLookup []string, has bool) {
	t.Helper()
	b, err := sandbox.DevPolicyFileForTest(spec)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Network *map[string]json.RawMessage `json:"network"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Network == nil {
		return nil, false
	}
	for k := range *got.Network {
		if k != "allowMachLookup" {
			t.Errorf("the policy's network section names %s; it may only add mach lookups, or it could cut the dev server off: %s", k, b)
		}
	}
	if err := json.Unmarshal((*got.Network)["allowMachLookup"], &machLookup); err != nil {
		t.Fatal(err)
	}
	return machLookup, true
}

func TestOnMacTheDevSandboxCanWatchFilesAndVerifyTLSThroughTheSystem(t *testing.T) {
	home, club := t.TempDir(), t.TempDir()
	spec := sandbox.DevSpec{GOOS: "darwin", Home: home, ClubHome: club, WorkDir: filepath.Join(club, "sessions", "482913", "work")}
	got, _ := policyFile(t, spec)
	for _, want := range []string{"com.apple.FSEvents", "com.apple.trustd.agent"} {
		if !slices.Contains(got, want) {
			t.Errorf("macOS policy allows mach lookups %q, missing %s", got, want)
		}
	}
	if len(got) != 2 {
		t.Errorf("macOS policy allows mach lookups %q, want only FSEvents and trustd", got)
	}
}

func TestOnLinuxThePolicyAllowsNoMachLookups(t *testing.T) {
	home, club := t.TempDir(), t.TempDir()
	spec := sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: club, WorkDir: filepath.Join(club, "sessions", "482913", "work")}
	if got, has := policyFile(t, spec); has {
		t.Errorf("the Linux policy has a network section (allowMachLookup %q)", got)
	}
	if got := sandbox.DevMachLookup("linux"); got != nil {
		t.Errorf("DevMachLookup(linux) = %q", got)
	}
}

func wranglerProject(t *testing.T, club string) string {
	t.Helper()
	work := filepath.Join(club, "sessions", "482913", "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "wrangler.toml"), []byte("name = \"w\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return work
}

func TestWranglersLoginIsHiddenInEveryFolderItCanUse(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			home, club := t.TempDir(), t.TempDir()
			homes := []string{
				filepath.Join(home, ".wrangler"),
				filepath.Join(xdg, ".wrangler"),
				filepath.Join(home, ".config", ".wrangler"),
			}
			if goos == "darwin" {
				homes = append(homes, filepath.Join(home, "Library", "Preferences", ".wrangler"))
			}
			for _, h := range homes {
				if err := os.MkdirAll(filepath.Join(h, "config"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: goos, Home: home, ClubHome: club, WorkDir: wranglerProject(t, club)})
			deny, denyWrite, write := paths(fs.DenyRead), paths(fs.DenyWrite), paths(fs.AllowWrite)
			for _, h := range homes {
				for _, login := range []string{"config", "wrangler-temporary-account.toml"} {
					if !slices.Contains(deny, filepath.Join(h, login)) {
						t.Errorf("%s is readable: deny %q", filepath.Join(h, login), deny)
					}
				}
				if !slices.Contains(denyWrite, filepath.Join(h, "config")) {
					t.Errorf("%s is writable: deny write %q", filepath.Join(h, "config"), denyWrite)
				}
				if !slices.Contains(write, h) {
					t.Errorf("wrangler can't write its folder %s: %q", h, write)
				}
			}
		})
	}
}

func TestAWranglerProjectGetsTheFolderWranglerUsesOnThisSystem(t *testing.T) {
	cases := []struct {
		name, goos string
		xdg        bool
		legacy     bool
		want       func(home, xdg string) string
	}{
		{"macOS", "darwin", false, false, func(h, _ string) string { return filepath.Join(h, "Library", "Preferences", ".wrangler") }},
		{"Linux", "linux", false, false, func(h, _ string) string { return filepath.Join(h, ".config", ".wrangler") }},
		{"XDG_CONFIG_HOME", "darwin", true, false, func(_, x string) string { return filepath.Join(x, ".wrangler") }},
		{"an older wrangler's ~/.wrangler", "darwin", true, true, func(h, _ string) string { return filepath.Join(h, ".wrangler") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, club, xdg := t.TempDir(), t.TempDir(), ""
			if c.xdg {
				xdg = t.TempDir()
			}
			t.Setenv("XDG_CONFIG_HOME", xdg)
			if c.legacy {
				if err := os.MkdirAll(filepath.Join(home, ".wrangler"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: c.goos, Home: home, ClubHome: club, WorkDir: wranglerProject(t, club)})
			want := c.want(home, xdg)
			if info, err := os.Stat(want); err != nil || !info.IsDir() {
				t.Errorf("%s wasn't created: %v", want, err)
			}
			if !slices.Contains(paths(fs.AllowWrite), want) {
				t.Errorf("wrangler can't write %s: %q", want, paths(fs.AllowWrite))
			}
			for _, other := range []string{filepath.Join(home, "Library", "Preferences", ".wrangler"), filepath.Join(home, ".config", ".wrangler"), filepath.Join(home, ".wrangler")} {
				if other == want {
					continue
				}
				if _, err := os.Stat(other); err == nil {
					t.Errorf("%s was created, but wrangler uses %s here", other, want)
				}
			}
		})
	}
}

func TestOnLinuxNoMacFolderIsInThePolicy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	home, club := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "Library", "Preferences", ".wrangler"), 0o755); err != nil {
		t.Fatal(err)
	}
	fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: "linux", Home: home, ClubHome: club, WorkDir: wranglerProject(t, club)})
	for _, list := range [][]sandbox.Path{fs.DenyRead, fs.AllowWrite, fs.DenyWrite} {
		for _, p := range paths(list) {
			if filepath.Dir(p) == filepath.Join(home, "Library", "Preferences", ".wrangler") || p == filepath.Join(home, "Library", "Preferences", ".wrangler") {
				t.Errorf("a macOS-only wrangler folder is in the Linux policy: %s", p)
			}
		}
	}
}

func TestOnMacTheDevSandboxCanWriteTheSystemsTempFolderWhateverTMPDIRSays(t *testing.T) {
	system, custom := t.TempDir(), t.TempDir()
	t.Cleanup(sandbox.SetDarwinUserTempDirForTest(func() string { return system + "/" }))
	writable := func(goos, tmpdir string) []string {
		t.Setenv("TMPDIR", tmpdir)
		home, club := t.TempDir(), t.TempDir()
		fs := sandbox.DevPolicy(sandbox.DevSpec{GOOS: goos, Home: home, ClubHome: club, WorkDir: filepath.Join(club, "sessions", "482913", "work")})
		return paths(fs.AllowWrite)
	}

	got := writable("darwin", custom)
	for _, want := range []string{"/tmp", custom, system} {
		if !slices.Contains(got, want) {
			t.Errorf("with TMPDIR set to another folder, %s isn't writable: %q", want, got)
		}
	}
	if got := writable("linux", custom); slices.Contains(got, system) {
		t.Errorf("macOS's temp folder is in the Linux policy: %q", got)
	}

	normal := writable("darwin", system+"/")
	sandbox.SetDarwinUserTempDirForTest(func() string { return "" })
	if without := writable("darwin", system+"/"); len(normal) != len(without) {
		t.Errorf("with the normal TMPDIR the policy changed: %q, was %q", normal, without)
	}
}

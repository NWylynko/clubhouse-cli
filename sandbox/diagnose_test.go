package sandbox_test

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

type fakeMachine struct {
	goos    string
	env     map[string]string
	missing map[string]bool
	node    string
	files   map[string]string
	bwrap   error
	bwrapTo string
	srt     sandbox.Status
	ran     []string
	home    string
}

func linuxThatCanSandbox() *fakeMachine {
	return &fakeMachine{
		goos:    "linux",
		env:     map[string]string{},
		missing: map[string]bool{},
		node:    "v22.12.0\n",
		files:   map[string]string{"/etc/os-release": "ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"24.04\"\n"},
		srt:     sandbox.Status{Srt: "/home/ana/.club/tools/srt/0.0.84/node_modules/.bin/srt", Usable: true},
	}
}

func (f *fakeMachine) machine() sandbox.Machine {
	return sandbox.Machine{
		GOOS:     f.goos,
		ClubHome: f.clubHome(),
		Getenv:   func(k string) string { return f.env[k] },
		LookPath: func(bin string) (string, error) {
			if f.missing[bin] {
				return "", errors.New("not found")
			}
			return "/usr/bin/" + bin, nil
		},
		ReadFile: func(p string) ([]byte, error) {
			if s, ok := f.files[p]; ok {
				return []byte(s), nil
			}
			return nil, fs.ErrNotExist
		},
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			f.ran = append(f.ran, strings.Join(append([]string{name}, args...), " "))
			switch name {
			case "node":
				return []byte(f.node), nil
			case "bwrap":
				return []byte(f.bwrapTo), f.bwrap
			}
			return nil, errors.New("unexpected command " + name)
		},
		Detect: func(context.Context, string) sandbox.Status { return f.srt },
	}
}

func (f *fakeMachine) clubHome() string {
	if f.home != "" {
		return f.home
	}
	return "/home/ana/.club"
}

func diagnose(t *testing.T, f *fakeMachine) sandbox.Report {
	t.Helper()
	r := sandbox.Diagnose(context.Background(), f.machine())
	t.Logf("case=%s problem=%q fix=%q", r.Case, r.Problem, r.Fix)
	return r
}

func mustSay(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s should say %q, said:\n%s", what, w, got)
		}
	}
}

func TestALinuxMachineWithEverythingSrtNeedsIsSandboxed(t *testing.T) {
	r := diagnose(t, linuxThatCanSandbox())
	if !r.Sandboxed() || r.Case != sandbox.Sandboxed {
		t.Fatalf("got %+v, want sandboxed", r)
	}
	mustSay(t, "the summary", r.Summary(), "run inside srt")
}

func TestClubSandboxOffIsSaidAndNothingIsProbed(t *testing.T) {
	f := linuxThatCanSandbox()
	f.env["CLUB_SANDBOX"] = "off"
	r := diagnose(t, f)
	if r.Sandboxed() || r.Case != sandbox.TurnedOff {
		t.Fatalf("got %+v, want turned off", r)
	}
	mustSay(t, "the summary", r.Summary(), "run without a sandbox", "CLUB_SANDBOX=off")
	if len(f.ran) != 0 {
		t.Fatalf("CLUB_SANDBOX=off still ran %q", f.ran)
	}
}

func TestOnWindowsNothingIsSandboxedAndNothingIsProbed(t *testing.T) {
	f := linuxThatCanSandbox()
	f.goos = "windows"
	r := diagnose(t, f)
	if r.Sandboxed() || r.Case != sandbox.Windows {
		t.Fatalf("got %+v, want windows", r)
	}
	mustSay(t, "the summary", r.Summary(), "run without a sandbox", "Windows")
	if len(f.ran) != 0 {
		t.Fatalf("on Windows it still ran %q", f.ran)
	}
}

func TestOnMacOSItSandboxesWithNoExtraTools(t *testing.T) {
	f := linuxThatCanSandbox()
	f.goos = "darwin"
	f.missing["bwrap"], f.missing["rg"], f.missing["socat"] = true, true, true
	r := diagnose(t, f)
	if !r.Sandboxed() {
		t.Fatalf("got %+v, want sandboxed", r)
	}
	for _, ran := range f.ran {
		if strings.HasPrefix(ran, "bwrap") {
			t.Fatalf("probed bwrap on macOS: %q", f.ran)
		}
	}
}

func TestSocatIsNotNeeded(t *testing.T) {
	f := linuxThatCanSandbox()
	f.missing["socat"] = true
	if r := diagnose(t, f); !r.Sandboxed() {
		t.Fatalf("a machine without socat: got %+v, want sandboxed", r)
	}
}

func TestInAContainerItIsQuietAndNothingIsProbed(t *testing.T) {
	for name, set := range map[string]func(*fakeMachine){
		"docker":     func(f *fakeMachine) { f.files["/.dockerenv"] = "" },
		"podman":     func(f *fakeMachine) { f.files["/run/.containerenv"] = "" },
		"env":        func(f *fakeMachine) { f.env["container"] = "oci" },
		"kubernetes": func(f *fakeMachine) { f.env["KUBERNETES_SERVICE_HOST"] = "10.0.0.1" },
	} {
		t.Run(name, func(t *testing.T) {
			f := linuxThatCanSandbox()
			set(f)
			r := diagnose(t, f)
			if r.Case != sandbox.Container || !r.Quiet() {
				t.Fatalf("got %+v, want a quiet container case", r)
			}
			if len(f.ran) != 0 {
				t.Fatalf("in a container it still ran %q", f.ran)
			}
		})
	}
}

func TestARememberedOffIsRespected(t *testing.T) {
	f := linuxThatCanSandbox()
	f.home = t.TempDir()
	if err := sandbox.Remember(f.home, sandbox.ChoseOff); err != nil {
		t.Fatal(err)
	}
	r := diagnose(t, f)
	if r.Case != sandbox.TurnedOff {
		t.Fatalf("got %+v, want turned off", r)
	}
	mustSay(t, "the summary", r.Summary(), "--sandbox off", "club doctor --sandbox install")
	f.env["CLUB_SANDBOX"] = "install"
	if r := diagnose(t, f); !r.Sandboxed() {
		t.Fatalf("CLUB_SANDBOX=install should override a remembered off: %+v", r)
	}
}

func TestNodeMissingOrTooOldIsNamedWithTheVersionSrtNeeds(t *testing.T) {
	for name, set := range map[string]func(*fakeMachine){
		"missing": func(f *fakeMachine) { f.missing["node"] = true },
		"22.11":   func(f *fakeMachine) { f.node = "v22.11.0\n" },
		"20":      func(f *fakeMachine) { f.node = "v20.18.1\n" },
	} {
		t.Run(name, func(t *testing.T) {
			f := linuxThatCanSandbox()
			set(f)
			r := diagnose(t, f)
			if r.Sandboxed() || r.Case != sandbox.NoNode {
				t.Fatalf("got %+v, want no usable node", r)
			}
			mustSay(t, "the summary", r.Summary(), "run without a sandbox", "Node 22.12")
		})
	}
	f := linuxThatCanSandbox()
	f.node = "v24.1.0\n"
	if r := diagnose(t, f); !r.Sandboxed() {
		t.Fatalf("Node 24 counts as too old: %+v", r)
	}
}

func TestMissingBwrapOrRipgrepGivesTheOneInstallCommandForTheDistro(t *testing.T) {
	cases := []struct {
		osRelease string
		missing   []string
		want      string
	}{
		{"ID=ubuntu\nID_LIKE=debian\n", []string{"bwrap", "rg"}, "sudo apt-get install bubblewrap ripgrep"},
		{"ID=debian\n", []string{"rg"}, "sudo apt-get install ripgrep"},
		{"ID=fedora\n", []string{"bwrap"}, "sudo dnf install bubblewrap"},
		{"ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\n", []string{"bwrap", "rg"}, "sudo dnf install bubblewrap ripgrep"},
		{"ID=arch\n", []string{"bwrap", "rg"}, "sudo pacman -S bubblewrap ripgrep"},
		{"ID=alpine\n", []string{"rg"}, "sudo apk add ripgrep"},
		{"ID=opensuse-tumbleweed\nID_LIKE=\"opensuse suse\"\n", []string{"bwrap"}, "sudo zypper install bubblewrap"},
		{"ID=nixos\n", []string{"bwrap"}, "install bubblewrap with your package manager"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.missing, "+")+"@"+strings.SplitN(c.osRelease, "\n", 2)[0], func(t *testing.T) {
			f := linuxThatCanSandbox()
			f.files["/etc/os-release"] = c.osRelease
			for _, m := range c.missing {
				f.missing[m] = true
			}
			r := diagnose(t, f)
			if r.Sandboxed() || r.Case != sandbox.MissingTools {
				t.Fatalf("got %+v, want missing tools", r)
			}
			mustSay(t, "the fix", r.Fix, c.want)
			mustSay(t, "the summary", r.Summary(), "run without a sandbox")
			for _, ran := range f.ran {
				if strings.HasPrefix(ran, "bwrap") {
					t.Fatalf("probed bwrap although it is missing: %q", f.ran)
				}
			}
		})
	}
}

func TestUbuntusAppArmorUserNamespaceRestrictionIsNamedNotChanged(t *testing.T) {
	f := linuxThatCanSandbox()
	f.bwrap = errors.New("exit status 1")
	f.bwrapTo = "bwrap: setting up uid map: Permission denied\n"
	f.files["/proc/sys/kernel/apparmor_restrict_unprivileged_userns"] = "1\n"
	r := diagnose(t, f)
	if r.Sandboxed() || r.Case != sandbox.NoUserNamespaces {
		t.Fatalf("got %+v, want no user namespaces", r)
	}
	mustSay(t, "the summary", r.Summary(), "run without a sandbox", "kernel.apparmor_restrict_unprivileged_userns=1", "AppArmor")
	mustSay(t, "the fix", r.Fix, "sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0", "club won't change it")
	want := "bwrap --unshare-user --dev-bind / / true"
	if len(f.ran) == 0 || f.ran[len(f.ran)-1] != want {
		t.Fatalf("the probe ran %q, want it to end with %q", f.ran, want)
	}
}

func TestOtherUserNamespaceBlocksAreNamedToo(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		say   []string
		fix   string
	}{
		"max_user_namespaces":       {map[string]string{"/proc/sys/user/max_user_namespaces": "0\n"}, []string{"user.max_user_namespaces=0"}, "sudo sysctl -w user.max_user_namespaces="},
		"unprivileged_userns_clone": {map[string]string{"/proc/sys/kernel/unprivileged_userns_clone": "0\n"}, []string{"kernel.unprivileged_userns_clone=0"}, "sudo sysctl -w kernel.unprivileged_userns_clone=1"},
		"a container":               {map[string]string{}, []string{"user namespaces", "No permissions to create new namespace"}, "container"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := linuxThatCanSandbox()
			f.bwrap = errors.New("exit status 1")
			f.bwrapTo = "bwrap: No permissions to create new namespace, likely because the kernel does not allow non-privileged user namespaces.\n"
			for k, v := range c.files {
				f.files[k] = v
			}
			r := diagnose(t, f)
			if r.Sandboxed() || r.Case != sandbox.NoUserNamespaces {
				t.Fatalf("got %+v, want no user namespaces", r)
			}
			mustSay(t, "the summary", r.Summary(), append([]string{"run without a sandbox"}, c.say...)...)
			mustSay(t, "the fix", r.Fix, c.fix)
		})
	}
}

func TestSrtNotInstalledSaysSo(t *testing.T) {
	f := linuxThatCanSandbox()
	f.srt = sandbox.Status{Reason: "srt is not installed"}
	r := diagnose(t, f)
	if r.Sandboxed() || r.Case != sandbox.NotInstalled {
		t.Fatalf("got %+v, want not installed", r)
	}
	mustSay(t, "the summary", r.Summary(), "run without a sandbox", "srt isn't installed")
}

func TestSrtsOwnProbeErrorIsPassedOn(t *testing.T) {
	f := linuxThatCanSandbox()
	f.srt = sandbox.Status{Srt: "/usr/local/bin/srt", Reason: "Error: seccomp filter could not be applied"}
	r := diagnose(t, f)
	if r.Sandboxed() || r.Case != sandbox.SrtFailed {
		t.Fatalf("got %+v, want srt's own failure", r)
	}
	mustSay(t, "the summary", r.Summary(), "run without a sandbox", "seccomp filter could not be applied")
}

func TestOnlyLinuxAndMacOSAreSupported(t *testing.T) {
	f := linuxThatCanSandbox()
	f.goos = "freebsd"
	r := diagnose(t, f)
	if r.Sandboxed() || r.Case != sandbox.OtherOS {
		t.Fatalf("got %+v, want unsupported OS", r)
	}
	mustSay(t, "the summary", r.Summary(), "run without a sandbox", "freebsd")
}

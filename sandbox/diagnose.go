package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const EnvVar = "CLUB_SANDBOX"

func Off() bool { return strings.EqualFold(strings.TrimSpace(os.Getenv(EnvVar)), "off") }

type Case string

const (
	Sandboxed        Case = "sandboxed"
	TurnedOff        Case = "off"
	Windows          Case = "windows"
	MacOS            Case = "macos"
	OtherOS          Case = "unsupported-os"
	NoNode           Case = "node"
	MissingTools     Case = "tools"
	NoUserNamespaces Case = "userns"
	NotInstalled     Case = "not-installed"
	SrtFailed        Case = "srt"
)

type Report struct {
	Case    Case
	Problem string
	Fix     string
	Srt     string
}

func (r Report) Sandboxed() bool { return r.Case == Sandboxed }

func (r Report) Summary() string {
	if r.Sandboxed() {
		return "the merge agent on this machine runs inside srt (" + r.Srt + ")"
	}
	s := "the merge agent on this machine runs without a sandbox: " + r.Problem
	if r.Fix != "" {
		s += "\nfix: " + r.Fix
	}
	return s
}

type Machine struct {
	GOOS     string
	ClubHome string
	Getenv   func(string) string
	LookPath func(string) (string, error)
	ReadFile func(string) ([]byte, error)
	Run      func(ctx context.Context, name string, args ...string) ([]byte, error)
	Detect   func(ctx context.Context, clubHome string) Status
}

var toolProbeTimeout = 10 * time.Second

const probeWaitDelay = 500 * time.Millisecond

func Here(clubHome string) Machine {
	return Machine{
		GOOS:     runtime.GOOS,
		ClubHome: clubHome,
		Getenv:   os.Getenv,
		LookPath: exec.LookPath,
		ReadFile: os.ReadFile,
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			ctx, cancel := context.WithTimeout(ctx, toolProbeTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.WaitDelay = probeWaitDelay
			return cmd.CombinedOutput()
		},
		Detect: Detect,
	}
}

const (
	minNodeMajor = 22
	minNodeMinor = 12
)

var linuxTools = []struct{ bin, pkg string }{
	{"bwrap", "bubblewrap"},
	{"socat", "socat"},
	{"rg", "ripgrep"},
}

func Diagnose(ctx context.Context, m Machine) Report {
	if r, ok := precheck(ctx, m); !ok {
		return r
	}
	var missing []string
	for _, t := range linuxTools {
		if _, err := m.LookPath(t.bin); err != nil {
			missing = append(missing, t.pkg)
		}
	}
	if len(missing) > 0 {
		return Report{Case: MissingTools,
			Problem: "srt needs " + join(missing) + ", and this machine doesn't have " + them(missing) + ".",
			Fix:     installCommand(m, missing) + ", then run club again."}
	}
	if out, err := m.Run(ctx, "bwrap", "--unshare-user", "--dev-bind", "/", "/", "true"); err != nil {
		return userNamespaces(m, lastLines(string(out), 2), err)
	}
	st := m.Detect(ctx, m.ClubHome)
	if st.Srt == "" {
		problem := "srt isn't installed."
		if isExecutable(pinnedBin(ToolDir(m.ClubHome))) {
			if err := Verify(m.ClubHome); err != nil {
				problem = "club's copy of srt in " + ToolDir(m.ClubHome) + " doesn't match the pinned one (" + err.Error() + "), so club won't run it."
			}
		}
		return Report{Case: NotInstalled, Problem: problem, Fix: InstallHint}
	}
	if !st.Usable {
		return Report{Case: SrtFailed, Srt: st.Srt,
			Problem: "srt at " + st.Srt + " can't sandbox here: " + st.Reason,
			Fix:     "what srt said above is what it is missing; `club doctor` checks again."}
	}
	return Report{Case: Sandboxed, Srt: st.Srt}
}

const InstallHint = "run `club doctor --sandbox install` to install srt " + SrtVersion + " (or start club with CLUB_SANDBOX=install); club remembers the choice for this machine."

func precheck(ctx context.Context, m Machine) (Report, bool) {
	if strings.EqualFold(strings.TrimSpace(m.Getenv(EnvVar)), "off") {
		return Report{Case: TurnedOff, Problem: EnvVar + "=off is set.", Fix: "unset " + EnvVar + " to let club sandbox it."}, false
	}
	switch m.GOOS {
	case "linux":
	case "windows":
		return Report{Case: Windows, Problem: "club doesn't sandbox it on Windows.",
			Fix: "let a teammate on Linux run it: `club hand-off conductor` on this machine."}, false
	case "darwin":
		return Report{Case: MacOS, Problem: "srt isn't verified on macOS yet, so club runs it unsandboxed there for now.",
			Fix: "nothing to do here: a later club release sandboxes it on macOS."}, false
	default:
		return Report{Case: OtherOS, Problem: "club only sandboxes it on Linux, and this is " + m.GOOS + ".",
			Fix: "let a teammate on Linux run it: `club hand-off conductor` on this machine."}, false
	}
	return nodeProblem(ctx, m)
}

func nodeProblem(ctx context.Context, m Machine) (Report, bool) {
	want := fmt.Sprintf("Node %d.%d or later", minNodeMajor, minNodeMinor)
	fix := "install " + want + " (https://nodejs.org), then run club again."
	if _, err := m.LookPath("node"); err != nil {
		return Report{Case: NoNode, Problem: "srt needs " + want + ", and this machine has no node.", Fix: fix}, false
	}
	out, err := m.Run(ctx, "node", "--version")
	v := strings.TrimSpace(string(out))
	if err != nil {
		return Report{Case: NoNode, Problem: "srt needs " + want + ", and `node --version` failed here: " + err.Error() + ".", Fix: fix}, false
	}
	major, minor, ok := nodeVersion(v)
	if !ok || major < minNodeMajor || (major == minNodeMajor && minor < minNodeMinor) {
		return Report{Case: NoNode, Problem: "srt needs " + want + ", and this machine has node " + v + ".", Fix: fix}, false
	}
	return Report{}, true
}

func nodeVersion(v string) (int, int, bool) {
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	return major, minor, err1 == nil && err2 == nil
}

func osRelease(m Machine) map[string]string {
	b, err := m.ReadFile("/etc/os-release")
	if err != nil {
		return nil
	}
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok {
			out[k] = strings.Trim(v, `"'`)
		}
	}
	return out
}

func installCommand(m Machine, pkgs []string) string {
	rel := osRelease(m)
	ids := strings.Fields(rel["ID"] + " " + rel["ID_LIKE"])
	has := func(names ...string) bool {
		for _, id := range ids {
			for _, n := range names {
				if id == n {
					return true
				}
			}
		}
		return false
	}
	list := strings.Join(pkgs, " ")
	switch {
	case has("debian", "ubuntu"):
		return "`sudo apt-get install " + list + "`"
	case has("fedora", "rhel", "centos"):
		return "`sudo dnf install " + list + "`"
	case has("arch"):
		return "`sudo pacman -S " + list + "`"
	case has("alpine"):
		return "`sudo apk add " + list + "`"
	case has("suse", "opensuse"):
		return "`sudo zypper install " + list + "`"
	}
	return "install " + list + " with your package manager"
}

func userNamespaces(m Machine, said string, err error) Report {
	said = strings.TrimRight(said, ". ")
	if said == "" {
		said = err.Error()
	}
	sysctl := func(path string) string {
		b, err := m.ReadFile(path)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	const why = "srt needs unprivileged user namespaces, and "
	switch {
	case sysctl("/proc/sys/kernel/apparmor_restrict_unprivileged_userns") == "1":
		return Report{Case: NoUserNamespaces,
			Problem: why + "AppArmor blocks them here (kernel.apparmor_restrict_unprivileged_userns=1, the default on Ubuntu 24.04 and later).",
			Fix:     "an administrator can allow them with `sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0` (club won't change it)."}
	case sysctl("/proc/sys/user/max_user_namespaces") == "0":
		return Report{Case: NoUserNamespaces,
			Problem: why + "this machine allows none (user.max_user_namespaces=0).",
			Fix:     "an administrator can allow them with `sudo sysctl -w user.max_user_namespaces=15000` (club won't change it)."}
	case sysctl("/proc/sys/kernel/unprivileged_userns_clone") == "0":
		return Report{Case: NoUserNamespaces,
			Problem: why + "this kernel turns them off (kernel.unprivileged_userns_clone=0).",
			Fix:     "an administrator can allow them with `sudo sysctl -w kernel.unprivileged_userns_clone=1` (club won't change it)."}
	}
	return Report{Case: NoUserNamespaces,
		Problem: why + "this machine refused one (bwrap said: " + said + ").",
		Fix:     "inside a container, its seccomp or AppArmor profile is the usual cause: run club outside the container, or give it a profile that allows user namespaces."}
}

func join(items []string) string {
	switch len(items) {
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func them(items []string) string {
	if len(items) == 1 {
		return "it"
	}
	return "them"
}

package sandbox_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

func TestWhetherClubInstallsSrt(t *testing.T) {
	cases := []struct {
		name        string
		env, flag   string
		remembered  sandbox.Choice
		interactive bool
		want        sandbox.Decision
	}{
		{"interactive, never asked: ask", "", "", sandbox.NoChoice, true, sandbox.Ask},
		{"scripted, never asked: skip", "", "", sandbox.NoChoice, false, sandbox.Skip},
		{"scripted with CLUB_SANDBOX=install", "install", "", sandbox.NoChoice, false, sandbox.InstallNow},
		{"scripted with --sandbox install", "", "install", sandbox.NoChoice, false, sandbox.InstallNow},
		{"scripted, said yes before on this machine", "", "", sandbox.ChoseInstall, false, sandbox.InstallNow},
		{"interactive, said no before on this machine", "", "", sandbox.ChoseOff, true, sandbox.Skip},
		{"--sandbox off beats a remembered yes", "", "off", sandbox.ChoseInstall, true, sandbox.Skip},
		{"CLUB_SANDBOX=off beats everything", "off", "install", sandbox.ChoseInstall, true, sandbox.Skip},
		{"CLUB_SANDBOX=OFF in capitals too", "OFF", "", sandbox.NoChoice, true, sandbox.Skip},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sandbox.Decide(c.env, c.flag, c.remembered, c.interactive); got != c.want {
				t.Fatalf("Decide(env=%q, flag=%q, remembered=%q, interactive=%v) = %v, want %v",
					c.env, c.flag, c.remembered, c.interactive, got, c.want)
			}
		})
	}
}

func TestTheChoiceIsRememberedPerMachine(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if got := sandbox.Remembered(a); got != sandbox.NoChoice {
		t.Fatalf("a fresh machine remembers %q", got)
	}
	if err := sandbox.Remember(a, sandbox.ChoseInstall); err != nil {
		t.Fatal(err)
	}
	if got := sandbox.Remembered(a); got != sandbox.ChoseInstall {
		t.Fatalf("remembered %q, want install", got)
	}
	if got := sandbox.Remembered(b); got != sandbox.NoChoice {
		t.Fatalf("another CLUB_HOME picked up the choice: %q", got)
	}
	if err := sandbox.Remember(a, sandbox.ChoseOff); err != nil {
		t.Fatal(err)
	}
	if got := sandbox.Remembered(a); got != sandbox.ChoseOff {
		t.Fatalf("remembered %q, want off", got)
	}
}

func TestOnlyLinuxAndMacOSWithNodeAreOfferedTheInstall(t *testing.T) {
	ok := linuxThatCanSandbox()
	if offer, r := sandbox.Offer(context.Background(), ok.machine()); !offer {
		t.Fatalf("Linux with Node 22.12 should be offered the install: %+v", r)
	}
	mac := linuxThatCanSandbox()
	mac.goos = "darwin"
	if offer, r := sandbox.Offer(context.Background(), mac.machine()); !offer {
		t.Fatalf("macOS with Node 22.12 should be offered the install: %+v", r)
	}
	for name, set := range map[string]func(*fakeMachine){
		"windows":        func(f *fakeMachine) { f.goos = "windows" },
		"freebsd":        func(f *fakeMachine) { f.goos = "freebsd" },
		"macOS, no node": func(f *fakeMachine) { f.goos = "darwin"; f.missing["node"] = true },
		"off":            func(f *fakeMachine) { f.env["CLUB_SANDBOX"] = "off" },
		"no node":        func(f *fakeMachine) { f.missing["node"] = true },
		"old node":       func(f *fakeMachine) { f.node = "v20.1.0\n" },
	} {
		t.Run(name, func(t *testing.T) {
			f := linuxThatCanSandbox()
			set(f)
			offer, r := sandbox.Offer(context.Background(), f.machine())
			if offer {
				t.Fatalf("%s should never be offered the install", name)
			}
			if r.Case == sandbox.Sandboxed || r.Problem == "" {
				t.Fatalf("%s: want the reason it isn't offered, got %+v", name, r)
			}
		})
	}
}

func TestTheBackstopInstallsOnlyWhereTheMachineSaidYes(t *testing.T) {
	newFakeSrt(t, "exit 0")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CLUB_SANDBOX", "")

	never := t.TempDir()
	if installed, _ := sandbox.Backstop(context.Background(), never, "linux"); installed {
		t.Fatal("the backstop installed on a machine that was never asked")
	}
	if _, err := os.Stat(sandbox.ToolDir(never)); !os.IsNotExist(err) {
		t.Fatalf("the backstop wrote %s on a machine that was never asked", sandbox.ToolDir(never))
	}

	yes := t.TempDir()
	if err := sandbox.Remember(yes, sandbox.ChoseInstall); err != nil {
		t.Fatal(err)
	}
	if installed, err := sandbox.Backstop(context.Background(), yes, "linux"); !installed || err != nil {
		t.Fatalf("the backstop on a machine that said yes: installed=%v err=%v", installed, err)
	}
	if err := sandbox.Verify(yes); err != nil {
		t.Fatalf("after the backstop: %v", err)
	}

	mac := t.TempDir()
	if err := sandbox.Remember(mac, sandbox.ChoseInstall); err != nil {
		t.Fatal(err)
	}
	if installed, err := sandbox.Backstop(context.Background(), mac, "darwin"); !installed || err != nil {
		t.Fatalf("the backstop on a Mac that said yes: installed=%v err=%v", installed, err)
	}

	other := t.TempDir()
	if err := sandbox.Remember(other, sandbox.ChoseInstall); err != nil {
		t.Fatal(err)
	}
	if installed, _ := sandbox.Backstop(context.Background(), other, "freebsd"); installed {
		t.Fatal("the backstop installed srt on an OS where the conductor doesn't use it")
	}

	off := t.TempDir()
	if err := sandbox.Remember(off, sandbox.ChoseInstall); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLUB_SANDBOX", "off")
	if installed, _ := sandbox.Backstop(context.Background(), off, "linux"); installed {
		t.Fatal("the backstop installed with CLUB_SANDBOX=off")
	}
	if _, err := os.Stat(filepath.Join(off, "tools", "srt", sandbox.SrtVersion)); !os.IsNotExist(err) {
		t.Fatal("CLUB_SANDBOX=off still wrote club's tools folder")
	}
}

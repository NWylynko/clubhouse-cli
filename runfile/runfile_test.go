package runfile_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/runfile"
)

func TestRunCommandsRoundTripThroughCanonical(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	h, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), "runf01")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)

	id := sbGit.SessionIdentity("host", "runf01")
	if err := runfile.Commit(ctx, h, id, []string{"pnpm", "install"}, []string{"pnpm", "run", "dev"}); err != nil {
		t.Fatal(err)
	}

	clone := filepath.Join(t.TempDir(), "clone")
	if err := sbGit.Run(ctx, "", "clone", "--branch", "main", h.Bare, clone); err != nil {
		t.Fatal(err)
	}
	f := runfile.Read(clone)
	if strings.Join(f.Install, " ") != "pnpm install" || strings.Join(f.Dev, " ") != "pnpm run dev" {
		t.Fatalf("run file did not survive canonical: %+v", f)
	}
}

func TestCommitWithNoCommandsWritesNothing(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	h, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), "runf02")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	before, _ := sbGit.Output(ctx, h.Bare, "rev-parse", "refs/heads/main")

	if err := runfile.Commit(ctx, h, sbGit.SessionIdentity("host", "runf02"), nil, nil); err != nil {
		t.Fatal(err)
	}
	after, _ := sbGit.Output(ctx, h.Bare, "rev-parse", "refs/heads/main")
	if before != after {
		t.Fatalf("main moved for an empty run file (%s → %s)", before, after)
	}
}

func TestResolvePrefersFlagThenFileThenDetection(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".club"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".club", "run.json"),
		[]byte(`{"install":"pnpm install","dev":"pnpm run dev"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f := runfile.Read(dir)

	flag := runfile.Resolve([]string{"make", "dev"}, f.Dev, func() []string { return []string{"npm", "run", "dev"} })
	if strings.Join(flag, " ") != "make dev" {
		t.Fatalf("flag did not win: %v", flag)
	}
	file := runfile.Resolve(nil, f.Dev, func() []string { return []string{"npm", "run", "dev"} })
	if strings.Join(file, " ") != "pnpm run dev" {
		t.Fatalf("committed file did not beat detection: %v", file)
	}
	detected := runfile.Resolve(nil, nil, func() []string { return []string{"npm", "run", "dev"} })
	if strings.Join(detected, " ") != "npm run dev" {
		t.Fatalf("detection did not run last: %v", detected)
	}
}

func TestReadMissingFileIsEmpty(t *testing.T) {
	f := runfile.Read(t.TempDir())
	if len(f.Install) != 0 || len(f.Dev) != 0 {
		t.Fatalf("invented commands: %+v", f)
	}
}

func TestShellSyntaxInRunJSONIsRunBySh(t *testing.T) {
	gittest.RequireBin(t)
	const install = `python3 -m venv --without-pip .venv && (.venv/bin/python -m pip --version >/dev/null 2>&1 || curl -fsSL https://bootstrap.pypa.io/get-pip.py | .venv/bin/python -) && .venv/bin/python -m pip install -r requirements.txt`
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".club"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"install": ` + strconv.Quote(install) + `, "dev": "npm run dev"}`
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(runfile.Path)), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	f := runfile.Read(dir)
	if want := []string{"sh", "-c", install}; strings.Join(f.Install, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("install = %q, want %q", f.Install, want)
	}
	if strings.Join(f.Dev, "\x00") != "npm\x00run\x00dev" {
		t.Fatalf("dev = %q", f.Dev)
	}

	ctx := context.Background()
	h, err := canonical.Create(ctx, filepath.Join(t.TempDir(), "canonical"), "runf09")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	if err := runfile.Commit(ctx, h, sbGit.SessionIdentity("host", "runf09"), f.Install, f.Dev); err != nil {
		t.Fatal(err)
	}
	back := runfile.ReadFromMain(ctx, h)
	if got := devserver.CommandText(back.Install); got != install {
		t.Fatalf("committed install = %q, want the original line %q", got, install)
	}
}

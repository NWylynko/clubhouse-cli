package projectfs_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/projectfs"
)

type world struct {
	project, outside, secret string
}

func newWorld(t *testing.T) world {
	t.Helper()
	w := world{project: filepath.Join(t.TempDir(), "project"), outside: t.TempDir()}
	w.secret = filepath.Join(w.outside, "secret.txt")
	for _, d := range []string{w.project, filepath.Join(w.project, ".git"), filepath.Join(w.project, "src")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		w.secret: "outside\n",
		filepath.Join(w.project, ".git", "config"): "[core]\n",
		filepath.Join(w.project, "src", "app.txt"): "app\n",
		filepath.Join(w.project, "README.md"):      "readme\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func (w world) link(t *testing.T, target, rel string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(w.project, rel)); err != nil {
		t.Fatal(err)
	}
}

func wantRefused(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, projectfs.ErrRefused) {
		t.Fatalf("want a refusal, got %v", err)
	}
}

func unchanged(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatalf("%s changed: %q", path, b)
	}
}

func TestOrdinaryFilesReadAndWrite(t *testing.T) {
	w := newWorld(t)
	if err := projectfs.WriteFile(w.project, "new/dir/file.txt", []byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	unchanged(t, filepath.Join(w.project, "new", "dir", "file.txt"), "hi\n")
	if err := projectfs.WriteFile(w.project, "src/app.txt", []byte("app2\n")); err != nil {
		t.Fatal(err)
	}
	b, err := projectfs.ReadFile(w.project, "src/app.txt")
	if err != nil || string(b) != "app2\n" {
		t.Fatalf("read back %q, %v", b, err)
	}
	if _, err := projectfs.ReadFile(w.project, "missing.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing file must read as not-exist, got %v", err)
	}
	if err := projectfs.Remove(w.project, "new/dir/file.txt"); err != nil {
		t.Fatal(err)
	}
}

func TestPathsOutsideTheProjectAreRefused(t *testing.T) {
	w := newWorld(t)
	for _, rel := range []string{"../secret.txt", "src/../../secret.txt", w.secret, "", "."} {
		wantRefused(t, projectfs.WriteFile(w.project, rel, []byte("x")))
		_, err := projectfs.ReadFile(w.project, rel)
		wantRefused(t, err)
	}
	unchanged(t, w.secret, "outside\n")
}

func TestGitDataIsRefused(t *testing.T) {
	w := newWorld(t)
	for _, rel := range []string{".git/config", ".GIT/config", "sub/.git/config", ".git"} {
		wantRefused(t, projectfs.WriteFile(w.project, rel, []byte("x")))
		_, err := projectfs.ReadFile(w.project, rel)
		wantRefused(t, err)
	}
	unchanged(t, filepath.Join(w.project, ".git", "config"), "[core]\n")
}

func TestLinksThatLeaveTheProjectOrReachGitAreRefused(t *testing.T) {
	w := newWorld(t)
	w.link(t, w.secret, "linked.txt")
	w.link(t, w.outside, "linkdir")
	w.link(t, ".git", "gitlink")
	w.link(t, ".git/config", "src/config")
	w.link(t, ".git/hooks/pre-commit", "dangling")
	w.link(t, filepath.Join(w.project, ".git"), "absgitlink")
	w.link(t, filepath.Join(w.project, ".git", "config"), "src/absconfig")
	w.link(t, filepath.Join(w.project, "missing", "file.md"), "absdangling")
	if err := os.Remove(filepath.Join(w.project, "README.md")); err != nil {
		t.Fatal(err)
	}
	w.link(t, w.secret, "README.md")

	for _, rel := range []string{"linked.txt", "linkdir/secret.txt", "linkdir/new.txt", "gitlink/config", "src/config", "dangling", "README.md",
		"absgitlink/config", "src/absconfig", "absdangling"} {
		_, err := projectfs.ReadFile(w.project, rel)
		wantRefused(t, err)
		wantRefused(t, projectfs.WriteFile(w.project, rel, []byte("x")))
		wantRefused(t, projectfs.Check(w.project, rel))
	}
	unchanged(t, w.secret, "outside\n")
	unchanged(t, filepath.Join(w.project, ".git", "config"), "[core]\n")
	for _, p := range []string{filepath.Join(w.outside, "new.txt"), filepath.Join(w.project, ".git", "hooks")} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a write through a link landed at %s: %v", p, err)
		}
	}
}

func TestLinksInsideTheProjectStillWork(t *testing.T) {
	w := newWorld(t)
	w.link(t, "README.md", "CLAUDE.md")
	w.link(t, "src", "code")
	b, err := projectfs.ReadFile(w.project, "CLAUDE.md")
	if err != nil || string(b) != "readme\n" {
		t.Fatalf("read through an in-project link: %q, %v", b, err)
	}
	if err := projectfs.WriteFile(w.project, "code/new.txt", []byte("new\n")); err != nil {
		t.Fatal(err)
	}
	unchanged(t, filepath.Join(w.project, "src", "new.txt"), "new\n")
}

func TestAbsoluteLinksInsideTheProjectWork(t *testing.T) {
	w := newWorld(t)
	w.link(t, filepath.Join(w.project, "README.md"), "CLAUDE.md")
	w.link(t, filepath.Join(w.project, "src"), "code")
	b, err := projectfs.ReadFile(w.project, "CLAUDE.md")
	if err != nil || string(b) != "readme\n" {
		t.Fatalf("read through an absolute in-project link: %q, %v", b, err)
	}
	if err := projectfs.WriteFile(w.project, "CLAUDE.md", []byte("written\n")); err != nil {
		t.Fatal(err)
	}
	unchanged(t, filepath.Join(w.project, "README.md"), "written\n")
	if st, err := os.Lstat(filepath.Join(w.project, "CLAUDE.md")); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the write replaced the link: %v", err)
	}
	if b, err := projectfs.ReadFile(w.project, "code/app.txt"); err != nil || string(b) != "app\n" {
		t.Fatalf("read through an absolute folder link: %q, %v", b, err)
	}
	if err := projectfs.WriteFile(w.project, "code/new.txt", []byte("new\n")); err != nil {
		t.Fatal(err)
	}
	unchanged(t, filepath.Join(w.project, "src", "new.txt"), "new\n")
	if err := projectfs.Check(w.project, "CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
}

func TestRemovingALinkRemovesOnlyTheLink(t *testing.T) {
	w := newWorld(t)
	w.link(t, filepath.Join(w.project, "README.md"), "CLAUDE.md")
	w.link(t, "README.md", "AGENTS.md")
	for _, rel := range []string{"CLAUDE.md", "AGENTS.md"} {
		if err := projectfs.Remove(w.project, rel); err != nil {
			t.Fatalf("remove %s: %v", rel, err)
		}
		if _, err := os.Lstat(filepath.Join(w.project, rel)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the link %s is still there: %v", rel, err)
		}
	}
	unchanged(t, filepath.Join(w.project, "README.md"), "readme\n")
	w.link(t, filepath.Join(w.project, "src"), "code")
	if err := projectfs.Remove(w.project, "code/app.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(w.project, "src", "app.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file under an absolute folder link was not removed: %v", err)
	}
}

func TestAFolderIsNotReadAsAFile(t *testing.T) {
	w := newWorld(t)
	_, err := projectfs.ReadFile(w.project, "src")
	wantRefused(t, err)
}

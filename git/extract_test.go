package git_test

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"

	"github.com/nwylynko/clubhouse-cli/git"
)

func buildArchive(t *testing.T, entries ...*tar.Header) []byte {
	t.Helper()
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	if err := tw.WriteHeader(&tar.Header{Name: "git-minimal/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	for _, h := range entries {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	xw, err := xz.NewWriter(&out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := xw.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := xw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestExtractRefusesASymlinkThatEscapes(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "git")
	archive := buildArchive(t,
		&tar.Header{Name: "git-minimal/bin/", Typeflag: tar.TypeDir, Mode: 0o755},
		&tar.Header{Name: "git-minimal/bin/escape", Typeflag: tar.TypeSymlink, Linkname: "../../../../etc/passwd", Mode: 0o777},
	)
	err := git.ExtractArchive(archive, dest)
	if err == nil {
		t.Fatal("an archive with a symlink pointing outside dest extracted cleanly")
	}
	if !strings.Contains(err.Error(), "escape") {
		t.Fatalf("refusal should name the offending entry; got %v", err)
	}
	if _, statErr := os.Lstat(filepath.Join(dest, "bin", "escape")); statErr == nil {
		t.Fatal("the escaping symlink was created before the refusal")
	}
	if _, statErr := os.Stat(filepath.Join(dest, ".clubhouse-git-ok")); statErr == nil {
		t.Fatal("a refused extraction must not leave the ok-marker behind")
	}
}

func TestExtractKeepsRelativeSymlinksInsideDest(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "git")
	archive := buildArchive(t,
		&tar.Header{Name: "git-minimal/bin/", Typeflag: tar.TypeDir, Mode: 0o755},
		&tar.Header{Name: "git-minimal/bin/git", Typeflag: tar.TypeReg, Mode: 0o755, Size: 0},
		&tar.Header{Name: "git-minimal/libexec/git-core/", Typeflag: tar.TypeDir, Mode: 0o755},
		&tar.Header{Name: "git-minimal/libexec/git-core/git-upload-pack", Typeflag: tar.TypeSymlink, Linkname: "../../bin/git", Mode: 0o777},
	)
	if err := git.ExtractArchive(archive, dest); err != nil {
		t.Fatalf("a legitimate in-tree symlink was refused: %v", err)
	}
	target, err := os.Readlink(filepath.Join(dest, "libexec", "git-core", "git-upload-pack"))
	if err != nil {
		t.Fatalf("symlink missing after extract: %v", err)
	}
	if target != "../../bin/git" {
		t.Fatalf("symlink target rewritten: %q", target)
	}
}

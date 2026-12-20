package testhome

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	Main(m)
}

func TestEveryTestPackageRunsUnderATempClubHome(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	self, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}

	guarded := map[string]bool{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "dist", "bundled", "node_modules", "testdata":
				return fs.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil && path != root {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		dir := filepath.Dir(path)
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		guarded[dir] = guarded[dir] || dir == self || (strings.Contains(string(src), "testhome.Main(m)") || strings.Contains(string(src), "testhome.Run(m)"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var missing []string
	for dir, ok := range guarded {
		if !ok {
			rel, _ := filepath.Rel(root, dir)
			missing = append(missing, "  "+rel)
		}
	}
	if len(missing) == 0 {
		return
	}
	sort.Strings(missing)
	t.Fatalf("these test packages don't run under testhome.Main:\n%s\n\n"+
		"Without it a test that touches session state writes into the real ~/.club. Add to the package:\n\n"+
		"\tfunc TestMain(m *testing.M) {\n\t\ttesthome.Main(m)\n\t}\n\n"+
		"or, if it already has a TestMain, replace its m.Run() with testhome.Run(m).",
		strings.Join(missing, "\n"))
}

func TestMainPointsCLUB_HOMEAwayFromTheRealHome(t *testing.T) {
	home := os.Getenv("CLUB_HOME")
	if home == "" || filepath.Join(home, "sessions") == RealSessionsDir() {
		t.Fatalf("CLUB_HOME = %q; testhome.Main should have pointed it at a temp dir, not the real home", home)
	}
}

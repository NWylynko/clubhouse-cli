package nextversion_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/internal/nextversion"
	"github.com/nwylynko/clubhouse-cli/internal/releasenotes"
)

const header = "# CHANGELOG\n\nHeader.\n\n## v0.1.0\n\n- The first tag.\n"

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	tree := t.TempDir()
	for name, body := range files {
		path := filepath.Join(tree, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return tree
}

func consume(t *testing.T, tree string) (nextversion.ConsumeResult, string) {
	t.Helper()
	result, err := nextversion.ConsumeLedger(tree, loadTree(t, tree, "v0.1.0"))
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(tree, nextversion.ChangelogPath))
	if err != nil {
		t.Fatal(err)
	}
	return result, string(got)
}

func TestConsumingNotesWritesNewImprovedFixedAndDeletesThem(t *testing.T) {
	tree := writeTree(t, map[string]string{
		"CHANGELOG.md":          header,
		".changes/README.md":    "format",
		".changes/b-fix.md":     "type: fixed\n\n`club pull` works in a shared folder.\n",
		".changes/a-resume.md":  "type: new\n\n`club resume <pin>` brings a session back.\n",
		".changes/c-install.md": "type: improved\n\nClearer install steps.\n",
		".changes/d-another.md": "type: new\n\nA second new thing.\n",
	})
	result, got := consume(t, tree)

	want := "# CHANGELOG\n\nHeader.\n\n## v0.2.0\n\n" +
		"### New\n\n- `club resume <pin>` brings a session back.\n- A second new thing.\n\n" +
		"### Improved\n\n- Clearer install steps.\n\n" +
		"### Fixed\n\n- `club pull` works in a shared folder.\n\n" +
		"## v0.1.0\n\n- The first tag.\n"
	if got != want {
		t.Fatalf("CHANGELOG.md came back as:\n%s\nwant:\n%s", got, want)
	}
	if len(result.Removed) != 4 {
		t.Fatalf("removed %v, want the four notes", result.Removed)
	}
	left, err := releasenotes.LoadPending(tree)
	if err != nil || len(left) != 0 {
		t.Fatalf("notes left after consuming: %v (%v)", left, err)
	}
}

func TestAReleaseWithNoNotesSaysItIsMaintenance(t *testing.T) {
	tree := writeTree(t, map[string]string{"CHANGELOG.md": header})
	result, got := consume(t, tree)

	if !result.Appended {
		t.Fatal("a release with nothing pending wrote no section")
	}
	want := "# CHANGELOG\n\nHeader.\n\n## v0.1.1\n\nMaintenance release: nothing you'll notice changed.\n\n## v0.1.0\n\n- The first tag.\n"
	if got != want {
		t.Fatalf("CHANGELOG.md came back as:\n%s\nwant:\n%s", got, want)
	}

	again, after := consume(t, tree)
	if again.Appended || after != got {
		t.Fatalf("a second consume wrote the section again:\n%s", after)
	}
}

func TestConsumingAgainBeforeTaggingWritesNothing(t *testing.T) {
	tree := writeTree(t, map[string]string{
		"CHANGELOG.md":            header,
		".changes/resume.md":      "type: new\n\nA new thing.\n",
		".wire-changes/revive.md": "class: additive\n\nAn old client keeps working.\n",
	})
	first, got := consume(t, tree)
	if first.Version != "v0.2.0" {
		t.Fatalf("first consume wrote %s, want v0.2.0", first.Version)
	}
	second, after := consume(t, tree)
	if second.Appended || after != got {
		t.Fatalf("consuming again with v0.2.0 untagged wrote a %s section:\n%s", second.Version, after)
	}
	if second.Version != "v0.2.0" {
		t.Fatalf("the second consume reports %q, want the untagged v0.2.0", second.Version)
	}
}

func TestNotesGoAboveTheWireSectionWhichKeepsItsExactLines(t *testing.T) {
	tree := writeTree(t, map[string]string{
		"CHANGELOG.md":                  header,
		".changes/resume.md":            "type: new\n\n`club resume <pin>` brings a session back.\n",
		".wire-changes/drop-overlay.md": "class: breaking\nfloor: v0.1.0\n\nAn old client is refused: no overlayAddr.\n",
		".wire-changes/revive.md":       "class: additive\n\nAn old client keeps working: a claim may carry revive.\n",
	})
	_, got := consume(t, tree)

	want := "## v0.2.0\n\n" +
		"### New\n\n- `club resume <pin>` brings a session back.\n\n" +
		"### Breaking — an already-installed client stops working\n\n- floor v0.1.0 — An old client is refused: no overlayAddr.\n\n" +
		"### Additive — an already-installed client is unaffected\n\n- An old client keeps working: a claim may carry revive.\n\n" +
		"## v0.1.0\n"
	if !strings.Contains(got, want) {
		t.Fatalf("CHANGELOG.md came back as:\n%s\nwant it to contain:\n%s", got, want)
	}
	if strings.Contains(got, "Maintenance release") {
		t.Fatal("a release with a note still says nothing you'll notice changed")
	}
}

func TestAWireOnlyReleaseIsStillMaintenanceForUsers(t *testing.T) {
	tree := writeTree(t, map[string]string{
		"CHANGELOG.md":            header,
		".wire-changes/revive.md": "class: additive\n\nAn old client keeps working: a claim may carry revive.\n",
	})
	_, got := consume(t, tree)

	want := "## v0.2.0\n\nMaintenance release: nothing you'll notice changed.\n\n" +
		"### Additive — an already-installed client is unaffected\n\n- An old client keeps working: a claim may carry revive.\n"
	if !strings.Contains(got, want) {
		t.Fatalf("CHANGELOG.md came back as:\n%s\nwant it to contain:\n%s", got, want)
	}
}

const twoReleases = `# CHANGELOG

Header.

## v1.17.0

### New

- ` + "`club resume <pin>`" + ` brings a session back.

### Fixed

- ` + "`club pull`" + ` works in a shared folder.

### Additive — an already-installed client is unaffected

- An old client keeps working: a claim may carry revive.

## v1.16.3

Maintenance release: nothing you'll notice changed.
`

func TestTheReleaseBodyIsTheNotesWithoutTheWireSentences(t *testing.T) {
	got, err := nextversion.ReleaseBody(twoReleases, "v1.17.0", "v1.16.3")
	if err != nil {
		t.Fatal(err)
	}
	want := "## New\n\n- `club resume <pin>` brings a session back.\n\n" +
		"## Fixed\n\n- `club pull` works in a shared folder.\n\n" +
		nextversion.InstallLine + "\n\n" +
		"Every change: [v1.16.3...v1.17.0](https://github.com/NWylynko/clubhouse-cli/compare/v1.16.3...v1.17.0)\n"
	if got != want {
		t.Fatalf("release body:\n%s\nwant:\n%s", got, want)
	}
}

func TestAMaintenanceReleaseBodySaysSo(t *testing.T) {
	got, err := nextversion.ReleaseBody(twoReleases, "v1.16.3", "")
	if err != nil {
		t.Fatal(err)
	}
	want := nextversion.MaintenanceSentence + "\n\n" + nextversion.InstallLine + "\n"
	if got != want {
		t.Fatalf("release body:\n%s\nwant:\n%s", got, want)
	}
}

func TestATagWithNoChangelogSectionHasNoReleaseBody(t *testing.T) {
	_, err := nextversion.ReleaseBody(twoReleases, "v1.18.0", "v1.17.0")
	if err == nil {
		t.Fatal("a tag CHANGELOG.md never mentions got a release body")
	}
	if !strings.Contains(err.Error(), "make next-version-consume") {
		t.Errorf("the error does not say how to fix it:\n%v", err)
	}
}

func TestAMalformedNoteStopsTheRelease(t *testing.T) {
	tree := writeTree(t, map[string]string{".changes/bad.md": "type: feature\n\nSomething.\n"})
	if _, err := nextversion.LoadRelease(t.Context(), tree, "v0.1.0"); err == nil || !strings.Contains(err.Error(), ".changes/bad.md") {
		t.Fatalf("a note with type: feature loaded, or the error does not name it: %v", err)
	}
}

func TestTheRealNotesParse(t *testing.T) {
	if _, err := releasenotes.LoadPending(repoRoot); err != nil {
		t.Fatalf("this repo's .changes/ does not parse, so `make next-version` would fail on it:\n\n%v", err)
	}
}

package nextversion_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/nextversion"
	"github.com/nwylynko/clubhouse-cli/internal/releasenotes"
	"github.com/nwylynko/clubhouse-cli/internal/wirechanges"
)

const repoRoot = "../.."

func TestAFixtureLedgerDerivesThePinnedVersionAndPageByteForByte(t *testing.T) {
	rel := loadFixture(t, "ledger-mixed", "v0.1.0")

	if rel.Next != "v0.2.0" {
		t.Fatalf("derived %q from a ledger holding a breaking entry and a New note, want v0.2.0", rel.Next)
	}
	var out bytes.Buffer
	if err := nextversion.RenderNextVersion(&out, rel); err != nil {
		t.Fatalf("render: %v", err)
	}
	assertGolden(t, "mixed-print.txt", out.String())
}

func TestAnEmptyLedgerDerivesAPatchAndSaysWhy(t *testing.T) {
	rel := loadFixture(t, "ledger-empty", "v0.1.0")

	if len(rel.Entries) != 0 {
		t.Fatalf("the empty fixture loaded %d entries — its README is not an entry", len(rel.Entries))
	}
	if rel.Next != "v0.1.1" {
		t.Fatalf("derived %q from an empty ledger, want v0.1.1", rel.Next)
	}
	var out bytes.Buffer
	if err := nextversion.RenderNextVersion(&out, rel); err != nil {
		t.Fatalf("render: %v", err)
	}
	assertGolden(t, "empty-print.txt", out.String())
}

func TestTheSequenceTagsTheTestedCommitAndPushesOnlyTheTag(t *testing.T) {
	var out bytes.Buffer
	if err := nextversion.RenderNextVersion(&out, loadFixture(t, "ledger-mixed", "v0.1.0")); err != nil {
		t.Fatalf("render: %v", err)
	}
	_, rest, ok := strings.Cut(out.String(), "## The sequence\n")
	if !ok {
		t.Fatalf("the page has no sequence:\n%s", out.String())
	}
	for _, forbidden := range []string{"--follow-tags", "--tags", "push origin main", "squash-merge", "<merge-commit>"} {
		if strings.Contains(rest, forbidden) {
			t.Errorf("the sequence says %q: it must push only the tag, and the tag goes on the tested commit", forbidden)
		}
	}
	for _, step := range []string{
		"make next-version-consume",
		"git commit -m \"release v0.2.0\"",
		"full suite on exactly that commit",
		"Release note: none",
		"git push origin <tested-commit>:refs/heads/release/v0.2.0\n",
		"gh pr merge release/v0.2.0 --merge --match-head-commit <tested-commit>\n",
		"manager bot's go-ahead",
		"git merge-base --is-ancestor <tested-commit> origin/main",
		"git tag -a v0.2.0 -m \"v0.2.0\" <tested-commit>\n",
		"git push origin v0.2.0\n",
	} {
		_, after, ok := strings.Cut(rest, step)
		if !ok {
			t.Fatalf("the sequence has no %q after the step before it:\n%s", step, out.String())
		}
		rest = after
	}
}

func TestTheWireAloneBumpsTheMinorOrThePatchAndNeverTheMajor(t *testing.T) {
	breaking := wirechanges.Entry{File: ".wire-changes/b.md", Slug: "b", Class: wirechanges.ClassBreaking, Floor: "v1.4.0", Sentence: "An old client is refused."}
	additive := wirechanges.Entry{File: ".wire-changes/a.md", Slug: "a", Class: wirechanges.ClassAdditive, Sentence: "An old client keeps working."}
	patch := wirechanges.Entry{File: ".wire-changes/p.md", Slug: "p", Class: wirechanges.ClassPatch, Sentence: "An old client sees no difference."}

	for _, tc := range []struct {
		name    string
		lastTag string
		entries []wirechanges.Entry
		want    string
	}{
		{"empty ledger is a patch", "v0.1.0", nil, "v0.1.1"},
		{"patch only", "v0.1.0", []wirechanges.Entry{patch, patch}, "v0.1.1"},
		{"additive beats patch", "v0.1.0", []wirechanges.Entry{patch, additive}, "v0.2.0"},
		{"breaking is a minor too", "v0.1.0", []wirechanges.Entry{patch, additive, breaking}, "v0.2.0"},
		{"a minor resets the patch", "v0.4.7", []wirechanges.Entry{additive}, "v0.5.0"},
		{"breaking resets the patch", "v0.4.7", []wirechanges.Entry{breaking}, "v0.5.0"},
		{"past 1.0 breaking leaves the major alone", "v1.9.9", []wirechanges.Entry{breaking}, "v1.10.0"},
		{"a marketing jump is just the last tag", "v3.0.0", []wirechanges.Entry{additive}, "v3.1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := nextversion.DeriveNextVersion(tc.lastTag, nextversion.DecideBump(nil, tc.entries))
			if err != nil {
				t.Fatalf("derive: %v", err)
			}
			if got != tc.want {
				t.Fatalf("derived %q from %s, want %q", got, tc.lastTag, tc.want)
			}
		})
	}
}

func TestAnUnbumpableLastTagFailsNamingTheTag(t *testing.T) {
	for _, tc := range []struct{ name, lastTag string }{
		{"no tag at all", ""},
		{"not a semver", "release-3"},
		{"two components", "v1.4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := nextversion.DeriveNextVersion(tc.lastTag, nextversion.Bump{})
			if err == nil {
				t.Fatalf("%q derived a version — a tag the tool cannot read has to stop it", tc.lastTag)
			}
			if !strings.Contains(err.Error(), "vX.Y.Z") {
				t.Errorf("the error does not say what a tag looks like:\n%v", err)
			}
			if tc.lastTag != "" && !strings.Contains(err.Error(), tc.lastTag) {
				t.Errorf("the error does not name the tag %q:\n%v", tc.lastTag, err)
			}
		})
	}
}

func TestConsumingEmptiesTheLedgerAndAppendsTheSentencesVerbatim(t *testing.T) {
	tree := copyFixture(t, "ledger-mixed")
	rel := loadTree(t, tree, "v0.1.0")

	result, err := nextversion.ConsumeLedger(tree, rel)
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if len(result.Removed) != 6 {
		t.Fatalf("consumed %d files, want 3 wire entries and 3 notes: %v", len(result.Removed), result.Removed)
	}
	if !result.Appended {
		t.Fatalf("consume reported nothing appended with three entries pending")
	}

	got, err := os.ReadFile(filepath.Join(tree, nextversion.ChangelogPath))
	if err != nil {
		t.Fatalf("CHANGELOG.md: %v", err)
	}
	assertGolden(t, "mixed-changelog-after.md", string(got))

	left, err := wirechanges.LoadPending(tree)
	if err != nil {
		t.Fatalf("ledger after consumption: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("%d entries survived consumption: %v", len(left), left)
	}
	if _, err := os.Stat(filepath.Join(tree, wirechanges.Dir, "README.md")); err != nil {
		t.Fatalf("consumption deleted the ledger's README: %v", err)
	}
	notes, err := releasenotes.LoadPending(tree)
	if err != nil {
		t.Fatalf("notes after consumption: %v", err)
	}
	if len(notes) != 0 {
		t.Fatalf("%d notes survived consumption: %v", len(notes), notes)
	}
	if _, err := os.Stat(filepath.Join(tree, releasenotes.Dir, "README.md")); err != nil {
		t.Fatalf("consumption deleted the notes' README: %v", err)
	}

	again := loadTree(t, tree, "v0.1.0")
	result, err = nextversion.ConsumeLedger(tree, again)
	if err != nil {
		t.Fatalf("second consume: %v", err)
	}
	if result.Appended || len(result.Removed) != 0 {
		t.Fatalf("a second consume wrote something: %+v", result)
	}
	after, err := os.ReadFile(filepath.Join(tree, nextversion.ChangelogPath))
	if err != nil {
		t.Fatalf("CHANGELOG.md: %v", err)
	}
	if string(after) != string(got) {
		t.Fatalf("a second consume changed CHANGELOG.md:\n%s", string(after))
	}
}

func TestConsumingIntoAHeaderlessChangelogPutsTheReleaseOnTop(t *testing.T) {
	tree := copyFixture(t, "ledger-additive-only")
	if err := os.WriteFile(filepath.Join(tree, nextversion.ChangelogPath), []byte("## v0.1.0\n\n- The first tag.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rel := loadTree(t, tree, "v0.1.0")
	if _, err := nextversion.ConsumeLedger(tree, rel); err != nil {
		t.Fatalf("consume: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(tree, nextversion.ChangelogPath))
	if err != nil {
		t.Fatal(err)
	}
	want := nextversion.ChangelogBlock("v0.2.0", rel.Notes, rel.Entries) + "\n## v0.1.0\n\n- The first tag.\n"
	if string(got) != want {
		t.Fatalf("headerless CHANGELOG came back as:\n%q\n\nwant:\n%q", string(got), want)
	}
}

func TestPrintModeWritesNothing(t *testing.T) {
	tree := copyFixture(t, "ledger-mixed")
	before := snapshotTree(t, tree)

	rel := loadTree(t, tree, "v0.1.0")
	var out bytes.Buffer
	if err := nextversion.RenderNextVersion(&out, rel); err != nil {
		t.Fatalf("render: %v", err)
	}
	if after := snapshotTree(t, tree); after != before {
		t.Fatalf("deriving the next version changed the tree:\n%s\n\nwant:\n%s", after, before)
	}
}

func TestAMalformedEntryFailsNamingTheFileAndTheFix(t *testing.T) {
	dir := filepath.Join("testdata", "ledger-malformed")
	_, err := nextversion.LoadRelease(context.Background(), dir, "v0.1.0")
	if err == nil {
		t.Fatal("a ledger holding class: feature loaded clean")
	}
	for _, want := range []string{
		".wire-changes/feature-class.md",
		`"feature"`,
		"breaking | additive | patch",
		wirechanges.FormatDoc,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q:\n%v", want, err)
		}
	}
}

func TestLastReleaseTagReadsTheNearestTagReachableFromHead(t *testing.T) {
	requireBundledGit(t)
	ctx := context.Background()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		id := git.SessionIdentity("tester", "000000")
		cmd := &git.Cmd{Dir: repo, Env: id.EnvVars()}
		if err := cmd.Run(ctx, args...); err != nil {
			t.Fatalf("git %s: %v", strings.Join(args, " "), err)
		}
	}
	commit := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		run("add", "-A")
		run("commit", "-m", name)
	}

	run("init")
	commit("one")

	if _, err := nextversion.LastReleaseTag(ctx, repo); err == nil {
		t.Fatal("an untagged repo produced a last tag")
	} else if !strings.Contains(err.Error(), "git tag") {
		t.Errorf("the untagged error does not name the fix:\n%v", err)
	}

	run("tag", "-a", "v0.1.0", "-m", "v0.1.0")
	commit("two")
	commit("three")

	got, err := nextversion.LastReleaseTag(ctx, repo)
	if err != nil {
		t.Fatalf("last tag: %v", err)
	}
	if got != "v0.1.0" {
		t.Fatalf("last tag %q, want v0.1.0 — describe --abbrev=0 should drop the distance suffix", got)
	}

	run("checkout", "-b", "sidebranch")
	commit("four")
	run("tag", "-a", "v9.9.9", "-m", "v9.9.9")
	run("checkout", "main")
	got, err = nextversion.LastReleaseTag(ctx, repo)
	if err != nil {
		t.Fatalf("last tag: %v", err)
	}
	if got != "v0.1.0" {
		t.Fatalf("last tag %q — an unreachable tag ordered this tree", got)
	}
}

func TestAfterAMergedReleaseTheNextOneHoldsOnlyWhatCameLater(t *testing.T) {
	requireBundledGit(t)
	ctx := context.Background()
	repo := copyFixture(t, "ledger-mixed")
	run := func(args ...string) {
		t.Helper()
		id := git.SessionIdentity("tester", "000000")
		cmd := &git.Cmd{Dir: repo, Env: id.EnvVars()}
		if err := cmd.Run(ctx, args...); err != nil {
			t.Fatalf("git %s: %v", strings.Join(args, " "), err)
		}
	}
	derive := func() nextversion.Release {
		t.Helper()
		last, err := nextversion.LastReleaseTag(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		return loadTree(t, repo, last)
	}
	consume := func() nextversion.ConsumeResult {
		t.Helper()
		result, err := nextversion.ConsumeLedger(repo, derive())
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	run("init", "-b", "main")
	run("add", "-A")
	run("commit", "-m", "pending")
	run("tag", "-a", "v0.1.0", "-m", "v0.1.0")

	run("checkout", "-b", "release/v0.2.0")
	if got := consume(); got.Version != "v0.2.0" || !got.Appended {
		t.Fatalf("consume: %+v, want v0.2.0 written", got)
	}
	run("add", "-A")
	run("commit", "-m", "release v0.2.0")

	run("checkout", "main")
	late := filepath.Join(repo, releasenotes.Dir, "came-later.md")
	if err := os.WriteFile(late, []byte("type: fixed\n\nMerged while the release was being tested.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-m", "a fix that came later")
	run("merge", "--no-ff", "-m", "Merge release v0.2.0", "release/v0.2.0")

	if got := consume(); got.Version != "v0.2.0" || got.Appended {
		t.Fatalf("with v0.2.0 merged but not tagged, consume gave %+v: it must write nothing and name v0.2.0", got)
	}

	run("tag", "-a", "v0.2.0", "-m", "v0.2.0", "release/v0.2.0")
	rel := derive()
	if rel.LastTag != "v0.2.0" || rel.Next != "v0.2.1" {
		t.Fatalf("on main after the release: %s then %s, want v0.2.0 then v0.2.1", rel.LastTag, rel.Next)
	}
	if len(rel.Entries) != 0 || len(rel.Notes) != 1 || rel.Notes[0].Slug != "came-later" {
		t.Fatalf("the next release holds %+v and %+v, want only the note that came later", rel.Notes, rel.Entries)
	}
	if got := nextversion.PreviousTag(ctx, repo, "v0.2.0"); got != "v0.1.0" {
		t.Fatalf("v0.2.0 is compared with %q in its release text, want v0.1.0", got)
	}
}

func TestTheRealLedgerAlwaysDerivesARelease(t *testing.T) {
	entries, err := wirechanges.LoadPending(repoRoot)
	if err != nil {
		t.Fatalf("this repo's pending ledger does not parse — `make next-version` would fail on it:\n\n%v", err)
	}
	notes, err := releasenotes.LoadPending(repoRoot)
	if err != nil {
		t.Fatalf("this repo's pending notes do not parse — `make next-version` would fail on them:\n\n%v", err)
	}
	next, err := nextversion.DeriveNextVersion("v0.1.0", nextversion.DecideBump(notes, entries))
	if err != nil {
		t.Fatalf("derive from this repo's ledger: %v", err)
	}
	if next == "v0.1.0" || !strings.HasPrefix(next, "v") {
		t.Fatalf("derived %q from this repo's ledger — a release always moves the number", next)
	}
}

func TestTheLedgerAsItStandsTodayDerivesAMinor(t *testing.T) {
	rel := loadFixture(t, "ledger-additive-only", "v0.1.0")
	if len(rel.Entries) != 1 || rel.Entries[0].Class != wirechanges.ClassAdditive {
		t.Fatalf("the snapshot fixture is not one additive entry: %+v", rel.Entries)
	}
	if rel.Next != "v0.2.0" {
		t.Fatalf("derived %q from one additive entry against v0.1.0, want v0.2.0", rel.Next)
	}
}

func TestTheDerivationRunsNoWritingGitCommand(t *testing.T) {
	for _, name := range []string{"nextversion.go", "render.go", "../../cmd/clubnextversion/main.go"} {
		body, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		src := string(body)
		for _, forbidden := range []string{"git.Run(", "cmd.Run(", ".Run(ctx"} {
			if strings.Contains(src, forbidden) {
				t.Errorf("%s runs a git command through %s — this tool reads one tag and prints; tagging and pushing are separate steps, after the manager bot's go-ahead", name, forbidden)
			}
		}
	}
}

func TestTheMakeTargetsAreWired(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repoRoot, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	mk := string(body)
	for _, want := range []string{
		"next-version:",
		"next-version-consume:",
		"./cmd/clubnextversion",
	} {
		if !strings.Contains(mk, want) {
			t.Errorf("the Makefile has no %q — `make next-version` is the deliverable", want)
		}
	}
}

func TestTheChangelogExists(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repoRoot, nextversion.ChangelogPath))
	if err != nil {
		t.Fatalf("%s is missing — the consume step appends into it: %v", nextversion.ChangelogPath, err)
	}
	page := string(body)
	for _, want := range []struct{ why, needle string }{
		{"names where its sentences come from", ".wire-changes"},
		{"names the tool that writes it", "make next-version"},
		{"states the verbatim rule", "verbatim"},
		{"names where its release notes come from", ".changes"},
	} {
		if !strings.Contains(page, want.needle) {
			t.Errorf("%s no longer %s (looked for %q)", nextversion.ChangelogPath, want.why, want.needle)
		}
	}
}

func loadFixture(t *testing.T, name, lastTag string) nextversion.Release {
	t.Helper()
	return loadTree(t, filepath.Join("testdata", name), lastTag)
}

func loadTree(t *testing.T, root, lastTag string) nextversion.Release {
	t.Helper()
	rel, err := nextversion.LoadRelease(context.Background(), root, lastTag)
	if err != nil {
		t.Fatalf("loading %s: %v", root, err)
	}
	return rel
}

func copyFixture(t *testing.T, name string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "tree")
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("testdata", name))); err != nil {
		t.Fatalf("copying fixture %s: %v", name, err)
	}
	return dst
}

func snapshotTree(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		b.WriteString(rel + "\n" + string(body) + "\n---\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func assertGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden %s: %v", path, err)
	}
	if got == string(want) {
		return
	}
	t.Fatalf("%s does not match byte for byte.\n\n--- got ---\n%s\n--- want ---\n%s\n--- first difference ---\n%s",
		path, got, string(want), firstDifference(got, string(want)))
}

func firstDifference(got, want string) string {
	g := strings.Split(got, "\n")
	w := strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return "line " + itoa(i+1) + ":\n  got  " + gl + "\n  want " + wl
		}
	}
	return "(no line differs — trailing bytes)"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for n > 0 {
		d = append([]byte{byte('0' + n%10)}, d...)
		n /= 10
	}
	return string(d)
}

func TestTheChangelogPrintsTheFloorABreakingEntryNamed(t *testing.T) {
	rel := loadFixture(t, "ledger-mixed", "v0.1.0")
	block := nextversion.ChangelogBlock(rel.Next, rel.Notes, rel.Entries)

	if !strings.Contains(block, "floor v1.4.0") {
		t.Fatalf("the changelog block does not carry the breaking entry's floor:\n%s", block)
	}
	for _, line := range strings.Split(block, "\n") {
		if strings.Contains(line, "floor ") && !strings.Contains(line, "no longer reads overlayAddr") {
			t.Errorf("a non-breaking line carries a floor: %q", line)
		}
	}
}

func requireBundledGit(t *testing.T) {
	t.Helper()
	if _, err := git.Bin(); err != nil {
		t.Fatalf("%v\nrun `make fetch-git`", err)
	}
}

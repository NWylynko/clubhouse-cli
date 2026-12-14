package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func claudeBody(pin string) string {
	return "# club (Claude)\n\nSession PIN: " + pin + "\n\n@AGENTS.md\n\n" +
		"The session protocol lives there, and it is the same for every agent in this\n" +
		"session. Read it before you touch anything.\n"
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFilesThatAreAllClubsComeOutByteIdenticalToBefore(t *testing.T) {
	dir := t.TempDir()
	if err := Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "AGENTS.md"); got != contractBody("abc123") {
		t.Fatalf("a fresh AGENTS.md is exactly the contract, got:\n%s", got)
	}
	if got := read(t, dir, "CLAUDE.md"); got != claudeBody("abc123") {
		t.Fatalf("a fresh CLAUDE.md is exactly the pointer, got:\n%s", got)
	}

	write(t, dir, "AGENTS.md", contractBody("old999"))
	write(t, dir, "CLAUDE.md", claudeBody("old999"))
	write(t, dir, BriefFile, "a todo app\n")
	if err := Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	want := contractBody("abc123") + briefSection("a todo app", true)
	if got := read(t, dir, "AGENTS.md"); got != want {
		t.Fatalf("an all-club AGENTS.md is rewritten whole, as before:\n%s", got)
	}
	if got := read(t, dir, "CLAUDE.md"); got != claudeBody("abc123") {
		t.Fatalf("an all-club CLAUDE.md is rewritten whole, as before:\n%s", got)
	}
	for _, rel := range Files {
		if strings.Contains(read(t, dir, rel), "club:begin") {
			t.Fatalf("%s grew markers it never had", rel)
		}
	}
}

func TestAProjectsOwnAgentsAndClaudeFilesKeepTheirContentAndGainOnlyAMarkedSection(t *testing.T) {
	dir := t.TempDir()
	mine := "# My project\n\nUse pnpm. Never touch legacy/.\n"
	myClaude := "Be terse.\n"
	write(t, dir, "AGENTS.md", mine)
	write(t, dir, "CLAUDE.md", myClaude)
	if err := Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	agents := read(t, dir, "AGENTS.md")
	if !strings.HasPrefix(agents, mine+"\n"+SectionBegin+"\n") || !strings.HasSuffix(agents, SectionEnd+"\n") {
		t.Fatalf("their content first, then one marked section:\n%s", agents)
	}
	if !strings.Contains(agents, Requires("AGENTS.md")) {
		t.Fatal("the section carries the protocol")
	}
	claude := read(t, dir, "CLAUDE.md")
	if !strings.HasPrefix(claude, myClaude+"\n"+SectionBegin+"\n") || !strings.Contains(claude, Requires("CLAUDE.md")) {
		t.Fatalf("CLAUDE.md keeps theirs and points at AGENTS.md:\n%s", claude)
	}
}

func TestALaterRewriteTouchesOnlyTheSectionBetweenTheMarkers(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "AGENTS.md", "# Mine\n")
	if err := Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	first := read(t, dir, "AGENTS.md")
	begin := strings.Index(first, SectionBegin)
	end := strings.Index(first, SectionEnd) + len(SectionEnd) + 1
	edited := "# Mine, edited\n\nNew rule above.\n\n" + first[begin:end] + "\nA note below the section.\n"
	write(t, dir, "AGENTS.md", edited)
	write(t, dir, BriefFile, "a game\n")
	if err := Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	got := read(t, dir, "AGENTS.md")
	if !strings.HasPrefix(got, "# Mine, edited\n\nNew rule above.\n\n"+SectionBegin+"\n") ||
		!strings.HasSuffix(got, SectionEnd+"\n\nA note below the section.\n") {
		t.Fatalf("their text above and below the markers is untouched:\n%s", got)
	}
	if !strings.Contains(got, "a game") {
		t.Fatal("the section itself was rewritten with the brief")
	}
	if err := Install(dir, "abc123"); err != nil {
		t.Fatal(err)
	}
	if again := read(t, dir, "AGENTS.md"); again != got {
		t.Fatalf("a second rewrite changes nothing:\n%s", again)
	}
}

func TestBrokenMarkersGetOneFreshSectionAndNeverGrow(t *testing.T) {
	cases := map[string]string{
		"end deleted":   "# Mine\n\n" + SectionBegin + "\nstale club text\n",
		"begin deleted": "# Mine\n\nstale club text\n" + SectionEnd + "\n",
		"two begins":    "# Mine\n" + SectionBegin + "\n" + SectionBegin + "\nx\n" + SectionEnd + "\n",
		"reversed":      "# Mine\n" + SectionEnd + "\nx\n" + SectionBegin + "\n",
	}
	for name, broken := range cases {
		dir := t.TempDir()
		write(t, dir, "AGENTS.md", broken)
		if err := Install(dir, "abc123"); err != nil {
			t.Fatal(err)
		}
		got := read(t, dir, "AGENTS.md")
		if strings.Count(got, "club:begin") != 1 || strings.Count(got, SectionEnd) != 1 ||
			strings.Index(got, "club:begin") > strings.Index(got, SectionEnd) {
			t.Fatalf("%s: want exactly one well-formed section:\n%s", name, got)
		}
		if !strings.HasPrefix(got, "# Mine") || !strings.HasSuffix(got, SectionEnd+"\n") {
			t.Fatalf("%s: their content stays first and the fresh section is appended:\n%s", name, got)
		}
		if err := Install(dir, "abc123"); err != nil {
			t.Fatal(err)
		}
		if again := read(t, dir, "AGENTS.md"); again != got {
			t.Fatalf("%s: a rewrite after the repair changes nothing:\n%s", name, again)
		}
	}
}

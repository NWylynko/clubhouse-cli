package releasenotes_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/internal/releasenotes"
)

func TestANoteParsesItsTypeAndText(t *testing.T) {
	note, err := releasenotes.ParseNote("club-resume.md", "type: new        # new | improved | fixed\n\n`club resume <pin>` brings back a session\nthat expired.\n")
	if err != nil {
		t.Fatal(err)
	}
	if note.Type != "new" || note.Text != "`club resume <pin>` brings back a session that expired." || note.File != ".changes/club-resume.md" {
		t.Fatalf("parsed %+v", note)
	}
}

func TestABadNoteFailsNamingTheFileAndTheFix(t *testing.T) {
	for _, tc := range []struct{ name, file, body, want string }{
		{"unknown type", "x.md", "type: feature\n\nA thing.\n", "new | improved | fixed"},
		{"no type", "x.md", "A thing.\n", "type:"},
		{"no text", "x.md", "type: fixed\n", "plain sentences"},
		{"other header", "x.md", "type: fixed\nticket: CLUB-7\n\nA thing.\n", "type:"},
		{"not markdown", "x.txt", "type: fixed\n\nA thing.\n", ".md"},
		{"not a slug", "Club_Resume.md", "type: fixed\n\nA thing.\n", "slug"},
		{"reads as a wire floor", "x.md", "type: fixed\n\nfloor v1.2.0 — is wrong.\n", "floor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := releasenotes.ParseNote(tc.file, tc.body)
			if err == nil {
				t.Fatal("parsed clean")
			}
			for _, want := range []string{tc.want, releasenotes.FormatDoc} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error does not say %q:\n%v", want, err)
				}
			}
		})
	}
}

func TestThePRCheck(t *testing.T) {
	for _, tc := range []struct {
		name    string
		changed []string
		body    string
		ok      bool
	}{
		{"shipped code without a note fails", []string{"cli/pull.go"}, "Fixes pull.", false},
		{"the binary's main fails too", []string{"cmd/club/main.go"}, "", false},
		{"the installer is shipped", []string{"scripts/install.sh"}, "", false},
		{"the update script is shipped", []string{"scripts/update.sh"}, "", false},
		{"the npm wrapper is shipped", []string{"npm/lib/run.js"}, "", false},
		{"the agent plugin is shipped", []string{"plugin/skills/start/SKILL.md"}, "", false},
		{"shipped code with a note passes", []string{"cli/pull.go", ".changes/pull-shared.md"}, "", true},
		{"Release note: none passes", []string{"cli/pull.go"}, "Refactor.\n\nRelease note: none\n", true},
		{"Release note: none is case and space tolerant", []string{"cli/pull.go"}, "  release note: None  \r\n", true},
		{"Release note: none inside a sentence does not count", []string{"cli/pull.go"}, "No Release note: none needed", false},
		{"tests only passes", []string{"cli/pull_test.go", "internal/flows/pull_test.go"}, "", true},
		{"testdata only passes", []string{"cli/testdata/x.go"}, "", true},
		{"repo tooling passes", []string{"internal/nextversion/nextversion.go", "cmd/clubnextversion/main.go", ".github/workflows/pr.yml", "AGENTS.md"}, "", true},
		{"plugin tests pass", []string{"plugin/test/hooks.test.js"}, "", true},
		{"editing the notes README is not a note", []string{"cli/pull.go", ".changes/README.md"}, "", false},
		{"nothing changed passes", nil, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := releasenotes.CheckPR(tc.changed, tc.body)
			if tc.ok && err != nil {
				t.Fatalf("failed: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("passed")
			}
		})
	}
}

func TestThePRCheckFailureSaysWhatToDo(t *testing.T) {
	err := releasenotes.CheckPR([]string{"cli/pull.go", "cli/pull_test.go"}, "")
	if err == nil {
		t.Fatal("passed")
	}
	for _, want := range []string{"cli/pull.go", ".changes/", releasenotes.FormatDoc, "Release note: none"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the failure does not say %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "pull_test.go") {
		t.Errorf("the failure lists a test file as shipped:\n%v", err)
	}
}

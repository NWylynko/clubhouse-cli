package releasenotes_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readWorkflow(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestThePRWorkflowRunsTheNoteCheckAndRerunsItWhenTheBodyChanges(t *testing.T) {
	pr := readWorkflow(t, "release-note.yml")
	for _, want := range []string{"./cmd/clubnotecheck", "PR_BODY: ${{ github.event.pull_request.body }}", "edited", "--diff-filter=d"} {
		if !strings.Contains(pr, want) {
			t.Errorf("release-note.yml has no %q", want)
		}
	}
}

func TestTheReleaseBodyComesFromTheChangelog(t *testing.T) {
	release := readWorkflow(t, "release-cli.yml")
	for _, want := range []string{"./cmd/clubnextversion -notes", "body_path: dist/RELEASE_NOTES.md"} {
		if !strings.Contains(release, want) {
			t.Errorf("release-cli.yml has no %q", want)
		}
	}
	if strings.Contains(release, "generate_release_notes") {
		t.Error("release-cli.yml still asks GitHub for a list of PR titles as the release text")
	}
}

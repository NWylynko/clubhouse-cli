package scripts_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The CI rules in SECURITY.md ("CI and release rules"), held mechanically.

func workflowFiles(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(repoRoot(t), ".github", "workflows", "*.yml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no workflows found: %v", err)
	}
	out := map[string]string{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(p)] = string(b)
	}
	return out
}

var pinnedUses = regexp.MustCompile(`^\s*(- )?uses: [\w.-]+/[\w./-]+@[0-9a-f]{40} # v\d+(\.\d+)*\s*$`)

func TestEveryActionIsPinnedToACommitWithItsTagInAComment(t *testing.T) {
	for name, wf := range workflowFiles(t) {
		for i, line := range strings.Split(wf, "\n") {
			if !strings.Contains(line, "uses:") || strings.Contains(line, "uses: ./") {
				continue
			}
			if !pinnedUses.MatchString(line) {
				t.Errorf("%s:%d: pin the action to a full commit SHA with the tag in a comment (`uses: owner/repo@<sha> # vX.Y.Z`): %s", name, i+1, strings.TrimSpace(line))
			}
		}
	}
}

func jobBlocks(wf string) map[string]string {
	jobs := map[string]string{}
	_, after, ok := strings.Cut(wf, "\njobs:\n")
	if !ok {
		return jobs
	}
	jobStart := regexp.MustCompile(`(?m)^  ([\w-]+):\s*$`)
	idx := jobStart.FindAllStringSubmatchIndex(after, -1)
	for i, m := range idx {
		end := len(after)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		jobs[after[m[2]:m[3]]] = after[m[0]:end]
	}
	return jobs
}

func TestEveryWorkflowGrantsNothingByDefaultAndEveryJobDeclaresItsPermissions(t *testing.T) {
	for name, wf := range workflowFiles(t) {
		if !strings.Contains(wf, "\npermissions: {}\n") {
			t.Errorf("%s: the top-level default must be `permissions: {}`, so a job without its own block gets nothing", name)
		}
		jobs := jobBlocks(wf)
		if len(jobs) == 0 {
			t.Errorf("%s: no jobs found", name)
		}
		for job, block := range jobs {
			if !strings.Contains(block, "\n    permissions:") {
				t.Errorf("%s: job %q declares no permissions: block", name, job)
			}
		}
	}
}

func TestTheReleaseWorkflowRunsOnTagsAndByHandOnly(t *testing.T) {
	wf := readRepoFile(t, ".github/workflows/release-cli.yml")
	on, _, _ := strings.Cut(wf, "\nconcurrency:")
	if strings.Contains(on, "branches") || strings.Contains(on, "pull_request") {
		t.Fatalf("release-cli.yml must trigger on v* tags (and workflow_dispatch) only:\n%s", on)
	}
	for _, job := range []string{"publish", "npm"} {
		if !strings.Contains(jobBlocks(wf)[job], "if: startsWith(github.ref, 'refs/tags/v')") {
			t.Errorf("release-cli.yml job %q must be gated on a v* tag ref", job)
		}
	}
	if !strings.Contains(jobBlocks(readRepoFile(t, ".github/workflows/box-image.yml"))["publish"], "if: startsWith(github.ref, 'refs/tags/v')") {
		t.Error("box-image.yml publish must be gated on a v* tag ref")
	}
}

// The dev image is the only thing published without a v* tag.
func TestOnlyTheBoxAndDevImagesCanBePublishedAndTheDevImageOnlyFromMain(t *testing.T) {
	allowed := map[string]string{"box-image.yml": "publish", "dev-image.yml": "publish"}
	for name, wf := range workflowFiles(t) {
		for job, block := range jobBlocks(wf) {
			if strings.Contains(block, "packages: write") && allowed[name] != job {
				t.Errorf("%s: job %q may not have packages: write", name, job)
			}
		}
	}

	wf := readRepoFile(t, ".github/workflows/dev-image.yml")
	on, _, _ := strings.Cut(wf, "\npermissions:")
	if !strings.Contains(on, "\n  push:\n    branches: [main]\n") || strings.Contains(on, "tags") ||
		strings.Contains(on, "pull_request_target") || strings.Contains(on, "workflow_dispatch") {
		t.Errorf("dev-image.yml must run on pull requests and pushes to main only:\n%s", on)
	}
	if strings.Contains(wf, "secrets.") {
		t.Error("dev-image.yml must not use a secret: the image is public")
	}
	publish := jobBlocks(wf)["publish"]
	if !strings.Contains(publish, "\n    if: github.event_name == 'push' && github.ref == 'refs/heads/main'\n") {
		t.Error("dev-image.yml publish must be gated on a push to main")
	}
	if strings.Contains(publish, "actions/checkout@") {
		t.Error("dev-image.yml publish must not check out the repository")
	}
	images := regexp.MustCompile(`ghcr\.io/[\w./-]+`).FindAllString(publish, -1)
	if len(images) != 1 || images[0] != "ghcr.io/nwylynko/clubhouse-cli-dev-image" {
		t.Errorf("dev-image.yml publish may publish only the dev image, not %q", images)
	}
}

func TestThePRWorkflowChecksTheWorkflowLabelAndScansForSecrets(t *testing.T) {
	jobs := jobBlocks(readRepoFile(t, ".github/workflows/pr.yml"))
	for job, want := range map[string]string{
		"workflows-reviewed": "grep -qxF workflows-reviewed",
		"secrets":            "gitleaks\" git",
	} {
		if !strings.Contains(jobs[job], want) {
			t.Errorf("pr.yml job %q is missing or no longer contains %q", job, want)
		}
	}
}

func TestDependabotKeepsTheActionPinsCurrent(t *testing.T) {
	if !strings.Contains(readRepoFile(t, ".github/dependabot.yml"), "package-ecosystem: github-actions") {
		t.Error(".github/dependabot.yml must update github-actions")
	}
}

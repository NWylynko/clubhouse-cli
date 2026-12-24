package scripts_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// Déjà vu leaves out Go tests that already passed on the same code. These hold what
// SECURITY.md ("Déjà vu") promises about it.

func TestTheRequiredBuildCheckFailsUnlessTheGoTestsAndThePackagingPassed(t *testing.T) {
	build := jobBlocks(readRepoFile(t, ".github/workflows/pr.yml"))["build"]
	for _, want := range []string{
		"needs: [go-tests, package]",
		"if: always()",
		"name: ${{ github.event_name == 'pull_request' && 'build' || 'build (push run",
	} {
		if !strings.Contains(build, want) {
			t.Errorf("pr.yml job \"build\" no longer contains %q", want)
		}
	}
	_, script, ok := strings.Cut(build, "run: |\n")
	if !ok {
		t.Fatal("pr.yml job \"build\" has no script")
	}
	for _, event := range []string{"pull_request", "push"} {
		for _, goTests := range []string{"success", "failure", "cancelled", "skipped", ""} {
			for _, packaging := range []string{"success", "failure", "cancelled", "skipped", ""} {
				expected := "success"
				if event == "push" {
					expected = "skipped"
				}
				want := goTests == expected && packaging == "success"
				cmd := exec.Command("bash", "-e", "-c", script)
				cmd.Env = append(os.Environ(), "EVENT="+event, "GO_TESTS="+goTests, "PACKAGE="+packaging)
				out, err := cmd.CombinedOutput()
				if (err == nil) != want {
					t.Errorf("%s run, go-tests %q, package %q: passed = %v, want %v\n%s", event, goTests, packaging, err == nil, want, out)
				}
			}
		}
	}
}

func TestTheGoTestsRunTheSameWayOnAPullRequestAndOnMain(t *testing.T) {
	pr := jobBlocks(readRepoFile(t, ".github/workflows/pr.yml"))["go-tests"]
	main := jobBlocks(readRepoFile(t, ".github/workflows/main.yml"))["go-tests"]
	if onlyOnPRs := "    if: github.event_name == 'pull_request'\n"; strings.TrimSpace(strings.Replace(pr, onlyOnPRs, "", 1)) != strings.TrimSpace(main) {
		t.Errorf("the go-tests jobs of pr.yml and main.yml differ:\n%s\n---\n%s", pr, main)
	}
	for _, want := range []string{"ref: ${{ github.event.pull_request.head.sha || github.sha }}", "run: make gotest"} {
		if !strings.Contains(pr, want) {
			t.Errorf("job \"go-tests\" no longer contains %q", want)
		}
	}
}

func TestOnlyJobsThatTalkToDejaVuCanLogInToItAndReleasesNeverDo(t *testing.T) {
	allowed := map[string]bool{
		"pr.yml go-tests": true, "main.yml go-tests": true, "deleted-branches.yml report": true,
		"release-cli.yml npm": true, // npm trusted publishing
	}
	for name, wf := range workflowFiles(t) {
		if strings.Contains(wf, "pull_request_target") {
			t.Errorf("%s: pull_request_target gives this repository's login to a stranger's code", name)
		}
		for job, block := range jobBlocks(wf) {
			logsIn := strings.Contains(block, "id-token")
			asks := strings.Contains(strings.ToLower(block), "deja-vu")
			if logsIn != allowed[name+" "+job] {
				t.Errorf("%s: job %q: id-token = %v", name, job, logsIn)
			}
			if asks && (!logsIn || strings.Contains(block, "npm ")) {
				t.Errorf("%s: job %q uses Déjà vu, so it needs id-token: write and may not run npm", name, job)
			}
			if asks && (strings.HasPrefix(name, "release-cli") || strings.HasPrefix(name, "box-image")) {
				t.Errorf("%s: job %q uses Déjà vu, but a release skips nothing", name, job)
			}
		}
	}
}

func TestDejaVuUsesOneVersionAndTheGoVersionInGoMod(t *testing.T) {
	copied := regexp.MustCompile(`NWylynko/deja-vu at ([0-9a-f]{40})`).FindStringSubmatch(readRepoFile(t, "scripts/dejavu"))
	if copied == nil {
		t.Fatal("scripts/dejavu doesn't say which commit of NWylynko/deja-vu it was copied from")
	}
	for name, wf := range workflowFiles(t) {
		for _, used := range regexp.MustCompile(`NWylynko/deja-vu\S*@(\S+)`).FindAllStringSubmatch(wf, -1) {
			if used[1] != copied[1] {
				t.Errorf("%s uses deja-vu at %s, but scripts/dejavu was copied from %s: change them together", name, used[1], copied[1])
			}
		}
	}
	var config struct {
		Suites map[string]struct {
			Command  []string
			Language string
		}
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "dejavu.json")), &config); err != nil {
		t.Fatal(err)
	}
	version := regexp.MustCompile(`(?m)^go (\S+)$`).FindStringSubmatch(readRepoFile(t, "go.mod"))[1]
	suite := config.Suites["go"]
	if suite.Language != "go@"+version {
		t.Errorf("dejavu.json says %q and go.mod says go %s: change them together, or nothing is recorded", suite.Language, version)
	}
	if want := "scripts/dejavu run --suite go -- $(GO) " + strings.Join(suite.Command[1:], " "); !strings.Contains(readRepoFile(t, "Makefile"), want) {
		t.Errorf("make gotest must run %q, the command dejavu.json has", want)
	}
}

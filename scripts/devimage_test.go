package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// matches returns the distinct first groups of pattern in text.
func matches(text, pattern string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

func TestTheDevImageHasTheToolVersionsTheRepoUses(t *testing.T) {
	image := readRepoFile(t, "dev-image/Dockerfile")
	var workflows strings.Builder
	for _, wf := range workflowFiles(t) {
		workflows.WriteString(wf)
	}
	for _, c := range []struct {
		tool, inImage, source, inSource string
	}{
		{"Go", `(?m)^FROM golang:([\d.]+)-`, readRepoFile(t, "go.mod"), `(?m)^go (\S+)`},
		{"golangci-lint", `(?m)^ARG GOLANGCI_LINT_VERSION=(\S+)`, readRepoFile(t, "Makefile"), `(?m)^GOLANGCI_LINT_VERSION := (\S+)`},
		{"gitleaks", `(?m)^ARG GITLEAKS_VERSION=(\S+)`, workflows.String(), `GITLEAKS_VERSION: "(.+)"`},
		{"gitleaks's checksum", `(?m)^ARG GITLEAKS_SHA256=(\S+)`, workflows.String(), `GITLEAKS_SHA256: "(.+)"`},
		{"Node's major version", `(?m)^ARG NODE_VERSION=(\d+)\.`, workflows.String(), `node-version: "?(\d+)`},
	} {
		have, want := matches(image, c.inImage), matches(c.source, c.inSource)
		if len(have) != 1 || len(want) != 1 || have[0] != want[0] {
			t.Errorf("%s: dev-image/Dockerfile has %q, the rest of the repo uses %q; change them together", c.tool, have, want)
		}
	}
}

func TestTheDevImagesBasesArePinnedByDigest(t *testing.T) {
	image := readRepoFile(t, "dev-image/Dockerfile")
	bases := matches(image, `(?m)^(?:ARG BASE=|FROM )(\S+)`)
	if len(bases) != 3 {
		t.Fatalf("expected the base, golang and ${BASE}, found %q", bases)
	}
	for _, base := range bases {
		if base != "${BASE}" && !regexp.MustCompile(`@sha256:[0-9a-f]{64}$`).MatchString(base) {
			t.Errorf("dev-image/Dockerfile: pin %s by digest", base)
		}
	}
}

func TestTheDevImageAgeCheckFailsFromTenDaysOrWhenTheAgeIsUnknown(t *testing.T) {
	requireSh(t)
	release := matches(readRepoFile(t, "dev-image/Dockerfile"), `(?m)^ARG BASE=\S+/adm-code:(sha-[0-9a-f]+)@`)
	if len(release) != 1 {
		t.Fatalf("no ADM release in BASE: %q", release)
	}
	for _, c := range []struct {
		name, gh string
		passes   bool
	}{
		{"new", "echo 0", true},
		{"nine days", "echo 9", true},
		{"ten days", "echo 10", false},
		{"no such release", "exit 1", false},
		{"no answer", "true", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin := t.TempDir()
			stub := "#!/bin/sh\ncase \"$2\" in */agentic-dev-machines/releases/tags/" + release[0] + ") " + c.gh + " ;; *) echo \"asked for $2\" >&2; exit 1 ;; esac\n"
			if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", filepath.Join(repoRoot(t), "scripts", "check-dev-image-age.sh"))
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if (err == nil) != c.passes {
				t.Errorf("passed: %v, want %v\n%s", err == nil, c.passes, out)
			}
		})
	}
}

func TestTheChecksRunInOneBuildOfTheDevImageAndInstallNoTools(t *testing.T) {
	pinned := `ghcr\.io/nwylynko/clubhouse-cli-dev-image:(sha-[0-9a-f]{12}@sha256:[0-9a-f]{64})\n`
	workflows := workflowFiles(t)
	builds := matches(workflows["pr.yml"]+workflows["main.yml"], pinned)
	if len(builds) != 1 || len(matches(workflows["main.yml"], pinned)) != 1 {
		t.Errorf("pr.yml and main.yml must name the same build of the dev image, by tag and digest: %q", builds)
	}
	for _, c := range []struct{ workflow, job string }{
		{"pr.yml", "lint"}, {"pr.yml", "go-tests"}, {"pr.yml", "package"}, {"main.yml", "go-tests"},
	} {
		job := jobBlocks(workflows[c.workflow])[c.job]
		if !strings.Contains(job, "\n    container:") {
			t.Errorf("%s job %q must run in the dev image", c.workflow, c.job)
		}
		for _, installs := range []string{"actions/setup-", "npm install", "apt-get", "go install"} {
			if strings.Contains(job, installs) {
				t.Errorf("%s job %q installs a tool (%s): put it in dev-image/Dockerfile", c.workflow, c.job, installs)
			}
		}
	}
}

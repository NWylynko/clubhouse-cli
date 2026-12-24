package scripts_test

import (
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

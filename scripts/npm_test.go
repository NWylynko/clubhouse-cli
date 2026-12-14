package scripts_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTheNpmWrapperFetchesTheAssetsMakeReleaseWrites(t *testing.T) {
	js := readRepoFile(t, "npm/lib/club.js")
	goToNode := map[string]string{"darwin": "darwin", "linux": "linux", "amd64": "x64", "arm64": "arm64"}
	for _, line := range strings.Split(readRepoFile(t, "Makefile"), "\n") {
		if !strings.HasPrefix(line, "PLATFORMS") {
			continue
		}
		_, rhs, _ := strings.Cut(line, ":=")
		for _, p := range strings.Fields(rhs) {
			goos, goarch, _ := strings.Cut(p, "/")
			for _, want := range []string{goToNode[goos] + `: "` + goos + `"`, goToNode[goarch] + `: "` + goarch + `"`} {
				if !strings.Contains(js, want) {
					t.Errorf("npm/lib/club.js has no mapping %s for the released platform %s", want, p)
				}
			}
		}
	}
	if !strings.Contains(js, "`club-${o}-${a}`") || !strings.Contains(js, "SHA256SUMS") {
		t.Fatalf("the wrapper must ask for club-<os>-<arch> and verify it against SHA256SUMS like install.sh")
	}
}

func TestTheNpmPackageIsNamedAndLinkedForTrustedPublishing(t *testing.T) {
	var pkg struct {
		Name       string            `json:"name"`
		Bin        map[string]string `json:"bin"`
		Repository struct {
			URL string `json:"url"`
		} `json:"repository"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "npm/package.json")), &pkg); err != nil {
		t.Fatal(err)
	}
	if pkg.Name != "clubhouse.sh" || pkg.Bin["clubhouse.sh"] == "" || pkg.Bin["club"] == "" {
		t.Fatalf("package.json: %+v", pkg)
	}
	if pkg.Repository.URL != "git+https://github.com/NWylynko/clubhouse-cli.git" {
		t.Fatalf("provenance checks repository.url, got %q", pkg.Repository.URL)
	}
}

func TestTheNpmJobPublishesWithTrustedPublishingAfterTheRelease(t *testing.T) {
	wf := readRepoFile(t, ".github/workflows/release-cli.yml")
	i := strings.Index(wf, "\n  npm:\n")
	if i < 0 {
		t.Fatal("release-cli.yml has no npm job (the trusted publisher is registered for this file)")
	}
	job := wf[i:]
	for _, want := range []string{
		"needs: publish",
		"if: startsWith(github.ref, 'refs/tags/v')",
		"runs-on: ubuntu-latest",
		"id-token: write",
		"contents: read",
		"npm install -g npm@latest",
		`npm version "${GITHUB_REF_NAME#v}" --no-git-tag-version`,
		"npm publish --provenance --access public",
	} {
		if !strings.Contains(job, want) {
			t.Errorf("the npm job is missing %q", want)
		}
	}
	for _, never := range []string{"NPM_TOKEN", "NODE_AUTH_TOKEN", "registry-url", "environment:"} {
		if strings.Contains(job, never) {
			t.Errorf("the npm job must publish over OIDC with no token or environment, but mentions %q", never)
		}
	}
}

package gittest

import (
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func RequireBin(t testing.TB) string {
	t.Helper()
	bin, err := sbGit.Bin()
	if err != nil {
		t.Fatalf("%v\nrun `make fetch-git`", err)
	}
	return bin
}

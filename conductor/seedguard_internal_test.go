package conductor_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
)

func TestSeedGuardCoversTheSameDirectoriesTheIgnoreRulesDo(t *testing.T) {
	rules := conductor.IgnoreRules()
	ignored := map[string]bool{}
	for _, r := range rules {
		ignored[strings.TrimSuffix(r, "/")] = true
	}
	guarded := map[string]bool{}
	for _, d := range canonical.SeedGuardDirs() {
		guarded[d] = true
		if !ignored[d] {
			t.Fatalf("the seed guard refuses %s/ but the ignore rules do not list it: %v", d, rules)
		}
	}
	for _, r := range rules {
		name := strings.TrimSuffix(r, "/")
		if name == r {
			continue
		}
		if !guarded[name] {
			t.Fatalf("%s is ignored inside a session, but a --seed dir may still carry it in", r)
		}
	}
}

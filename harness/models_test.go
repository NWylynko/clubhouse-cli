package harness_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nwylynko/clubhouse-cli/harness"
)

func harnessDir(t *testing.T, scripts map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

const codexCatalog = `{"models":[
 {"slug":"gpt-6.2-sol","visibility":"list","priority":3},
 {"slug":"gpt-reserve","visibility":"hide","priority":1},
 {"slug":"gpt-6-luna","visibility":"list","priority":2}
]}`

const grokModels = `You are logged in with cursor.com.

Default model: grok-4.7

Available models:
  - grok-4.6
  * grok-4.7 (default)
  - composer-2.5
`

func TestEachAccountsOwnModelsAreOffered(t *testing.T) {
	harnessDir(t, map[string]string{
		"codex":  `[ "$1 $2" = "debug models" ] && printf '%s\n' '` + codexCatalog + `'`,
		"grok":   `[ "$1" = "models" ] && printf '%s' '` + grokModels + `'`,
		"claude": "exit 0",
	})
	got := harness.ListModels(context.Background(), harness.Available())

	if want := []string{"gpt-6-luna", "gpt-6.2-sol"}; !reflect.DeepEqual(got[harness.Codex], want) {
		t.Errorf("codex models = %v, want the listed ones in the catalog's priority order %v", got[harness.Codex], want)
	}
	if want := []string{"grok-4.7", "grok-4.6", "composer-2.5"}; !reflect.DeepEqual(got[harness.Grok], want) {
		t.Errorf("grok models = %v, want the default first %v", got[harness.Grok], want)
	}
	if _, ok := got[harness.Claude]; ok {
		t.Errorf("claude has no model listing, so it must fall back to the suggested aliases, got %v", got[harness.Claude])
	}
}

func TestAHarnessThatCannotListItsModelsFallsBack(t *testing.T) {
	harnessDir(t, map[string]string{"codex": "exit 1", "grok": "echo 'not a model list'"})
	got := harness.ListModels(context.Background(), harness.Available())
	if len(got) != 0 {
		t.Fatalf("a failed or unreadable listing must leave the harness out so the caller falls back, got %v", got)
	}
}

func TestTheRecommendedModelIsAlwaysInTheFallbackList(t *testing.T) {
	for _, n := range harness.All {
		cheap := harness.CheapModel(n)
		found := false
		for _, m := range harness.SuggestedModels(n) {
			found = found || m == cheap
		}
		if cheap == "" || !found {
			t.Errorf("%s recommends %q, which its suggested list %v does not offer", n, cheap, harness.SuggestedModels(n))
		}
	}
}

func TestOnlyAGrokBinaryCountsAsGrok(t *testing.T) {
	harnessDir(t, map[string]string{"agent": "exit 0", "cursor-agent": "exit 0"})
	for _, a := range harness.Available() {
		if a.Name == harness.Grok && a.Present {
			t.Fatalf("grok was found as %s — `agent` and `cursor-agent` take Cursor's flags, not grok's", a.Bin)
		}
	}
}

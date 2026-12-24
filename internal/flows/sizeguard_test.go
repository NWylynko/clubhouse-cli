package flows_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

func TestASyncOverTheSizeLimitIsStoppedUntilForced(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cp := fakecontrol.Start(t)
	host, ana := newMachine(t, cp, "host"), newMachine(t, cp, "ana")
	repo := newRepo(t, map[string]string{"index.js": "console.log(1)\n"})

	pin, _ := share(t, host, repo)
	join(t, cp, host, ana, pin)

	work := ana.work(pin)
	big := filepath.Join(work, "Baked")
	if err := os.MkdirAll(big, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4001; i++ {
		if err := os.WriteFile(filepath.Join(big, fmt.Sprintf("chunk%04d.bin", i)), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(work, "game.txt"), "the game\n")

	out, err := ana.club(work, "sync", "--intent", "bake everything")
	if err == nil {
		t.Fatalf("a sync of 4002 new files went through instead of stopping:\n%s", out)
	}
	for _, want := range []string{"nothing was synced", "Baked/", "--force"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the refusal does not mention %q:\n%s", want, out)
		}
	}
	if mainHas(ctx, gitURL(cp, pin), work, "game.txt", "the game\n") {
		t.Fatalf("the refused sync still reached main:\n%s", out)
	}

	out = ana.mustClub(work, "sync", "--force", "--intent", "bake everything, on purpose")
	if !strings.Contains(out, "ok sync") {
		t.Fatalf("club sync --force did not report ok:\n%s", out)
	}
	waitFor(t, "the forced sync on the session's main", time.Minute, func() bool {
		return mainHas(ctx, gitURL(cp, pin), work, "Baked/chunk4000.bin", "x\n")
	})
}

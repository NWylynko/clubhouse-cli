package console_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/console"
)

func TestTheDashboardOffersBothWaysToJoin(t *testing.T) {
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick"})
	out := frame(m)
	for _, want := range []string{"club join kx7m2p", "curl -fsSL https://clubhouse.sh/kx7m2p | sh"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the dashboard header is missing %q:\n%s", want, out)
		}
	}
}

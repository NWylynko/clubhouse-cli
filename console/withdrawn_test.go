package console

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestAWithdrawnKnockRefreshesTheHostsPendingList(t *testing.T) {
	for _, kind := range []string{"member.knock", "member.declined", controlplane.EventMemberWithdrawn} {
		if !refreshesPending(kind) {
			t.Errorf("%s does not refresh the pending list, so its prompt outlives the request", kind)
		}
	}
}

func TestAWithdrawnKnockIsDescribedLikeADeclinedOne(t *testing.T) {
	got := describe(controlplane.Event{Kind: controlplane.EventMemberWithdrawn,
		Payload: map[string]any{"id": "m1", "name": "alice", "machine": "alice-mbp"}})
	if !strings.Contains(got, "alice") || !strings.Contains(got, "withdrawn") {
		t.Fatalf("describe(member.withdrawn) = %q", got)
	}
}

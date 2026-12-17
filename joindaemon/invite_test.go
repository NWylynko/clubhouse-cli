package joindaemon_test

import (
	"context"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func inviteClient(t *testing.T, cp *controlplane.Client, pin, name string) (memberID, secret string) {
	t.Helper()
	inv, err := cp.Invite(context.Background(), pin, controlplane.MemberJoinRequest{
		Name: name, Role: controlplane.RoleClient, Machine: name + "-machine",
	})
	if err != nil {
		t.Fatalf("invite %s: %v", name, err)
	}
	if inv.Secret == "" {
		t.Fatalf("invite %s returned no secret (is the name the host's own member?)", name)
	}
	return inv.MemberID, inv.Secret
}

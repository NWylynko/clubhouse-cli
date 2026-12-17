package hoststart_test

import (
	"testing"

	"github.com/nwylynko/clubhouse-cli/hoststart"
)

func TestLoopbackBindDoesNotEnableDirect(t *testing.T) {
	for _, bind := range []string{"", "loopback", "127.0.0.1"} {
		if hoststart.DirectIsPublishable(bind) {
			t.Fatalf("DirectIsPublishable(%q) = true — a loopback direct address must never be published", bind)
		}
	}
}

func TestAProvisionerCanSayThisMachineHasNoDirectAddress(t *testing.T) {
	t.Setenv("CLUB_ADVERTISE", "none")
	if hoststart.DirectIsPublishable("auto") {
		t.Fatal("DirectIsPublishable(\"auto\") = true with CLUB_ADVERTISE=none — the provisioner said this machine has no address a peer can dial")
	}
}

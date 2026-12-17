package devserver_test

import (
	"testing"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

func TestResolveLocalPortIsAlwaysTheConstant(t *testing.T) {
	t.Setenv("CLUB_"+"DEV_PORT", "4123")
	got, why := devserver.ResolveLocalPort()
	if got != devserver.DefaultPort {
		t.Fatalf("ResolveLocalPort = %d (%s), want DefaultPort %d — the env must not be read", got, why, devserver.DefaultPort)
	}
	if why != "" {
		t.Fatalf("constant resolution must not carry a reason: %q", why)
	}

	t.Setenv("CLUB_"+"DEV_PORT", "")
	got, why = devserver.ResolveLocalPort()
	if got != devserver.DefaultPort || why != "" {
		t.Fatalf("ResolveLocalPort = %d (%s), want %d", got, why, devserver.DefaultPort)
	}
}

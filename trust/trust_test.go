package trust_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/trust"
)

func TestLocalHostNeverExportsCredentials(t *testing.T) {
	b := trust.NewBroker(trust.LocalHost)
	defer b.Close()

	warn := b.WarnBeforeElect("alice", "claude")
	if !strings.Contains(warn, "election not needed") {
		t.Fatalf("want local no-op warning, got %q", warn)
	}

	_, err := b.Elect(trust.ElectRequest{Elector: "alice", Harness: "claude"})
	if err == nil {
		t.Fatal("election must be refused on local host")
	}
	if b.SecretExports() != 0 {
		t.Fatalf("secret export count = %d, want 0", b.SecretExports())
	}
	if b.Elector() != "" {
		t.Fatalf("local elect should not set elector, got %q", b.Elector())
	}
}

func TestCloudElectionWarnsAndIssuesLease(t *testing.T) {
	b := trust.NewBroker(trust.RemoteBox)
	defer b.Close()

	warn := b.WarnBeforeElect("alice", "claude")
	if !strings.Contains(warn, "someone else owns") {
		t.Fatalf("missing ownership warning: %q", warn)
	}

	lease, err := b.Elect(trust.ElectRequest{Elector: "alice", Harness: "claude", Model: "opus"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(lease.RunnerID, "sb_") {
		t.Fatalf("runner id=%q", lease.RunnerID)
	}
	if lease.Harness != "claude" || lease.Model != "opus" {
		t.Fatalf("lease=%+v", lease)
	}
	if strings.Contains(lease.RunnerID, "sk-") || looksLikeAPIKey(lease.RunnerID) {
		t.Fatalf("lease must not look like an API key: %q", lease.RunnerID)
	}
	if !strings.Contains(lease.Warning, "someone else owns") {
		t.Fatalf("lease missing warning: %q", lease.Warning)
	}
	if b.Elector() != "alice" || b.Harness() != "claude" {
		t.Fatalf("elector=%q harness=%q", b.Elector(), b.Harness())
	}
	if b.SecretExports() != 0 {
		t.Fatal("election must not count as secret export")
	}
	if !b.Active(lease.RunnerID) {
		t.Fatal("fresh lease should be active")
	}
}

func TestRevokeStopsRunnerAndBoxHoldsNoSecrets(t *testing.T) {
	b := trust.NewBroker(trust.RemoteBox)
	defer b.Close()

	forbidden := "sk-ant-DURABLE-SECRET-xyz"
	lease, err := b.Elect(trust.ElectRequest{Elector: "carol", Harness: "cursor"})
	if err != nil {
		t.Fatal(err)
	}

	box := t.TempDir()
	path, err := trust.InstallOnBox(box, lease)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(path)
	if strings.Contains(string(body), forbidden) {
		t.Fatalf("forbidden secret written to box: %s", body)
	}
	holds, err := trust.BoxHoldsSecret(box, forbidden)
	if err != nil || holds {
		t.Fatalf("box holds secret: holds=%v err=%v", holds, err)
	}
	auth, err := trust.LoadRunnerAuth(box)
	if err != nil || !auth.Active || auth.Elector != "carol" {
		t.Fatalf("auth=%+v err=%v", auth, err)
	}

	if !b.Revoke(lease.RunnerID) {
		t.Fatal("revoke failed")
	}
	if b.Active(lease.RunnerID) {
		t.Fatal("revoked runner still active")
	}
	if err := trust.DeactivateOnBox(box); err != nil {
		t.Fatal(err)
	}
	auth, _ = trust.LoadRunnerAuth(box)
	if auth.Active {
		t.Fatal("box marker still active after deactivate")
	}

	if err := trust.WipeBox(box); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(box, trust.RunnerFile)); !os.IsNotExist(err) {
		t.Fatalf("box runner file still present after wipe: %v", err)
	}
}

func TestReelectAndSelfElect(t *testing.T) {
	b := trust.NewBroker(trust.RemoteBox)
	defer b.Close()

	first, err := b.Elect(trust.ElectRequest{Elector: "alice", Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.Elect(trust.ElectRequest{Elector: "bob", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Elector() != "bob" || b.Harness() != "codex" {
		t.Fatalf("want bob/codex after re-elect, got %s/%s", b.Elector(), b.Harness())
	}
	if b.Active(first.RunnerID) {
		t.Fatal("old lease still active after re-election")
	}
	if !b.Active(second.RunnerID) {
		t.Fatal("new lease inactive")
	}

	if err := b.SelfElect("dave"); err != nil {
		t.Fatal(err)
	}
	if b.Kind != trust.LocalHost {
		t.Fatalf("kind=%s after self-elect", b.Kind)
	}
	if b.Elector() != "dave" {
		t.Fatalf("elector=%s", b.Elector())
	}
	_, err = b.Elect(trust.ElectRequest{Elector: "dave", Harness: "claude"})
	if err == nil {
		t.Fatal("elect after self-elect to local must refuse")
	}
}

func looksLikeAPIKey(s string) bool {
	return strings.HasPrefix(s, "sk-ant-") || (strings.HasPrefix(s, "sk-") && len(s) > 20)
}

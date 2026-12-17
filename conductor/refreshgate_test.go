package conductor_test

import (
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func pushedFrame() controlplane.SessionUpdate {
	return controlplane.SessionUpdate{
		Events: []controlplane.Event{{Seq: 1, Kind: controlplane.EventSyncPushed}},
	}
}

func TestARemoteConductorFetchesOnAPushNotOnEveryTick(t *testing.T) {
	frames := make(chan controlplane.SessionUpdate, 4)
	g := &conductor.RefreshGate{Remote: true, Floor: controlplane.RemoteConductorFloor, Frames: frames, StreamLive: func() bool { return true }}

	now := time.Now()
	if !g.Due(now) {
		t.Fatal("the first tick must fetch — the conductor has never looked")
	}
	for i := 1; i <= 4; i++ {
		if g.Due(now.Add(time.Duration(i) * 2 * time.Second)) {
			t.Fatalf("fetched again %ds in with no push and no floor elapsed", i*2)
		}
	}

	frames <- pushedFrame()
	if !g.Due(now.Add(9 * time.Second)) {
		t.Fatal("a sync.pushed frame must make the merge happen sooner")
	}
	if g.Due(now.Add(10 * time.Second)) {
		t.Fatal("one push is one fetch, not a latch that fetches forever")
	}
}

func TestTheFloorFetchesWithNoFrameAtAll(t *testing.T) {
	g := &conductor.RefreshGate{Remote: true, Floor: controlplane.RemoteConductorFloor, StreamLive: func() bool { return true }}
	now := time.Now()
	g.Due(now)

	if g.Due(now.Add(controlplane.RemoteConductorFloor - time.Second)) {
		t.Fatal("fetched inside the floor with no signal")
	}
	if !g.Due(now.Add(controlplane.RemoteConductorFloor + time.Millisecond)) {
		t.Fatal("the floor never fired — a dark control plane would stop merging entirely")
	}
}

func TestWithNoStreamTheFloorCollapsesToTheCycle(t *testing.T) {
	live := false
	g := &conductor.RefreshGate{Remote: true, Floor: controlplane.RemoteConductorFloor, StreamLive: func() bool { return live }}
	now := time.Now()
	g.Due(now)

	if !g.Due(now.Add(controlplane.MemberCycle + time.Millisecond)) {
		t.Fatalf("with no live stream the floor must collapse to MemberCycle (%s), not stay at %s",
			controlplane.MemberCycle, controlplane.RemoteConductorFloor)
	}
	live = true
	g.Due(now.Add(controlplane.MemberCycle + 2*time.Millisecond))
	if g.Due(now.Add(2*controlplane.MemberCycle + 3*time.Millisecond)) {
		t.Fatal("with the stream back the floor must return to RemoteConductorFloor")
	}
}

func TestALocalConductorIsNeverGated(t *testing.T) {
	g := &conductor.RefreshGate{Remote: false, Floor: controlplane.RemoteConductorFloor, StreamLive: func() bool { return true }}
	now := time.Now()
	for i := 0; i < 5; i++ {
		if !g.Due(now.Add(time.Duration(i) * 2 * time.Second)) {
			t.Fatalf("a local conductor was gated at tick %d", i)
		}
	}
}

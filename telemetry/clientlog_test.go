package telemetry_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

func TestASessionWritesItsOwnLogEvenWithTelemetryOff(t *testing.T) {
	home(t)
	prev := logx.SetOutput(&bytes.Buffer{})
	defer logx.SetOutput(prev)
	telemetry.ForgetIngestWarnings()

	telemetry.UseMember(telemetry.MemberConfig{PIN: "log001", MemberID: "m_1"})
	logx.New("merger").Infof("main advanced to %s", "abc1234")
	telemetry.StopMember()

	tail, err := session.ReadClientLogTail("log001", 0)
	if err != nil {
		t.Fatalf("no session log for an opted-out machine: %v", err)
	}
	if !strings.Contains(tail, "main advanced to abc1234") {
		t.Fatalf("the session log did not record the line:\n%s", tail)
	}
	if !strings.Contains(tail, "INFO") || !strings.Contains(tail, "merger") {
		t.Fatalf("the session log lost the level or component:\n%s", tail)
	}
	if _, err := os.Stat(session.ClientLogPath("log001")); err != nil {
		t.Fatalf("the log is not where report reads it: %v", err)
	}

	before, _ := session.ReadClientLogTail("log001", 0)
	logx.New("merger").Infof("after the session ended")
	after, _ := session.ReadClientLogTail("log001", 0)
	if before != after {
		t.Fatalf("the log kept growing after the session stopped:\n%s", after)
	}
}

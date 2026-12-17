package telemetry_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

func TestAnAbsentIngestIsReportedOncePerSession(t *testing.T) {
	var buf bytes.Buffer
	prev := logx.SetOutput(&buf)
	defer logx.SetOutput(prev)
	telemetry.ForgetIngestWarnings()

	for i := 0; i < 20; i++ {
		if got := telemetry.SessionIngest("adv002", ""); got != "" {
			t.Fatalf("resolved %q from an empty advertisement", got)
		}
	}
	if n := strings.Count(buf.String(), "adv002"); n != 1 {
		t.Fatalf("the missing ingest was reported %d times, want exactly 1:\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), "CLUB_TELEMETRY_ADVERTISE") {
		t.Fatalf("the reason does not name what an operator must set:\n%s", buf.String())
	}

	for i := 0; i < 5; i++ {
		telemetry.SessionIngest("adv003", "")
	}
	if n := strings.Count(buf.String(), "adv003"); n != 1 {
		t.Fatalf("a second session was reported %d times, want 1", n)
	}
}

func TestAnAdvertisedIngestResolvesWithoutComment(t *testing.T) {
	var buf bytes.Buffer
	prev := logx.SetOutput(&buf)
	defer logx.SetOutput(prev)
	telemetry.ForgetIngestWarnings()

	const url = "https://telemetry.example/v1/telemetry"
	for i := 0; i < 5; i++ {
		if got := telemetry.SessionIngest("adv004", url); got != url {
			t.Fatalf("SessionIngest = %q, want %q", got, url)
		}
	}
	if strings.Contains(buf.String(), "adv004") {
		t.Fatalf("a working ingest was commented on:\n%s", buf.String())
	}

	if got := telemetry.SessionIngest("adv005", "   "); got != "" {
		t.Fatalf("whitespace resolved to %q", got)
	}
}

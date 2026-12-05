package controlplane

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTheMirrorPayloadSchemaRefusesAnythingButTheReasonEnum(t *testing.T) {
	since := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC).Format(time.RFC3339)
	ok := []struct {
		kind string
		p    map[string]any
	}{
		{EventMirrorFailed, map[string]any{"reason": "auth_failed"}},
		{EventMirrorFailed, map[string]any{"reason": "no_token", "attempts": 1, "since": since}},
		{EventMirrorFailed, map[string]any{"reason": "network", "attempts": float64(4)}},
		{EventMirrorRecovered, map[string]any{}},
		{EventMirrorRecovered, map[string]any{"attempts": 3, "since": since}},
	}
	for _, c := range ok {
		if err := ValidateMirrorPayload(c.kind, c.p); err != nil {
			t.Errorf("%s %v refused: %v", c.kind, c.p, err)
		}
	}
	bad := []struct {
		kind string
		p    map[string]any
	}{
		{EventMirrorFailed, map[string]any{}},
		{EventMirrorFailed, map[string]any{"reason": "Authentication failed for https://x:ghp_abc@github.com/o/r.git"}},
		{EventMirrorFailed, map[string]any{"reason": "AUTH_FAILED"}},
		{EventMirrorFailed, map[string]any{"reason": 403}},
		{EventMirrorFailed, map[string]any{"reason": "auth_failed", "detail": "fatal: Authentication failed"}},
		{EventMirrorFailed, map[string]any{"reason": "auth_failed", "url": "https://github.com/o/r.git"}},
		{EventMirrorFailed, map[string]any{"reason": "auth_failed", "attempts": -1}},
		{EventMirrorFailed, map[string]any{"reason": "auth_failed", "attempts": 1.5}},
		{EventMirrorFailed, map[string]any{"reason": "auth_failed", "attempts": "3"}},
		{EventMirrorFailed, map[string]any{"reason": "auth_failed", "since": "yesterday"}},
		{EventMirrorFailed, map[string]any{"reason": "auth_failed", "since": since + strings.Repeat(" ", 50)}},
		{EventMirrorRecovered, map[string]any{"reason": "auth_failed"}},
		{EventMirrorRecovered, map[string]any{"error": "ok now"}},
		{"mirror.other", map[string]any{"reason": "auth_failed"}},
	}
	for _, c := range bad {
		err := ValidateMirrorPayload(c.kind, c.p)
		if err == nil || !errors.Is(err, ErrBadRequest) {
			t.Errorf("%s %v accepted (err=%v); the schema allows only the reason enum, attempts and since", c.kind, c.p, err)
		}
	}
	if _, err := MirrorFailedPayload(MirrorReason("token ghp_abc expired"), 1, time.Now()); err == nil {
		t.Error("MirrorFailedPayload built a payload from a reason outside the enum")
	}
}

func TestTheLatestMirrorEventDecidesWhetherTheMirrorIsFailing(t *testing.T) {
	failed, _ := MirrorFailedPayload(MirrorAuthFailed, 2, time.Now().Add(-time.Minute))
	recovered, _ := MirrorRecoveredPayload(2, time.Now().Add(-time.Minute))
	if _, ok := LatestMirrorState([]Event{{Kind: EventMergeApplied}}); ok {
		t.Fatal("a session with no mirror events has a mirror state")
	}
	st, ok := LatestMirrorState([]Event{{Kind: EventMirrorFailed, Payload: failed}, {Kind: EventMergeApplied}})
	if !ok || !st.Failing || st.Reason != MirrorAuthFailed || st.Attempts != 2 {
		t.Fatalf("after mirror.failed: %+v %v", st, ok)
	}
	if line := st.Line(time.Now()); !strings.Contains(line, "GITHUB_TOKEN") || !strings.Contains(line, "2 attempts") {
		t.Fatalf("the failing line does not explain the code: %q", line)
	}
	st, _ = LatestMirrorState([]Event{{Kind: EventMirrorFailed, Payload: failed}, {Kind: EventMirrorRecovered, Payload: recovered}})
	if st.Failing || st.Line(time.Now()) != "" {
		t.Fatalf("mirror.recovered did not clear the status: %+v", st)
	}
}

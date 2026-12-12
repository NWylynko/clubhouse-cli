package controlplane

import (
	"fmt"
	"math"
	"time"
)

const (
	EventMirrorFailed    = "mirror.failed"
	EventMirrorRecovered = "mirror.recovered"
)

// docs/what-is-recorded.md (in both repos) promises a mirror event carries one
// of these codes and never the token, credentials, error text or a URL.
type MirrorReason string

const (
	MirrorAuthFailed MirrorReason = "auth_failed"
	MirrorNoToken    MirrorReason = "no_token"
	MirrorNetwork    MirrorReason = "network"
	MirrorRejected   MirrorReason = "rejected"
	MirrorUnknown    MirrorReason = "unknown"
)

var MirrorReasons = []MirrorReason{MirrorAuthFailed, MirrorNoToken, MirrorNetwork, MirrorRejected, MirrorUnknown}

func (r MirrorReason) Valid() bool {
	for _, known := range MirrorReasons {
		if r == known {
			return true
		}
	}
	return false
}

func (r MirrorReason) Text() string {
	switch r {
	case MirrorAuthFailed:
		return "GitHub refused the mirror's token (GITHUB_TOKEN / GH_TOKEN needs push access to the repo)"
	case MirrorNoToken:
		return "paused: the member serving git has no GITHUB_TOKEN or GH_TOKEN"
	case MirrorNetwork:
		return "the mirror could not be reached; retrying"
	case MirrorRejected:
		return "the mirror rejected the push"
	default:
		return "the mirror push failed; retrying"
	}
}

const mirrorSinceMax = 40

func MirrorFailedPayload(reason MirrorReason, attempts int, since time.Time) (map[string]any, error) {
	if !reason.Valid() {
		return nil, fmt.Errorf("%w: %q is not a mirror reason", ErrBadRequest, reason)
	}
	p := map[string]any{"reason": string(reason)}
	addMirrorProgress(p, attempts, since)
	return p, ValidateMirrorPayload(EventMirrorFailed, p)
}

func MirrorRecoveredPayload(attempts int, since time.Time) (map[string]any, error) {
	p := map[string]any{}
	addMirrorProgress(p, attempts, since)
	return p, ValidateMirrorPayload(EventMirrorRecovered, p)
}

func addMirrorProgress(p map[string]any, attempts int, since time.Time) {
	if attempts > 0 {
		p["attempts"] = attempts
	}
	if !since.IsZero() {
		p["since"] = since.UTC().Format(time.RFC3339)
	}
}

func ValidateMirrorPayload(kind string, p map[string]any) error {
	allowed := map[string]bool{"attempts": true, "since": true}
	switch kind {
	case EventMirrorFailed:
		allowed["reason"] = true
	case EventMirrorRecovered:
	default:
		return fmt.Errorf("%w: %q is not a mirror event", ErrBadRequest, kind)
	}
	for k := range p {
		if !allowed[k] {
			return fmt.Errorf("%w: %s payload: unknown field %q", ErrBadRequest, kind, k)
		}
	}
	if kind == EventMirrorFailed {
		r, ok := p["reason"].(string)
		if !ok || !MirrorReason(r).Valid() {
			return fmt.Errorf("%w: %s payload: reason must be one of %v", ErrBadRequest, kind, MirrorReasons)
		}
	}
	if v, ok := p["attempts"]; ok {
		n, isNum := mirrorNumber(v)
		if !isNum || n < 0 || n != math.Trunc(n) {
			return fmt.Errorf("%w: %s payload: attempts must be a non-negative integer", ErrBadRequest, kind)
		}
	}
	if v, ok := p["since"]; ok {
		s, isStr := v.(string)
		if !isStr || len(s) > mirrorSinceMax {
			return fmt.Errorf("%w: %s payload: since must be an RFC 3339 timestamp", ErrBadRequest, kind)
		}
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			return fmt.Errorf("%w: %s payload: since must be an RFC 3339 timestamp", ErrBadRequest, kind)
		}
	}
	return nil
}

func mirrorNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

type MirrorState struct {
	Failing  bool
	Reason   MirrorReason
	Since    time.Time
	Attempts int
}

func LatestMirrorState(events []Event) (state MirrorState, ok bool) {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Kind != EventMirrorFailed && e.Kind != EventMirrorRecovered {
			continue
		}
		state.Failing = e.Kind == EventMirrorFailed
		if r, _ := e.Payload["reason"].(string); MirrorReason(r).Valid() {
			state.Reason = MirrorReason(r)
		} else if state.Failing {
			state.Reason = MirrorUnknown
		}
		if n, isNum := mirrorNumber(e.Payload["attempts"]); isNum {
			state.Attempts = int(n)
		}
		if s, _ := e.Payload["since"].(string); s != "" {
			state.Since, _ = time.Parse(time.RFC3339, s)
		}
		return state, true
	}
	return MirrorState{}, false
}

func (s MirrorState) Line(now time.Time) string {
	if !s.Failing {
		return ""
	}
	line := "mirror: " + s.Reason.Text()
	if !s.Since.IsZero() {
		d := max(now.Sub(s.Since).Round(time.Second), 0)
		line += " (failing for " + d.String()
		if s.Attempts > 1 {
			line += fmt.Sprintf(", %d attempts", s.Attempts)
		}
		line += ")"
	}
	return line
}

package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type knockStep func(w http.ResponseWriter)

func pendingThenDrop(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "event: pending\ndata: {\"memberId\":\"m1\",\"requestId\":\"r1\"}\n\n")
	w.(http.Flusher).Flush()
}

func pendingHoldThenDrop(hold time.Duration) knockStep {
	return func(w http.ResponseWriter) {
		pendingThenDrop(w)
		time.Sleep(hold)
	}
}

func decided(decision string) knockStep {
	return func(w http.ResponseWriter) {
		pendingThenDrop(w)
		event := "accepted"
		if decision != "accepted" {
			event = "declined"
		}
		b, _ := json.Marshal(RedeemResult{Decision: decision, MemberID: "m1", Secret: "s3cret", Message: "no thanks"})
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
	}
}

func status(code int, body string) knockStep {
	return func(w http.ResponseWriter) { http.Error(w, body, code) }
}

type door struct {
	mu       sync.Mutex
	steps    []knockStep
	requests []RedeemRequest
}

func (d *door) calls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.requests)
}

func newDoor(t *testing.T, steps ...knockStep) (*door, *Client) {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	min, max, budget := redeemRetryMin, redeemRetryMax, redeemReconnectFor
	redeemRetryMin, redeemRetryMax, redeemReconnectFor = 2*time.Millisecond, 10*time.Millisecond, 2*time.Second
	t.Cleanup(func() { redeemRetryMin, redeemRetryMax, redeemReconnectFor = min, max, budget })

	d := &door{steps: steps}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/ABC123/redeem" {
			http.NotFound(w, r)
			return
		}
		var req RedeemRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		d.mu.Lock()
		n := len(d.requests)
		d.requests = append(d.requests, req)
		step := d.steps[len(d.steps)-1]
		if n < len(d.steps) {
			step = d.steps[n]
		}
		d.mu.Unlock()
		step(w)
	}))
	t.Cleanup(srv.Close)
	return d, NewClient(srv.URL)
}

func knock(c *Client) (RedeemResult, error, int) { //nolint:staticcheck // the retry tests read all three together; the order does not reach callers
	pendings := 0
	res, err := c.Redeem(context.Background(), "ABC123", RedeemRequest{Name: "ann", RequestID: "r1"},
		func(RedeemPending) { pendings++ })
	return res, err, pendings
}

func TestARedeemStreamThatEndsMidWaitReconnectsAndKeepsWaiting(t *testing.T) {
	d, c := newDoor(t, pendingThenDrop, pendingThenDrop, decided("accepted"))
	res, err, pendings := knock(c)
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if res.Decision != "accepted" || res.MemberID != "m1" {
		t.Fatalf("Redeem = %+v, want accepted m1", res)
	}
	if d.calls() != 3 || pendings != 3 {
		t.Fatalf("calls=%d pendings=%d, want 3 and 3", d.calls(), pendings)
	}
	for i, r := range d.requests {
		if r.RequestID != "r1" {
			t.Fatalf("reconnect %d knocked with request %q, want the same r1", i, r.RequestID)
		}
	}
}

func TestARedeemReconnectRidesOutTheControlPlaneBeingDown(t *testing.T) {
	d, c := newDoor(t, pendingThenDrop, status(502, "bad gateway"), status(503, "draining"),
		status(500, "db"), decided("accepted"))
	if _, err, _ := knock(c); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if d.calls() != 5 {
		t.Fatalf("calls=%d, want 5", d.calls())
	}
}

func TestARedeemReconnectHonoursARateLimit(t *testing.T) {
	d, c := newDoor(t, pendingThenDrop, func(w http.ResponseWriter) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}, decided("accepted"))
	start := time.Now()
	if _, err, _ := knock(c); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if took := time.Since(start); took < time.Second {
		t.Fatalf("reconnected %v after a Retry-After of 1s", took)
	}
	if d.calls() != 3 {
		t.Fatalf("calls=%d, want 3", d.calls())
	}
}

func TestATerminalRedeemOutcomeAfterAReconnectEndsTheWait(t *testing.T) {
	cases := []struct {
		name string
		step knockStep
		want error
	}{
		{"declined", decided("declined"), ErrDeclined},
		{"pin gone", status(404, "unknown or expired pin"), ErrNoSession},
		{"door closed", status(404, "door closed"), ErrDoorClosed},
		{"knock spent", status(409, "already decided"), ErrKnockSpent},
		{"upgrade", status(426, "upgrade"), ErrUpgradeRequired},
		{"bad request", status(400, "bad"), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, c := newDoor(t, pendingThenDrop, tc.step, decided("accepted"))
			_, err, _ := knock(c)
			if err == nil {
				t.Fatal("Redeem succeeded, want the terminal outcome")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("Redeem err = %v, want %v", err, tc.want)
			}
			if d.calls() != 2 {
				t.Fatalf("calls=%d, want 2: a terminal outcome was retried", d.calls())
			}
		})
	}
}

func TestCancellingARedeemEndsTheWaitWhileReconnecting(t *testing.T) {
	_, c := newDoor(t, status(503, "draining"))
	redeemRetryMin, redeemRetryMax = 50*time.Millisecond, 50*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Redeem(ctx, "ABC123", RedeemRequest{RequestID: "r1"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Redeem err = %v, want the context's error", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Redeem took %v to notice its context ended", took)
	}
}

func TestARedeemGivesUpWhenTheControlPlaneStaysUnreachable(t *testing.T) {
	d, c := newDoor(t, status(503, "draining"))
	redeemReconnectFor = 150 * time.Millisecond
	start := time.Now()
	_, err, _ := knock(c)
	if err == nil {
		t.Fatal("Redeem succeeded against a control plane that never answered")
	}
	if took := time.Since(start); took < 150*time.Millisecond || took > 2*time.Second {
		t.Fatalf("Redeem gave up after %v, want just past the 150ms budget", took)
	}
	if d.calls() < 3 {
		t.Fatalf("calls=%d, want several reconnects inside the budget", d.calls())
	}
}

func TestEveryPendingResetsTheRedeemReconnectBudget(t *testing.T) {
	hold := pendingHoldThenDrop(60 * time.Millisecond)
	_, c := newDoor(t, hold, hold, hold, hold, hold, decided("accepted"))
	redeemReconnectFor = 100 * time.Millisecond
	if _, err, _ := knock(c); err != nil {
		t.Fatalf("Redeem gave up although every reconnect reached the control plane: %v", err)
	}
}

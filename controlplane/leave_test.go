package controlplane

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestLeaveRetriesOnlyAFailureThatMayPass(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		retries bool
		wantErr bool
	}{
		{"left", http.StatusNoContent, false, false},
		{"already out, or the session has ended", http.StatusUnauthorized, false, false},
		{"no such member or session", http.StatusNotFound, false, false},
		{"another member's credential", http.StatusForbidden, false, true},
		{"club too old", http.StatusUpgradeRequired, false, true},
		{"server error", http.StatusInternalServerError, true, true},
		{"bad gateway", http.StatusBadGateway, true, true},
		{"rate limited", http.StatusTooManyRequests, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(tc.status)
			}))
			t.Cleanup(srv.Close)

			err := NewClient(srv.URL).Leave(context.Background(), "leave1", "m_1")
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, want an error: %v", err, tc.wantErr)
			}
			if n := calls.Load(); (n > 1) != tc.retries {
				t.Errorf("asked %d times, want retries: %v", n, tc.retries)
			}
		})
	}
}

func TestLeaveDoesNotStartOverAfterASlowFailure(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		time.Sleep(leaveRetryFor + 200*time.Millisecond)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	if err := NewClient(srv.URL).Leave(context.Background(), "leave1", "m_1"); err == nil {
		t.Error("the failure was dropped")
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("asked %d times, want once: the time for retries was already used", n)
	}
}

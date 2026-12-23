package gitserver

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	pausePath = "/pause-writes"
	// ClaimWithin has to end before PauseFor does: a host that resumes while a
	// takeover can still be claimed would accept writes the new host never sees.
	ClaimWithin = 20 * time.Second
	PauseFor    = 30 * time.Second
	pauseWait   = 10 * time.Second
)

// Vars so tests need not wait them out.
var (
	pauseFor   = PauseFor
	stillEvery = 5 * time.Second
)

var ErrCannotPause = errors.New("the club serving this session's git can't pause writes")

type pauseState struct {
	token string
	end   context.CancelFunc
}

// AllowPause lets a takeover pause writes here. stillHolds has to ask the
// control plane: it decides whether an abandoned pause may end.
func (s *Server) AllowPause(stillHolds func(ctx context.Context) bool) {
	s.writes.Lock()
	defer s.writes.Unlock()
	s.stillHolds = stillHolds
}

// BeginWrite brackets every write to Bare, including those that skip the git
// server. It refuses while writes are paused.
func (s *Server) BeginWrite() (end func(), ok bool) {
	s.writes.RLock()
	if s.paused != nil {
		s.writes.RUnlock()
		return nil, false
	}
	return s.writes.RUnlock, true
}

func (s *Server) pause(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.writes.RLock()
		defer s.writes.RUnlock()
	case http.MethodPost, http.MethodDelete:
		s.writes.Lock()
		defer s.writes.Unlock()
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if s.stillHolds == nil {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodPost:
		if r.Context().Err() != nil {
			return
		}
		if s.paused != nil {
			http.Error(w, "this session's git is already moving to another machine", http.StatusConflict)
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.paused = &pauseState{token: rand.Text(), end: cancel}
		go s.resumeIfAbandoned(ctx, s.paused, s.stillHolds)
		_, _ = io.WriteString(w, s.paused.token)
		return
	case http.MethodDelete:
		if s.paused == nil || s.paused.token != r.URL.Query().Get("token") {
			http.Error(w, "that pause is over", http.StatusConflict)
			return
		}
		s.paused.end()
		s.paused = nil
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resumeIfAbandoned(ctx context.Context, p *pauseState, stillHolds func(context.Context) bool) {
	defer p.end()
	closing := s.closingCh()
	for wait := pauseFor; ; wait = stillEvery {
		select {
		case <-ctx.Done():
			return
		case <-closing:
			return
		case <-time.After(wait):
		}
		if !stillHolds(ctx) {
			continue
		}
		s.writes.Lock()
		if s.paused == p {
			s.paused = nil
		}
		s.writes.Unlock()
		return
	}
}

// CanPause returns ErrCannotPause when the club serving gitURL has no pause.
func CanPause(ctx context.Context, gitURL string) error {
	_, err := callPause(ctx, http.MethodGet, gitURL, "")
	return err
}

func PauseWrites(ctx context.Context, gitURL string) (token string, err error) {
	return callPause(ctx, http.MethodPost, gitURL, "")
}

func ResumeWrites(ctx context.Context, gitURL, token string) error {
	_, err := callPause(ctx, http.MethodDelete, gitURL, "?token="+token)
	return err
}

func callPause(ctx context.Context, method, gitURL, query string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, pauseWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(gitURL, "/")+pausePath+query, nil)
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<10))
	if err != nil {
		return "", err
	}
	body := strings.TrimSpace(string(b))
	switch res.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return body, nil
	case http.StatusNotFound:
		return "", ErrCannotPause
	}
	return "", fmt.Errorf("the machine serving git answered %d: %s", res.StatusCode, body)
}

package account

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

const refreshMargin = time.Minute

type Session struct {
	client *controlplane.Client
	store  store

	mu        sync.Mutex
	access    string
	accessExp time.Time
}

func Open(c *controlplane.Client) *Session {
	return &Session{client: c, store: store{control: c.Base}}
}

func (s *Session) Status() (Saved, string, bool) {
	v, kind, err := s.store.load()
	return v, kind, err == nil
}

func (s *Session) save(tok controlplane.TokenResponse) (string, error) {
	kind, err := s.store.save(Saved{Refresh: tok.RefreshToken, AccountID: tok.AccountID, DeviceID: tok.DeviceID})
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.access, s.accessExp = tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second)
	s.mu.Unlock()
	return kind, nil
}

func (s *Session) AccessToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.access != "" && time.Until(s.accessExp) > refreshMargin {
		return s.access, nil
	}
	unlock, err := s.store.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	saved, _, err := s.store.load()
	if err != nil {
		return "", controlplane.ErrAccountRequired
	}
	tok, err := s.client.Token(ctx, controlplane.TokenRequest{
		GrantType: controlplane.GrantRefreshToken, RefreshToken: saved.Refresh,
	})
	if errors.Is(err, controlplane.ErrInvalidGrant) {
		s.store.remove()
		return "", controlplane.ErrAccountRequired
	}
	if err != nil {
		return "", err
	}
	if _, err := s.store.save(Saved{Refresh: tok.RefreshToken, AccountID: tok.AccountID, DeviceID: tok.DeviceID}); err != nil {
		return "", err
	}
	s.access, s.accessExp = tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second)
	return s.access, nil
}

func (s *Session) Logout(ctx context.Context) error {
	saved, _, err := s.store.load()
	if err != nil {
		return ErrNotSignedIn
	}
	err = s.client.Logout(ctx, saved.Refresh)
	if err != nil && !errors.Is(err, controlplane.ErrBadRequest) {
		return err
	}
	s.store.remove()
	s.mu.Lock()
	s.access, s.accessExp = "", time.Time{}
	s.mu.Unlock()
	return nil
}

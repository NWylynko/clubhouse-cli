package account

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

const refreshMargin = time.Minute

// Session keeps the access token in memory only. The refresh token lives in
// the keychain or the 0600 file, and every refresh runs under a lock file so
// two processes never present the same one (the server revokes the device on
// reuse).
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

func (s *Session) save(tok controlplane.TokenResponse, displayName string) (string, error) {
	kind, err := s.store.save(Saved{Refresh: tok.RefreshToken, AccountID: tok.AccountID, DeviceID: tok.DeviceID, DisplayName: displayName})
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.access, s.accessExp = tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second)
	s.mu.Unlock()
	return kind, nil
}

// AccessToken returns ErrNotSignedIn when this machine has no sign-in, or the
// server no longer accepts it (the local copy is then deleted).
func (s *Session) AccessToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.access != "" && time.Until(s.accessExp) > refreshMargin {
		return s.access, nil
	}
	if _, _, err := s.store.load(); err != nil {
		return "", ErrNotSignedIn
	}
	unlock, err := s.store.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	saved, _, err := s.store.load()
	if err != nil {
		return "", ErrNotSignedIn
	}
	tok, err := s.client.Token(ctx, controlplane.TokenRequest{
		GrantType: controlplane.GrantRefreshToken, RefreshToken: saved.Refresh,
	})
	if errors.Is(err, controlplane.ErrInvalidGrant) {
		s.store.remove()
		return "", ErrNotSignedIn
	}
	if err != nil {
		return "", err
	}
	saved.Refresh, saved.AccountID, saved.DeviceID = tok.RefreshToken, tok.AccountID, tok.DeviceID
	if _, err := s.store.save(saved); err != nil {
		return "", err
	}
	s.access, s.accessExp = tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second)
	return s.access, nil
}

// Hook is what controlplane.Client.Account takes: a sign-in that is missing,
// revoked or unreachable sends no account header and never fails the call.
func (s *Session) Hook() func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if _, _, ok := s.Status(); !ok {
			return "", nil
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		tok, err := s.AccessToken(ctx)
		if err != nil {
			return "", nil
		}
		return tok, nil
	}
}

func (s *Session) WhoAmI(ctx context.Context) (controlplane.WhoAmI, error) {
	tok, err := s.AccessToken(ctx)
	if err != nil {
		return controlplane.WhoAmI{}, err
	}
	who, err := s.client.WhoAmI(ctx, tok)
	if errors.Is(err, controlplane.ErrNotSignedIn) {
		return who, ErrNotSignedIn
	}
	if err != nil {
		return who, err
	}
	if saved, _, err := s.store.load(); err == nil && saved.DisplayName != who.DisplayName {
		saved.DisplayName = who.DisplayName
		_, _ = s.store.save(saved)
	}
	return who, nil
}

var ErrLogoutUnreachable = errors.New("the control plane could not be reached, so this machine's sign-in was NOT revoked and is still saved here")

// Logout revokes on the server first; the local copy goes only once the server
// has revoked it, or says it was already gone.
func (s *Session) Logout(ctx context.Context) error {
	saved, _, err := s.store.load()
	if err != nil {
		return ErrNotSignedIn
	}
	err = s.client.Logout(ctx, saved.Refresh)
	switch {
	case err == nil, errors.Is(err, controlplane.ErrInvalidGrant):
	case errors.Is(err, controlplane.ErrUnavailable):
		return ErrLogoutUnreachable
	default:
		return err
	}
	s.store.remove()
	s.mu.Lock()
	s.access, s.accessExp = "", time.Time{}
	s.mu.Unlock()
	return nil
}

package account

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/zalando/go-keyring"
)

const keyringService = "clubhouse"

const (
	StoreKeychain = "keychain"
	StoreFile     = "file"
)

var ErrNotSignedIn = errors.New("not signed in")

type Saved struct {
	Refresh     string `json:"refresh_token"`
	AccountID   string `json:"account_id"`
	DeviceID    string `json:"device_id"`
	DisplayName string `json:"display_name,omitempty"`
}

var keychain = struct {
	Get    func(service, user string) (string, error)
	Set    func(service, user, secret string) error
	Delete func(service, user string) error
}{keyring.Get, keyring.Set, keyring.Delete}

type store struct{ control string }

func Dir() string { return filepath.Join(session.Home(), "auth") }

func (s store) file() string {
	sum := sha256.Sum256([]byte(s.control))
	return filepath.Join(Dir(), hex.EncodeToString(sum[:8])+".json")
}

func (s store) marker() string { return s.file() + ".keychain" }

// The keychain is consulted only when this computer saved there, so a computer
// that never signed in never touches it.
func (s store) load() (Saved, string, error) {
	var v Saved
	if b, err := os.ReadFile(s.file()); err == nil {
		if json.Unmarshal(b, &v) != nil || v.Refresh == "" {
			return Saved{}, StoreFile, ErrNotSignedIn
		}
		return v, StoreFile, nil
	}
	if _, err := os.Stat(s.marker()); err != nil {
		return Saved{}, "", ErrNotSignedIn
	}
	raw, err := keychain.Get(keyringService, s.control)
	if err != nil {
		return Saved{}, StoreKeychain, ErrNotSignedIn
	}
	if json.Unmarshal([]byte(raw), &v) != nil || v.Refresh == "" {
		return Saved{}, StoreKeychain, ErrNotSignedIn
	}
	return v, StoreKeychain, nil
}

func (s store) save(v Saved) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if err := keychain.Set(keyringService, s.control, string(b)); err == nil {
		if err := writeFileAtomic(s.marker(), []byte(StoreKeychain+"\n")); err != nil {
			_ = keychain.Delete(keyringService, s.control)
			return "", err
		}
		_ = os.Remove(s.file())
		return StoreKeychain, nil
	}
	if err := writeFileAtomic(s.file(), b); err != nil {
		return "", fmt.Errorf("no keychain is available and the fallback file could not be written: %w", err)
	}
	_ = os.Remove(s.marker())
	return StoreFile, nil
}

func (s store) remove() {
	if _, err := os.Stat(s.marker()); err == nil {
		_ = keychain.Delete(keyringService, s.control)
	}
	_ = os.Remove(s.file())
	_ = os.Remove(s.marker())
}

func writeFileAtomic(path string, b []byte) error {
	d := filepath.Dir(path)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(d, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(d, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) //nolint:errcheck // best-effort removal of a temp path
	if err := f.Chmod(0o600); err != nil {
		f.Close() //nolint:errcheck // already returning the earlier error
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close() //nolint:errcheck // already returning the earlier error
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close() //nolint:errcheck // already returning the earlier error
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

const (
	lockWait  = 20 * time.Second
	lockStale = time.Minute
)

func (s store) lock() (func(), error) {
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return nil, err
	}
	path := s.file() + ".lock"
	deadline := time.Now().Add(lockWait)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close() //nolint:errcheck // the file is created only to reserve a name
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) > lockStale {
			_ = os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another club is refreshing this machine's sign-in (lock %s)", path)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

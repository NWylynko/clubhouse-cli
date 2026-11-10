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
	Refresh   string `json:"refresh_token"`
	AccountID string `json:"account_id"`
	DeviceID  string `json:"device_id"`
}

type store struct {
	control string
}

func dir() string { return filepath.Join(session.Home(), "account") }

func (s store) file() string {
	sum := sha256.Sum256([]byte(s.control))
	return filepath.Join(dir(), hex.EncodeToString(sum[:8])+".json")
}

func (s store) load() (Saved, string, error) {
	var v Saved
	raw, err := keyring.Get(keyringService, s.control)
	if err == nil {
		if err := json.Unmarshal([]byte(raw), &v); err != nil || v.Refresh == "" {
			return Saved{}, StoreKeychain, ErrNotSignedIn
		}
		return v, StoreKeychain, nil
	}
	b, ferr := os.ReadFile(s.file())
	if ferr != nil {
		return Saved{}, s.preferred(), ErrNotSignedIn
	}
	if err := json.Unmarshal(b, &v); err != nil || v.Refresh == "" {
		return Saved{}, StoreFile, ErrNotSignedIn
	}
	return v, StoreFile, nil
}

func (s store) preferred() string {
	if _, err := keyring.Get(keyringService, s.control); err == nil || errors.Is(err, keyring.ErrNotFound) {
		return StoreKeychain
	}
	return StoreFile
}

func (s store) save(v Saved) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if err := keyring.Set(keyringService, s.control, string(b)); err == nil {
		_ = os.Remove(s.file())
		return StoreKeychain, nil
	}
	if err := writeFileAtomic(s.file(), b); err != nil {
		return "", fmt.Errorf("no keychain is available and the fallback file could not be written: %w", err)
	}
	return StoreFile, nil
}

func (s store) remove() {
	_ = keyring.Delete(keyringService, s.control)
	_ = os.Remove(s.file())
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
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

const (
	lockWait  = 15 * time.Second
	lockStale = 60 * time.Second
)

func (s store) lock() (func(), error) {
	if err := os.MkdirAll(dir(), 0o700); err != nil {
		return nil, err
	}
	path := s.file() + ".lock"
	deadline := time.Now().Add(lockWait)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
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
			return nil, fmt.Errorf("another club is refreshing the sign-in (lock %s)", path)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

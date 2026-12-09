package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type Demo struct {
	By    string    `json:"by,omitempty"`
	Since time.Time `json:"since"`
}

func (p Paths) Demo() string { return filepath.Join(p.Root, "demo.json") }

func RecordDemo(pin string, d *Demo) error {
	path := ForPin(pin).Demo()
	if _, err := os.Stat(ForPin(pin).Root); err != nil {
		return nil
	}
	if d == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if cur, ok := ReadDemo(pin); ok && cur == *d {
		return nil
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ReadDemo(pin string) (Demo, bool) {
	b, err := os.ReadFile(ForPin(pin).Demo())
	if err != nil {
		return Demo{}, false
	}
	var d Demo
	if json.Unmarshal(b, &d) != nil {
		return Demo{}, false
	}
	return d, true
}

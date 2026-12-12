package session

import (
	"fmt"
	"os"
	"path/filepath"
)

const (
	legacyCanonical    = "canonical"
	legacyCanonicalNew = "canonical-new"
	legacyMirror       = "mirror"
	legacyReplica      = "replica"
	legacyBare         = "bare.git"
)

func IsBareRepo(dir string) bool {
	if dir == "" {
		return false
	}
	for _, name := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

func HasLegacyLayout(pin string) bool {
	root := ForPin(pin).Root
	for _, name := range []string{legacyCanonical, legacyCanonicalNew, legacyMirror, legacyReplica} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			return true
		}
	}
	return false
}

func MigrateLayout(pin string) (bool, error) {
	p := ForPin(pin)
	if !HasLegacyLayout(pin) {
		return false, nil
	}
	candidates := []string{
		filepath.Join(p.Root, legacyCanonical, legacyBare),
		filepath.Join(p.Root, legacyCanonicalNew, legacyBare),
		filepath.Join(p.Root, legacyMirror),
	}
	if !IsBareRepo(p.Main) {
		if _, err := os.Stat(p.Main); err == nil {
			return false, fmt.Errorf("%s exists but is not a copy of the session's main branch — move it aside, then join again", p.Main)
		}
		moved := false
		for _, c := range candidates {
			if !IsBareRepo(c) {
				continue
			}
			if err := os.Rename(c, p.Main); err != nil {
				return false, fmt.Errorf("move %s to %s: %w", c, p.Main, err)
			}
			moved = true
			break
		}
		if !moved {
			return false, fmt.Errorf("session %s on this machine was written by an older club and has no copy of main to keep — "+
				"copy anything you need out of %s, remove %s, then join again", pin, p.Work, p.Root)
		}
	}
	for _, name := range []string{legacyMirror, legacyCanonical, legacyCanonicalNew, legacyReplica} {
		if err := os.RemoveAll(filepath.Join(p.Root, name)); err != nil {
			return true, fmt.Errorf("remove the old %s/ folder in %s: %w", name, p.Root, err)
		}
	}
	return true, nil
}

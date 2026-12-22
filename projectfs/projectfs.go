package projectfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var ErrRefused = errors.New("club only reads and writes files inside the project folder, outside .git")

type RefusedError struct {
	Path   string
	Reason string
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("refusing %q: %s", e.Path, e.Reason)
}

func (e *RefusedError) Unwrap() error { return ErrRefused }

func clean(rel string) (string, error) {
	if !filepath.IsLocal(rel) {
		return "", &RefusedError{rel, "not a path inside the project"}
	}
	c := filepath.Clean(rel)
	if c == "." {
		return "", &RefusedError{rel, "not a file in the project"}
	}
	for _, part := range strings.Split(filepath.ToSlash(c), "/") {
		if strings.EqualFold(part, ".git") {
			return "", &RefusedError{rel, "inside .git"}
		}
	}
	return c, nil
}

func resolve(dir, rel, c string) (string, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	p, rest := filepath.Join(root, c), ""
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			inside, err := filepath.Rel(root, filepath.Join(real, rest))
			if err != nil {
				return "", err
			}
			if inside == "." {
				return "", &RefusedError{rel, "not a file in the project"}
			}
			if _, err := clean(inside); err != nil {
				return "", &RefusedError{rel, "it links outside the project or into .git"}
			}
			return inside, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if _, lerr := os.Lstat(p); lerr == nil {
			return "", &RefusedError{rel, "it goes through a broken link"}
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = filepath.Dir(p)
	}
}

func open(dir, rel string) (*os.Root, string, error) {
	return openAt(dir, rel, true)
}

func openAt(dir, rel string, followLast bool) (*os.Root, string, error) {
	c, err := clean(rel)
	if err != nil {
		return nil, "", err
	}
	inside, err := resolve(dir, rel, c)
	if err != nil {
		return nil, "", err
	}
	if !followLast {
		inside = filepath.Base(c)
		if parent := filepath.Dir(c); parent != "." {
			p, err := resolve(dir, rel, parent)
			if err != nil {
				return nil, "", err
			}
			inside = filepath.Join(p, inside)
		}
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "", err
	}
	return r, inside, nil
}

func Check(dir, rel string) error {
	r, _, err := open(dir, rel)
	if err != nil {
		return err
	}
	return r.Close()
}

func ReadFile(dir, rel string) ([]byte, error) {
	r, c, err := open(dir, rel)
	if err != nil {
		return nil, err
	}
	defer r.Close() //nolint:errcheck // read-only handle
	st, err := r.Stat(c)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, &RefusedError{rel, "not an ordinary file"}
	}
	return r.ReadFile(c)
}

func WriteFile(dir, rel string, data []byte) error {
	r, c, err := open(dir, rel)
	if err != nil {
		return err
	}
	defer r.Close() //nolint:errcheck // the write's own error is returned
	if parent := filepath.Dir(c); parent != "." {
		if err := r.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	return r.WriteFile(c, data, 0o644)
}

func Remove(dir, rel string) error {
	r, c, err := openAt(dir, rel, false)
	if err != nil {
		return err
	}
	defer r.Close() //nolint:errcheck // the remove's own error is returned
	return r.Remove(c)
}

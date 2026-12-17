package git

import (
	"archive/tar"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ulikunitz/xz"
)

const completeMarker = ".clubhouse-git-ok"

func complete(dest string) bool {
	_, err := os.Stat(filepath.Join(dest, completeMarker))
	return err == nil
}

func ExtractArchive(archive []byte, dest string) error {
	if complete(dest) {
		return nil
	}
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "git-extract-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // best-effort removal of a temp path

	xr, err := xz.NewReader(newBytesReader(archive))
	if err != nil {
		return fmt.Errorf("xz: %w", err)
	}
	if err := untarStripRoot(xr, tmp); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, completeMarker), []byte(Version+"\n"), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err == nil || complete(dest) {
		return nil
	}
	stale, err := os.MkdirTemp(parent, "git-stale-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stale) //nolint:errcheck // best-effort removal of a temp path
	if err := os.Rename(dest, filepath.Join(stale, "old")); err != nil && !os.IsNotExist(err) {
		if complete(dest) {
			return nil
		}
		return err
	}
	if err := os.Rename(tmp, dest); err != nil && !complete(dest) {
		return err
	}
	return nil
}

func untarStripRoot(r io.Reader, dest string) error {
	tr := tar.NewReader(r)
	var root string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(hdr.Name)
		if name == "." || name == ".." {
			continue
		}
		parts := strings.SplitN(name, string(os.PathSeparator), 2)
		if root == "" {
			root = parts[0]
		}
		rel := name
		if strings.HasPrefix(name, root+string(os.PathSeparator)) {
			rel = strings.TrimPrefix(name, root+string(os.PathSeparator))
		} else if name == root {
			continue
		}
		if rel == "" || rel == "." {
			continue
		}
		target := filepath.Join(dest, rel)
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) && target != filepath.Clean(dest) {
			return fmt.Errorf("tar path escapes dest: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)|0o200)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close() //nolint:errcheck // already returning the earlier error
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			if err := os.Chmod(target, os.FileMode(hdr.Mode)&0o777); err != nil {
				return err
			}
		case tar.TypeSymlink:
			resolved := hdr.Linkname
			if !filepath.IsAbs(resolved) {
				resolved = filepath.Join(filepath.Dir(target), resolved)
			}
			resolved = filepath.Clean(resolved)
			if !strings.HasPrefix(resolved, filepath.Clean(dest)+string(os.PathSeparator)) {
				return fmt.Errorf("tar symlink escapes dest: %s -> %s", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		default:
		}
	}
}

type bytesReader struct {
	b []byte
	i int
}

func newBytesReader(b []byte) *bytesReader { return &bytesReader{b: b} }

func (r *bytesReader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

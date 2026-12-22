package sandbox

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type Package struct {
	Name      string
	Version   string
	Integrity string
	Tarball   string
}

// The lock of @anthropic-ai/sandbox-runtime at SrtVersion, as npm resolved it
// (`npm install --package-lock-only`): every package, its exact version and
// the registry's own sha512 integrity.
var pinned = []Package{
	{"@anthropic-ai/sandbox-runtime", SrtVersion, "sha512-uwaZWMpoaZ8mqIsbCRwtsTMFi1eXcuKSZryjijvej63jb8y934KE3B9VMIAUZkpQOV2YECVjeJWNJccd5yz0Og==",
		"https://registry.npmjs.org/@anthropic-ai/sandbox-runtime/-/sandbox-runtime-" + SrtVersion + ".tgz"},
	{"@pondwader/socks5-server", "1.0.10", "sha512-bQY06wzzR8D2+vVCUoBsr5QS2U6UgPUQRmErNwtsuI6vLcyRKkafjkr3KxbtGFf9aBBIV2mcvlsKD1UYaIV+sg==",
		"https://registry.npmjs.org/@pondwader/socks5-server/-/socks5-server-1.0.10.tgz"},
	{"commander", "12.1.0", "sha512-Vw8qHK3bZM9y/P10u3Vib8o/DdkvA2OtPtZvD871QKjy74Wj1WSKFILMPRPSdUSx5RFK1arlJzEtA4PkFgnbuA==",
		"https://registry.npmjs.org/commander/-/commander-12.1.0.tgz"},
	{"node-forge", "1.4.5", "sha512-z5BfO63F15VDXH2JaidFCClCyILPNIKoy1IewBTLXecAmQGNsSGbepQR+jOpam3QXvs94vj1VP6j6i4QtOojmA==",
		"https://registry.npmjs.org/node-forge/-/node-forge-1.4.5.tgz"},
	{"zod", "3.25.76", "sha512-gzUt/qt81nXsFGKIFcC3YnfEAx5NkunCfnDlvuBSSFS02bcXu4Lmea0AFIUwbLWxWPx3d9p8S5QoaujKcNQxcQ==",
		"https://registry.npmjs.org/zod/-/zod-3.25.76.tgz"},
}

const (
	srtPackageName = "@anthropic-ai/sandbox-runtime"
	srtBinTarget   = "../@anthropic-ai/sandbox-runtime/dist/cli.js"
	maxTarball     = 64 << 20
)

func PinnedPackages() []Package { return slices.Clone(pinned) }

func pinnedBin(dir string) string { return filepath.Join(dir, "node_modules", ".bin", "srt") }

func tarballFile(dir string, p Package) string {
	return filepath.Join(dir, ".tarballs", strings.NewReplacer("@", "", "/", "-").Replace(p.Name)+"-"+p.Version+".tgz")
}

var installMu sync.Mutex

func Ensure(ctx context.Context, clubHome string) error {
	installMu.Lock()
	defer installMu.Unlock()
	if Verify(clubHome) == nil {
		return nil
	}
	return install(ctx, clubHome)
}

func Install(ctx context.Context, clubHome string) error {
	installMu.Lock()
	defer installMu.Unlock()
	return install(ctx, clubHome)
}

func install(ctx context.Context, clubHome string) error {
	final := ToolDir(clubHome)
	parent := filepath.Dir(final)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	sweepStaleInstalls(parent)
	stage, err := os.MkdirTemp(parent, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage) //nolint:errcheck // gone after a successful rename; a failed install leaves only this temp folder
	for _, p := range pinned {
		b, err := fetch(ctx, p.Tarball)
		if err != nil {
			return fmt.Errorf("download %s@%s: %w", p.Name, p.Version, err)
		}
		if got := integrityOf(b); got != p.Integrity {
			return fmt.Errorf("%s@%s failed its integrity check: the download is %s, club pins %s", p.Name, p.Version, got, p.Integrity)
		}
		if err := os.MkdirAll(filepath.Dir(tarballFile(stage, p)), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(tarballFile(stage, p), b, 0o644); err != nil {
			return err
		}
		files, err := tarballFiles(b, p.Name)
		if err != nil {
			return fmt.Errorf("%s@%s: %w", p.Name, p.Version, err)
		}
		for rel, f := range files {
			dst := filepath.Join(stage, "node_modules", filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(dst, f.body, f.mode); err != nil {
				return err
			}
			if err := os.Chmod(dst, f.mode); err != nil {
				return err
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(pinnedBin(stage)), 0o755); err != nil {
		return err
	}
	if err := os.Symlink(srtBinTarget, pinnedBin(stage)); err != nil {
		return err
	}
	if err := verifyDir(stage); err != nil {
		return fmt.Errorf("the fresh install failed its own check: %w", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if verifyDir(final) == nil {
		return nil
	}
	old := stage + ".old"
	if err := os.Rename(final, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	defer os.RemoveAll(old) //nolint:errcheck // the replaced copy; nothing runs it any more
	if err := os.Rename(stage, final); err != nil {
		return landedElsewhere(ctx, final, err)
	}
	return nil
}

func landedElsewhere(ctx context.Context, final string, err error) error {
	for range 40 {
		if verifyDir(final) == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(50 * time.Millisecond):
		}
	}
	return err
}

var (
	verifiedMu sync.Mutex
	verified   = map[string]string{}
)

func Verify(clubHome string) error {
	dir := ToolDir(clubHome)
	fp := fingerprint(dir)
	verifiedMu.Lock()
	ok := fp != "" && verified[dir] == fp
	verifiedMu.Unlock()
	if ok {
		return nil
	}
	if err := verifyDir(dir); err != nil {
		return err
	}
	verifiedMu.Lock()
	verified[dir] = fp
	verifiedMu.Unlock()
	return nil
}

func fingerprint(dir string) string {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		target := ""
		if d.Type()&fs.ModeSymlink != 0 {
			target, _ = os.Readlink(p)
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\x00%o\x00%s\n", p, info.Size(), info.ModTime().UnixNano(), info.Mode(), target)
		return nil
	})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func verifyDir(dir string) error {
	want := map[string]tarFile{}
	for _, p := range pinned {
		b, err := os.ReadFile(tarballFile(dir, p))
		if err != nil {
			return fmt.Errorf("%s@%s is not installed here: %w", p.Name, p.Version, err)
		}
		if got := integrityOf(b); got != p.Integrity {
			return fmt.Errorf("the kept tarball of %s@%s is not the pinned one", p.Name, p.Version)
		}
		files, err := tarballFiles(b, p.Name)
		if err != nil {
			return err
		}
		for rel, f := range files {
			want[rel] = f
		}
	}
	bin := pinnedBin(dir)
	if target, err := os.Readlink(bin); err != nil || target != srtBinTarget {
		return fmt.Errorf("%s does not point at srt's own bin", bin)
	}
	root := filepath.Join(dir, "node_modules")
	seen := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || p == bin {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		f, ok := want[rel]
		if !ok || !d.Type().IsRegular() {
			return fmt.Errorf("%s is not part of the pinned srt", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o111 != f.mode&0o111 {
			return fmt.Errorf("%s has the wrong mode", rel)
		}
		got, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if sha256.Sum256(got) != sha256.Sum256(f.body) {
			return fmt.Errorf("%s differs from the pinned srt", rel)
		}
		seen++
		return nil
	})
	if err != nil {
		return err
	}
	if seen != len(want) {
		return fmt.Errorf("%d of the pinned srt's %d files are missing", len(want)-seen, len(want))
	}
	return nil
}

type tarFile struct {
	body []byte
	mode os.FileMode
}

func tarballFiles(b []byte, name string) (map[string]tarFile, error) {
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	out := map[string]tarFile{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch h.Typeflag {
		case tar.TypeReg:
		case tar.TypeSymlink, tar.TypeLink:
			return nil, fmt.Errorf("tarball entry %s is a link", h.Name)
		default:
			continue
		}
		_, rest, _ := strings.Cut(strings.TrimPrefix(h.Name, "./"), "/")
		clean := path.Clean(rest)
		if rest == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
			return nil, fmt.Errorf("tarball entry %s is outside its package", h.Name)
		}
		body, err := io.ReadAll(io.LimitReader(tr, maxTarball))
		if err != nil {
			return nil, err
		}
		rel := name + "/" + clean
		mode := os.FileMode(0o644)
		if h.Mode&0o111 != 0 || (name == srtPackageName && clean == "dist/cli.js") {
			mode = 0o755
		}
		out[rel] = tarFile{body: body, mode: mode}
	}
}

func fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck // read-only response body
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxTarball))
}

func integrityOf(b []byte) string {
	sum := sha512.Sum512(b)
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

// A staging folder older than this belongs to a club that exited
// mid-install; a live install finishes within its 2-minute budget.
var staleInstallAge = 15 * time.Minute

func sweepStaleInstalls(parent string) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), ".install-") {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < staleInstallAge {
			continue
		}
		_ = os.RemoveAll(filepath.Join(parent, e.Name()))
	}
}

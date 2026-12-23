package syncengine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/netbind"
)

var repointLog = logx.New("repoint")

const prevRemote = "origin-prev"

type Cursors struct {
	Endpoint   string `json:"endpoint,omitempty"`
	Generation int    `json:"generation,omitempty"`
}

func OriginURL(ctx context.Context, repo string) (string, error) {
	out, err := sbGit.Output(ctx, repo, "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func Repoint(ctx context.Context, work, mirror, newRemote string, id sbGit.Identity) error {
	_ = id
	if newRemote == "" {
		return fmt.Errorf("repoint: empty remote")
	}
	cur, err := OriginURL(ctx, work)
	if err != nil {
		return fmt.Errorf("repoint: read origin: %w", err)
	}
	if urlsEqual(cur, newRemote) {
		return nil
	}
	if err := sbGit.Run(ctx, "", "ls-remote", newRemote); err != nil {
		return fmt.Errorf("repoint: new endpoint unreachable, leaving origin at %s: %w", cur, err)
	}
	if err := setOrigin(ctx, work, cur, newRemote); err != nil {
		return err
	}
	if mirror != "" {
		mcur, _ := OriginURL(ctx, mirror)
		if err := setOrigin(ctx, mirror, mcur, newRemote); err != nil {
			if rerr := sbGit.Run(ctx, work, "remote", "set-url", "origin", cur); rerr != nil {
				return fmt.Errorf("repoint mirror: %w (and %s's origin could not be put back to %s: %v)", err, work, cur, rerr)
			}
			return fmt.Errorf("repoint mirror: %w", err)
		}
	}
	logRepoint(cur, newRemote)
	return nil
}

func logRepoint(cur, next string) {
	if netbind.LoopbackURL(cur) && netbind.LoopbackURL(next) {
		repointLog.Debugf("origin %s → %s", cur, next)
		return
	}
	repointLog.Infof("origin %s → %s", cur, next)
}

func setOrigin(ctx context.Context, repo, prev, next string) error {
	if prev != "" && !urlsEqual(prev, next) {
		_ = sbGit.Run(ctx, repo, "remote", "remove", prevRemote)
		_ = sbGit.Run(ctx, repo, "remote", "add", prevRemote, prev)
	}
	if _, err := OriginURL(ctx, repo); err != nil {
		return sbGit.Run(ctx, repo, "remote", "add", "origin", next)
	}
	return sbGit.Run(ctx, repo, "remote", "set-url", "origin", next)
}

type FollowOpts struct {
	Work, Mirror, PIN, Cursors string
	Resolve                    func(ctx context.Context, pin string) (dialAddr string, generation int, err error)
	ID                         sbGit.Identity
}

func FollowHost(ctx context.Context, opt FollowOpts) (repointed bool, err error) {
	if opt.Resolve == nil || opt.PIN == "" {
		return false, nil
	}
	dial, gen, err := opt.Resolve(ctx, opt.PIN)
	if err != nil || dial == "" {
		return false, nil
	}
	// The saved address says what was published, not where origin points: a
	// member that takes over git saves its own without moving origin.
	origin, _ := OriginURL(ctx, opt.Work)
	cached := LoadCursors(opt.Cursors)
	if urlsEqual(origin, dial) && urlsEqual(cached.Endpoint, dial) && (gen == 0 || cached.Generation == gen) {
		return false, nil
	}
	if !urlsEqual(origin, dial) {
		if err := Repoint(ctx, opt.Work, opt.Mirror, dial, opt.ID); err != nil {
			repointLog.Warnf("follow %s: %v (keeping current origin)", opt.PIN, err)
			return false, nil
		}
		repointed = true
	}
	_ = SaveCursors(opt.Cursors, Cursors{Endpoint: dial, Generation: gen})
	return repointed, nil
}

func CatchUp(ctx context.Context, fromURL, toURL string) error {
	if fromURL == "" || toURL == "" {
		return fmt.Errorf("catch-up: need both from and to URLs")
	}
	if urlsEqual(fromURL, toURL) {
		return nil
	}
	tmp, err := os.MkdirTemp("", "clubhouse-catchup-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // best-effort removal of a temp path
	bare := filepath.Join(tmp, "bare.git")
	if err := sbGit.Run(ctx, "", "clone", "--bare", fromURL, bare); err != nil {
		return fmt.Errorf("catch-up clone: %w", err)
	}
	if err := sbGit.Run(ctx, bare, "push", toURL, "+refs/heads/main:refs/heads/main", clientRefspec); err != nil {
		return fmt.Errorf("catch-up push main: %w", err)
	}
	return nil
}

const clientRefspec = "+refs/heads/client/*:refs/heads/client/*"

func RefreshMirror(ctx context.Context, mirror string) error {
	return RefreshMirrorFrom(ctx, mirror, "origin")
}

// RefreshMirrorFrom does not depend on the mirror's origin, which every club
// process on this machine points at a port of its own.
func RefreshMirrorFrom(ctx context.Context, mirror, from string) error {
	return sbGit.Run(ctx, mirror, "fetch", "--quiet", from, "+refs/heads/main:refs/heads/main", clientRefspec)
}

func OfferBranch(ctx context.Context, work, branch string) (pushed bool, err error) {
	synced := "refs/remotes/origin/" + branch
	if sbGit.Run(ctx, work, "rev-parse", "-q", "--verify", synced) != nil {
		return false, nil
	}
	if err := sbGit.Run(ctx, work, "fetch", "--quiet", "origin", "refs/heads/main"); err != nil {
		return false, fmt.Errorf("read the new host's main: %w", err)
	}
	if sbGit.Run(ctx, work, "merge-base", "--is-ancestor", synced, "FETCH_HEAD") == nil {
		return false, nil
	}
	if err := sbGit.Run(ctx, work, "push", "--quiet", "origin", synced+":refs/heads/"+branch); err != nil {
		return false, fmt.Errorf("offer %s to the new host: %w", branch, err)
	}
	return true, nil
}

func LoadCursors(path string) Cursors {
	if path == "" {
		return Cursors{}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Cursors{}
	}
	var c Cursors
	_ = json.Unmarshal(b, &c)
	return c
}

func SaveCursors(path string, c Cursors) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func urlsEqual(a, b string) bool {
	return strings.TrimRight(strings.TrimSpace(a), "/") == strings.TrimRight(strings.TrimSpace(b), "/")
}

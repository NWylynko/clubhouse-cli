package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/placement"
	"github.com/nwylynko/clubhouse-cli/reach"
	"github.com/nwylynko/clubhouse-cli/runtime"
	"github.com/nwylynko/clubhouse-cli/session"
)

type Status struct {
	PIN        string
	Role       string
	Branch     string
	Main       string
	Head       string
	Ahead      int
	AheadNames []string
	Registered bool
	GitURL     string
	GitUp      bool
	GitPath    string
	Remote     string
	DevURL     string
	DevUp      bool
	Note       string
	Refused    []string
	Box        string
	Mirror     string
	Services   map[string]string
	Members    []MemberLine
}

type MemberLine struct {
	Name    string
	Role    string
	Version string
	Online  bool
}

func Snapshot(ctx context.Context, home, controlBase string) []Status {
	pins := Discover(home)
	out := make([]Status, 0, len(pins))
	var client *controlplane.Client
	if controlBase != "" {
		client = controlplane.NewClient(controlBase)
	}
	for _, pin := range pins {
		out = append(out, statusFor(ctx, home, pin, client))
	}
	return out
}

func Discover(home string) []string {
	root := filepath.Join(home, "sessions")
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var pins []string
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, e.Name(), "session.json")); err == nil {
			pins = append(pins, e.Name())
		}
	}
	return pins
}

func statusFor(ctx context.Context, home, pin string, client *controlplane.Client) Status {
	st := Status{PIN: pin, Main: "-", Head: "-"}
	meta, err := loadSession(home, pin)
	if err != nil {
		st.Note = "no session.json: " + err.Error()
		return st
	}
	st.Role = string(meta.Role)
	st.Branch = meta.Branch
	paths := forPin(home, pin)

	bare := filepath.Join(paths.Canonical, "bare.git")
	work := paths.Work
	if isDir(filepath.Join(paths.Canonical, "work")) {
		work = filepath.Join(paths.Canonical, "work")
	}
	if isDir(bare) {
		st.Main = shortSha(ctx, bare, "main")
		st.AheadNames = branchesAhead(ctx, bare)
		st.Ahead = len(st.AheadNames)
	} else if isDir(paths.Mirror) {
		st.Main = shortSha(ctx, paths.Mirror, "main")
	}
	if isDir(work) {
		st.Head = shortSha(ctx, work, "HEAD")
	}
	if isDir(filepath.Join(paths.Root, "replica")) {
		st.Remote = "remote canonical (replica present)"
	}

	if m, live := session.LiveAt(paths.Root); live && m.DevURL != "" {
		st.DevURL = m.DevURL
		st.DevUp = reach.ProbeHTTP(ctx, m.DevURL)
	}

	if client != nil {
		if sess, err := client.Session(ctx, pin); err == nil {
			st.Registered = true
			now := time.Now()
			st.Services = map[string]string{}
			for _, svc := range controlplane.Services {
				st.Services[svc] = placement.Describe(sess, svc, now)
			}
			for _, m := range sess.Members {
				st.Members = append(st.Members, MemberLine{
					Name: m.Label(), Role: m.Role, Version: m.Version, Online: m.Online,
				})
			}
			// raw endpoint ok: shown as published; the probe uses Dialable.
			if ep, ok := sess.Endpoints[controlplane.EndpointGit]; ok {
				st.GitURL = ep.URL
				git := reach.ProbeSessionService(ctx, client, sess, pin, reach.ServiceGit)
				st.GitUp = git.Reachable
				st.GitPath = git.Via
			}
			if st.DevURL == "" {
				if devURL, err := client.EndpointURL(ctx, pin, controlplane.EndpointDev); err == nil && devURL != "" {
					st.DevURL = devURL
					st.DevUp = reach.ProbeSessionService(ctx, client, sess, pin, reach.ServiceDev).Reachable
				}
			}
			st.Box = boxLine(sess.Box)
			if sess.Convergence != nil {
				if st.Main == "-" && sess.Convergence.MainSHA != "" {
					st.Main = short(sess.Convergence.MainSHA)
				}
				st.AheadNames = sess.Convergence.BranchesAhead
				st.Ahead = len(st.AheadNames)
			}
			if events, err := client.AllEvents(ctx, pin); err == nil {
				// raw endpoint ok: presence only, so sessions with no mirror show no mirror line.
				if _, mirrored := sess.Endpoints[controlplane.EndpointMirror]; mirrored {
					if ms, ok := controlplane.LatestMirrorState(events); ok {
						st.Mirror = ms.Line(now)
					}
				}
				for _, r := range controlplane.OpenRefusals(events, st.AheadNames) {
					st.Refused = append(st.Refused, r.Line())
				}
			}
		} else if st.Note == "" {
			st.Note = "control: " + err.Error()
		}
	}
	if st.DevURL == "" {
		if url := devURL(work); url != "" {
			st.DevURL = url
			st.DevUp = reach.ProbeHTTP(ctx, url)
		}
	}
	return st
}

func branchesAhead(ctx context.Context, bare string) []string {
	out, err := sbGit.Output(ctx, bare, "for-each-ref", "--format=%(refname:short)", "refs/heads/")
	if err != nil {
		return nil
	}
	var ahead []string
	for _, b := range strings.Split(strings.TrimSpace(out), "\n") {
		b = strings.TrimSpace(b)
		if b == "" || b == "main" {
			continue
		}
		if err := sbGit.Run(ctx, bare, "merge-base", "--is-ancestor", b, "main"); err != nil {
			ahead = append(ahead, b)
		}
	}
	return ahead
}

func shortSha(ctx context.Context, repo, ref string) string {
	out, err := sbGit.Output(ctx, repo, "rev-parse", "--short", ref)
	if err != nil {
		return "-"
	}
	if s := strings.TrimSpace(out); s != "" {
		return s
	}
	return "-"
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func devURL(work string) string {
	port, _ := runtime.LocalDevPort(work)
	if port <= 0 || !runtime.LocalPortListening(port) {
		return ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func loadSession(home, pin string) (session.Session, error) {
	var s session.Session
	b, err := os.ReadFile(filepath.Join(home, "sessions", pin, "session.json"))
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(b, &s)
	return s, err
}

func forPin(home, pin string) session.Paths {
	root := filepath.Join(home, "sessions", pin)
	return session.Paths{
		Root:      root,
		Canonical: filepath.Join(root, "canonical"),
		Mirror:    filepath.Join(root, "mirror"),
		Work:      filepath.Join(root, "work"),
	}
}

func boxLine(b *controlplane.BoxFacts) string {
	if b == nil || b.State == "" {
		return ""
	}
	if b.State == controlplane.BoxFailed {
		why := strings.TrimSpace(b.Error)
		if i := strings.IndexAny(why, "\r\n"); i >= 0 {
			why = why[:i]
		}
		if why == "" {
			why = "no reason recorded"
		}
		return "failed — " + why
	}
	if b.Pending() {
		return "provisioning…"
	}
	if b.Provider != "" {
		return b.State + " (" + b.Provider + ")"
	}
	return b.State
}

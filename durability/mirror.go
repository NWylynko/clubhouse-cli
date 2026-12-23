package durability

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/urllogin"
)

var log = logx.New("mirror")

// SourceRequested marks a mirror endpoint someone asked for. v1.18.1 and older
// record a repo's origin unasked, as "starter" or "host".
const SourceRequested = "requested"

func RequestedURL(ep controlplane.Endpoint) string {
	if ep.Source != SourceRequested {
		return ""
	}
	return ep.URL
}

type Config struct {
	RemoteURL string
	Token     string
}

const (
	DefaultRetryMin = 30 * time.Second
	DefaultRetryMax = 10 * time.Minute
)

type Mirror struct {
	Bare   string
	Config Config

	OnStatus func(kind string, payload map[string]any)
	LogPath  string
	RetryMin time.Duration
	RetryMax time.Duration

	mu       sync.Mutex
	lastPush time.Time
	pushes   int
	lastErr  error

	loop      sync.Once
	wake      chan struct{}
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once

	health struct {
		sync.Mutex
		failing  bool
		reason   controlplane.MirrorReason
		since    time.Time
		attempts int
	}
}

var ErrNoToken = errors.New("no mirror credential: set GITHUB_TOKEN or GH_TOKEN")

func (m *Mirror) Enabled() bool { return m != nil && m.Config.RemoteURL != "" }

func (m *Mirror) Trigger(ctx context.Context) {
	if !m.Enabled() {
		return
	}
	m.loop.Do(m.start)
	select {
	case <-m.stop:
		return
	default:
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Mirror) Close() {
	if m == nil {
		return
	}
	m.loop.Do(func() {})
	m.closeOnce.Do(func() {
		if m.stop != nil {
			close(m.stop)
			<-m.done
		}
	})
}

func (m *Mirror) start() {
	m.wake = make(chan struct{}, 1)
	m.stop = make(chan struct{})
	m.done = make(chan struct{})
	go m.run()
}

func (m *Mirror) run() {
	defer close(m.done)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-m.stop
		cancel()
	}()
	var retry <-chan time.Time
	var wait time.Duration
	for {
		select {
		case <-m.stop:
			return
		case <-m.wake:
		case <-retry:
		}
		err := m.PushNow(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			m.recovered()
			retry, wait = nil, 0
			continue
		}
		reason := Classify(err)
		m.failed(reason, err)
		if reason == controlplane.MirrorNoToken {
			retry = nil
			continue
		}
		wait = m.nextWait(wait)
		retry = time.After(wait)
	}
}

func (m *Mirror) nextWait(prev time.Duration) time.Duration {
	lo, hi := m.RetryMin, m.RetryMax
	if lo <= 0 {
		lo = DefaultRetryMin
	}
	if hi < lo {
		hi = max(DefaultRetryMax, lo)
	}
	if prev <= 0 {
		return lo
	}
	return min(prev*2, hi)
}

func (m *Mirror) failed(reason controlplane.MirrorReason, err error) {
	m.writeLocalLog(reason, err)
	m.health.Lock()
	first := !m.health.failing
	changed := first || m.health.reason != reason
	if first {
		m.health.since = time.Now()
		m.health.attempts = 0
	}
	m.health.failing = true
	m.health.reason = reason
	m.health.attempts++
	attempts, since := m.health.attempts, m.health.since
	m.health.Unlock()
	if !changed {
		return
	}
	if m.LogPath != "" {
		log.Warnf("durability mirror is failing (%s); details in %s", reason, m.LogPath)
	} else {
		log.Warnf("durability mirror is failing (%s)", reason)
	}
	payload, perr := controlplane.MirrorFailedPayload(reason, attempts, since)
	if perr == nil {
		m.report(controlplane.EventMirrorFailed, payload)
	}
}

func (m *Mirror) recovered() {
	m.health.Lock()
	was := m.health.failing
	attempts, since := m.health.attempts, m.health.since
	m.health.failing = false
	m.health.reason = ""
	m.health.attempts = 0
	m.health.since = time.Time{}
	m.health.Unlock()
	if !was {
		return
	}
	log.Infof("durability mirror is pushing again after %d failed attempt(s)", attempts)
	payload, err := controlplane.MirrorRecoveredPayload(attempts, since)
	if err == nil {
		m.report(controlplane.EventMirrorRecovered, payload)
	}
}

func (m *Mirror) report(kind string, payload map[string]any) {
	if m.OnStatus != nil {
		m.OnStatus(kind, payload)
	}
}

func (m *Mirror) writeLocalLog(reason controlplane.MirrorReason, err error) {
	if m.LogPath == "" {
		return
	}
	if mkErr := os.MkdirAll(filepath.Dir(m.LogPath), 0o700); mkErr != nil {
		return
	}
	f, openErr := os.OpenFile(m.LogPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if openErr != nil {
		return
	}
	defer f.Close() //nolint:errcheck // best-effort failure log
	line := strings.Join(strings.Fields(RedactURLs(err.Error())), " ")
	fmt.Fprintf(f, "%s %s %s\n", time.Now().UTC().Format(time.RFC3339), reason, line)
}

var userinfoInURL = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s'"]+@`)

func RedactURLs(s string) string {
	return userinfoInURL.ReplaceAllString(s, "${1}[redacted]@")
}

func Classify(err error) controlplane.MirrorReason {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrNoToken) {
		return controlplane.MirrorNoToken
	}
	msg := strings.ToLower(err.Error())
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(msg, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("authentication failed", "could not read username", "could not read password",
		"invalid username or password", "permission to", "returned error: 401", "returned error: 403",
		"repository not found", "returned error: 404", "access denied"):
		return controlplane.MirrorAuthFailed
	case has("[rejected]", "[remote rejected]", "pre-receive hook declined", "protected branch",
		"failed to push some refs", "non-fast-forward"):
		return controlplane.MirrorRejected
	case has("could not resolve host", "failed to connect", "connection refused", "timed out",
		"network is unreachable", "connection reset", "remote end hung up", "ssl", "tls",
		"returned error: 5", "unable to access"):
		return controlplane.MirrorNetwork
	}
	return controlplane.MirrorUnknown
}

func (m *Mirror) PushNow(ctx context.Context) error {
	if !m.Enabled() {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	url := m.Config.RemoteURL
	if httpRemote(url) && strings.TrimSpace(m.Config.Token) == "" {
		m.lastErr = ErrNoToken
		return ErrNoToken
	}

	remote := "clubhouse-durability"
	_ = sbGit.Run(ctx, m.Bare, "remote", "remove", remote)
	if err := sbGit.Run(ctx, m.Bare, "remote", "add", remote, url); err != nil {
		m.lastErr = err
		return err
	}

	args, env := withToken(m.Config.Token, "push", remote, "main:main")
	c := &sbGit.Cmd{Dir: m.Bare, Env: env}
	if err := c.Run(ctx, args...); err != nil {
		m.lastErr = err
		return err
	}
	m.lastPush = time.Now()
	m.pushes++
	m.lastErr = nil
	return nil
}

const mirrorTokenEnv = "CLUB_MIRROR_TOKEN"

const mirrorCredentialHelper = `!f() { echo username=x-access-token; echo password=$` + mirrorTokenEnv + `; }; f`

func withToken(token string, args ...string) ([]string, []string) {
	env := []string{"GIT_TERMINAL_PROMPT=0"}
	if tok := strings.TrimSpace(token); tok != "" {
		env = append(env, mirrorTokenEnv+"="+tok)
		args = append([]string{
			"-c", "credential.helper=",
			"-c", "credential.helper=" + mirrorCredentialHelper,
		}, args...)
	}
	return args, env
}

func httpRemote(url string) bool {
	return strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")
}

func (m *Mirror) Stats() (pushes int, last time.Time, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pushes, m.lastPush, m.lastErr
}

func SeedFrom(ctx context.Context, remoteURL, destBare string) error {
	if err := os.MkdirAll(filepath.Dir(destBare), 0o755); err != nil {
		return err
	}
	token := ""
	if httpRemote(remoteURL) {
		token = LoadConfig("").Token
	}
	args, env := withToken(token, "clone", "--bare", remoteURL, destBare)
	c := &sbGit.Cmd{Env: env}
	return c.Run(ctx, args...)
}

// LoginInBackup is what someone is told whose backup address has a login in it.
// It never repeats the address.
const LoginInBackup = "a backup address can't have a user name or password in it — take that part out and set GITHUB_TOKEN instead"

// BackupAddressHasLogin is the one rule for which backup addresses are refused
// for a login. The git in ssh://git@host is a fixed user name, not a login.
func BackupAddressHasLogin(address string) bool {
	if rest, ok := strings.CutPrefix(strings.TrimSpace(address), "ssh://git@"); ok {
		address = "ssh://" + rest
	}
	return urllogin.In(address)
}

// NormalizeRemoteURL turns the mirror a user typed into the URL that is
// stored. An SCP-form GitHub remote (git@github.com:org/repo.git, the form the
// wizard prints and `origin` usually holds) becomes https://github.com/org/repo.git,
// and so does ssh://git@github.com/org/repo.git.
// A URL that cannot be stored is an error, never an empty string: a mirror that
// was asked for and not recorded must fail loudly.
func NormalizeRemoteURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", nil
	}
	if BackupAddressHasLogin(u) {
		return "", errors.New(LoginInBackup)
	}
	if strings.ContainsAny(u, " \t\r\n\x00") || strings.HasPrefix(u, "-") {
		return "", fmt.Errorf("mirror URL %q is not a valid git URL", raw)
	}
	rest, isGitHub := strings.CutPrefix(u, "git@github.com:")
	if !isGitHub {
		rest, isGitHub = strings.CutPrefix(u, "ssh://git@github.com/")
	}
	if isGitHub {
		rest = strings.TrimPrefix(rest, "/")
		if rest == "" || strings.Contains(rest, "..") || strings.ContainsAny(rest, "?#\\") {
			return "", fmt.Errorf("mirror URL %q is not a valid GitHub repository", raw)
		}
		return "https://github.com/" + rest, nil
	}
	for _, scheme := range []string{"https://", "http://", "file://", "slop://"} {
		if strings.HasPrefix(u, scheme) {
			return u, nil
		}
	}
	return "", fmt.Errorf("mirror URL %q is not recorded: use an https:// URL, or git@github.com:org/repo.git (stored as https://)", raw)
}

func LoadConfig(remoteURL string) Config {
	tok := os.Getenv("GITHUB_TOKEN")
	if tok == "" {
		tok = os.Getenv("GH_TOKEN")
	}
	return Config{RemoteURL: strings.TrimSpace(remoteURL), Token: tok}
}

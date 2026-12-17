package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

const browserWait = 5 * time.Minute

type LoginOptions struct {
	Out         io.Writer
	DeviceName  string
	CodeOnly    bool
	BrowserOnly bool
	OpenBrowser func(url string) error
}

type LoginResult struct {
	AccountID   string
	DisplayName string
	DeviceName  string
	Store       string
}

func (s *Session) Login(ctx context.Context, opt LoginOptions) (LoginResult, error) {
	if opt.Out == nil {
		opt.Out = io.Discard
	}
	if opt.DeviceName == "" {
		opt.DeviceName, _ = os.Hostname()
	}
	if opt.DeviceName == "" {
		opt.DeviceName = "computer"
	}
	if opt.OpenBrowser == nil {
		opt.OpenBrowser = openBrowser
	}
	var tok controlplane.TokenResponse
	var err error
	if opt.BrowserOnly || (!opt.CodeOnly && canUseBrowser()) {
		tok, err = s.browserLogin(ctx, opt)
		if errors.Is(err, errNoBrowser) && !opt.BrowserOnly {
			fmt.Fprintln(opt.Out, "could not open a browser here, so signing in with a code instead")
			tok, err = s.codeLogin(ctx, opt)
		}
	} else {
		tok, err = s.codeLogin(ctx, opt)
	}
	if err != nil {
		return LoginResult{}, err
	}
	who, _ := s.client.WhoAmI(ctx, tok.AccessToken)
	kind, err := s.save(tok, who.DisplayName)
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{AccountID: tok.AccountID, DisplayName: who.DisplayName, DeviceName: who.DeviceName, Store: kind}, nil
}

var errNoBrowser = errors.New("no browser")

var canUseBrowser = func() bool {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return false
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	return true
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func newVerifier() (string, error) {
	b := make([]byte, 48)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type callback struct{ code, request string }

func (s *Session) browserLogin(ctx context.Context, opt LoginOptions) (controlplane.TokenResponse, error) {
	var none controlplane.TokenResponse
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return none, errNoBrowser
	}
	defer ln.Close() //nolint:errcheck // shutting down a local listener on the way out
	verifier, err := newVerifier()
	if err != nil {
		return none, err
	}
	started, err := s.client.StartLogin(ctx, controlplane.LoginStart{
		DeviceName: opt.DeviceName, DeviceOS: runtime.GOOS,
		PKCEChallenge: challenge(verifier), CallbackPort: ln.Addr().(*net.TCPAddr).Port,
	})
	if err != nil {
		return none, err
	}
	got := make(chan callback, 1)
	srv := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/callback" || r.URL.Query().Get("request") != started.RequestID || r.URL.Query().Get("code") == "" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Referrer-Policy", "no-referrer")
			fmt.Fprint(w, "<!doctype html><title>Clubhouse</title><p>Signed in. You can close this tab and go back to your terminal.</p>")
			select {
			case got <- callback{code: r.URL.Query().Get("code"), request: started.RequestID}:
			default:
			}
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close() //nolint:errcheck // shutting down a local listener on the way out

	if err := opt.OpenBrowser(started.BrowserURL); err != nil {
		return none, errNoBrowser
	}
	fmt.Fprintf(opt.Out, "opened your browser to sign in. If it didn't open, visit:\n\n    %s\n\n", started.BrowserURL)
	wait, cancel := context.WithTimeout(ctx, browserWait)
	defer cancel()
	select {
	case cb := <-got:
		return s.client.Token(ctx, controlplane.TokenRequest{
			GrantType: controlplane.GrantAuthorizationCode, RequestID: cb.request, Code: cb.code, Verifier: verifier,
		})
	case <-wait.Done():
		if ctx.Err() != nil {
			return none, ctx.Err()
		}
		return none, errors.New("timed out waiting for the browser; run `club login --code` to sign in with a code instead")
	}
}

func (s *Session) codeLogin(ctx context.Context, opt LoginOptions) (controlplane.TokenResponse, error) {
	var none controlplane.TokenResponse
	started, err := s.client.StartLogin(ctx, controlplane.LoginStart{DeviceName: opt.DeviceName, DeviceOS: runtime.GOOS})
	if err != nil {
		return none, err
	}
	fmt.Fprintf(opt.Out, "to sign in, open this on any device:\n\n    %s\n\nand enter the code:\n\n    %s\n\n", started.VerifyURL, started.UserCode)
	interval := time.Duration(started.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	deadline := time.Now().Add(time.Duration(started.ExpiresIn) * time.Second)
	for {
		select {
		case <-ctx.Done():
			return none, ctx.Err()
		case <-time.After(interval):
		}
		tok, err := s.client.Token(ctx, controlplane.TokenRequest{GrantType: controlplane.GrantDeviceCode, DeviceCode: started.DeviceCode})
		switch {
		case err == nil:
			return tok, nil
		case errors.Is(err, controlplane.ErrAuthorizationPending):
		case errors.Is(err, controlplane.ErrSlowDown):
			interval += 5 * time.Second
		case errors.Is(err, controlplane.ErrLoginExpired):
			return none, errors.New("the code expired before it was approved; run `club login` again")
		default:
			return none, err
		}
		if time.Now().After(deadline) {
			return none, errors.New("the code expired before it was approved; run `club login` again")
		}
	}
}

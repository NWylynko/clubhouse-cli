package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Mirrored by the control plane's internal/controlplane/authwire.
const AccountHeader = "X-Club-Account"

const (
	GrantDeviceCode        = "urn:ietf:params:oauth:grant-type:device_code"
	GrantAuthorizationCode = "authorization_code"
	GrantRefreshToken      = "refresh_token"
)

var (
	ErrNotSignedIn          = errors.New("not signed in")
	ErrAccountsUnavailable  = errors.New("accounts are not available on this control plane")
	ErrAuthorizationPending = errors.New("authorization_pending")
	ErrSlowDown             = errors.New("slow_down")
	ErrLoginExpired         = errors.New("expired_token")
	ErrInvalidGrant         = errors.New("invalid_grant")
)

type LoginStart struct {
	DeviceName    string `json:"device_name"`
	DeviceOS      string `json:"device_os"`
	PKCEChallenge string `json:"pkce_challenge,omitempty"`
	CallbackPort  int    `json:"callback_port,omitempty"`
}

type LoginStarted struct {
	RequestID  string `json:"request_id"`
	DeviceCode string `json:"device_code,omitempty"`
	UserCode   string `json:"user_code,omitempty"`
	VerifyURL  string `json:"verify_url"`
	BrowserURL string `json:"browser_url,omitempty"`
	Interval   int    `json:"interval"`
	ExpiresIn  int    `json:"expires_in"`
}

type TokenRequest struct {
	GrantType    string `json:"grant_type"`
	DeviceCode   string `json:"device_code,omitempty"`
	RequestID    string `json:"request_id,omitempty"`
	Code         string `json:"code,omitempty"`
	Verifier     string `json:"code_verifier,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	AccountID    string `json:"account_id"`
	DeviceID     string `json:"device_id"`
}

type WhoAmI struct {
	AccountID   string `json:"account_id"`
	DisplayName string `json:"display_name"`
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
}

type AccountDevice struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	OS         string    `json:"os"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	ThisDevice bool      `json:"this_device"`
}

func (c *Client) StartLogin(ctx context.Context, req LoginStart) (LoginStarted, error) {
	var out LoginStarted
	err := c.do(ctx, http.MethodPost, "/v1/auth/login", req, &out)
	return out, err
}

func (c *Client) Token(ctx context.Context, req TokenRequest) (TokenResponse, error) {
	var out TokenResponse
	res, b, err := c.authPost(ctx, "/v1/auth/token", req)
	if err != nil {
		return out, err
	}
	if res.StatusCode == http.StatusOK {
		return out, json.Unmarshal(b, &out)
	}
	return out, tokenError("/v1/auth/token", res.StatusCode, b)
}

func (c *Client) Logout(ctx context.Context, refreshToken string) error {
	res, b, err := c.authPost(ctx, "/v1/auth/logout", TokenRequest{RefreshToken: refreshToken})
	if err != nil {
		return err
	}
	if res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusOK {
		return nil
	}
	return tokenError("/v1/auth/logout", res.StatusCode, b)
}

func (c *Client) WhoAmI(ctx context.Context, accessToken string) (WhoAmI, error) {
	var out WhoAmI
	err := c.accountGet(ctx, "/v1/auth/whoami", accessToken, &out)
	return out, err
}

func (c *Client) AccountDevices(ctx context.Context, accessToken string) ([]AccountDevice, error) {
	var out []AccountDevice
	err := c.accountGet(ctx, "/v1/auth/devices", accessToken, &out)
	return out, err
}

// An account credential is never carried across a redirect: Go forwards custom
// headers to another host and replays a POST body on 307/308.
func (c *Client) httpFor(req *http.Request) *http.Client {
	hc := c.http()
	if req.Header.Get(AccountHeader) == "" && !strings.HasPrefix(req.URL.Path, "/v1/auth/") {
		return hc
	}
	pinned := *hc
	pinned.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &pinned
}

func (c *Client) authPost(ctx context.Context, path string, body any) (*http.Response, []byte, error) {
	if err := c.EnsureAwake(ctx); err != nil {
		return nil, nil, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, nil, err
	}
	req, err := newVersionedRequest(ctx, http.MethodPost, c.Base+path, bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.httpFor(req).Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode == http.StatusUpgradeRequired {
		return res, b, upgradeRequired(path, b)
	}
	if res.StatusCode == http.StatusServiceUnavailable {
		return res, b, ErrAccountsUnavailable
	}
	return res, b, nil
}

func (c *Client) accountGet(ctx context.Context, path, accessToken string, out any) error {
	if err := c.EnsureAwake(ctx); err != nil {
		return err
	}
	req, err := newVersionedRequest(ctx, http.MethodGet, c.Base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set(AccountHeader, accessToken)
	res, err := c.httpFor(req).Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	switch {
	case res.StatusCode == http.StatusUpgradeRequired:
		return upgradeRequired(path, b)
	case res.StatusCode == http.StatusUnauthorized:
		return ErrNotSignedIn
	case res.StatusCode == http.StatusServiceUnavailable:
		return ErrAccountsUnavailable
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("%s: %s", path, stringsTrim(string(b)))
	}
	return json.Unmarshal(b, out)
}

func tokenError(path string, status int, b []byte) error {
	var te struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(b, &te)
	for _, e := range []error{ErrAuthorizationPending, ErrSlowDown, ErrLoginExpired, ErrInvalidGrant} {
		if te.Error == e.Error() {
			return e
		}
	}
	if status == http.StatusTooManyRequests {
		return fmt.Errorf("%w: %s", ErrRateLimited, stringsTrim(string(b)))
	}
	return fmt.Errorf("%s: %s", path, stringsTrim(string(b)))
}

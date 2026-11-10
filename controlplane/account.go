package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Mirrored by the control plane (internal/controlplane/server/account.go) and
// by site/ (the clubhouse.sh device page).
const (
	AccountHeader         = "X-Club-Account"
	AccountRequiredHeader = "X-Club-Account-Required"
)

var ErrAccountRequired = errors.New("sign in to use a managed box: run `club login`")

var (
	ErrAuthorizationPending = errors.New("authorization_pending")
	ErrSlowDown             = errors.New("slow_down")
	ErrLoginExpired         = errors.New("expired_token")
	ErrInvalidGrant         = errors.New("invalid_grant")
)

const (
	GrantDeviceCode        = "urn:ietf:params:oauth:grant-type:device_code"
	GrantAuthorizationCode = "authorization_code"
	GrantRefreshToken      = "refresh_token"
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

type AccountInfo struct {
	AccountID  string `json:"account_id"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Suspended  bool   `json:"suspended"`
}

type tokenError struct {
	Error string `json:"error"`
}

func (c *Client) StartLogin(ctx context.Context, req LoginStart) (LoginStarted, error) {
	var out LoginStarted
	err := c.do(ctx, http.MethodPost, "/v1/auth/login", req, &out)
	return out, err
}

func (c *Client) Token(ctx context.Context, req TokenRequest) (TokenResponse, error) {
	var out TokenResponse
	body, err := json.Marshal(req)
	if err != nil {
		return out, err
	}
	hr, err := newVersionedRequest(ctx, http.MethodPost, c.Base+"/v1/auth/token", bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	hr.Header.Set("Content-Type", "application/json")
	res, err := c.http().Do(hr)
	if err != nil {
		return out, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode == http.StatusUpgradeRequired {
		return out, upgradeRequired("/v1/auth/token", b)
	}
	if res.StatusCode == http.StatusOK {
		return out, json.Unmarshal(b, &out)
	}
	var te tokenError
	_ = json.Unmarshal(b, &te)
	switch te.Error {
	case ErrAuthorizationPending.Error():
		return out, ErrAuthorizationPending
	case ErrSlowDown.Error():
		return out, ErrSlowDown
	case ErrLoginExpired.Error():
		return out, ErrLoginExpired
	case ErrInvalidGrant.Error():
		return out, ErrInvalidGrant
	}
	if res.StatusCode == 429 {
		return out, fmt.Errorf("%w: %s", ErrRateLimited, stringsTrim(string(b)))
	}
	return out, fmt.Errorf("/v1/auth/token: %s", stringsTrim(string(b)))
}

func (c *Client) Logout(ctx context.Context, refreshToken string) error {
	return c.do(ctx, http.MethodPost, "/v1/auth/logout", TokenRequest{RefreshToken: refreshToken}, nil)
}

func (c *Client) WhoAmI(ctx context.Context, accessToken string) (AccountInfo, error) {
	var out AccountInfo
	hr, err := newVersionedRequest(ctx, http.MethodGet, c.Base+"/v1/auth/whoami", nil)
	if err != nil {
		return out, err
	}
	hr.Header.Set(AccountHeader, accessToken)
	res, err := c.http().Do(hr)
	if err != nil {
		return out, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode == 401 {
		return out, ErrAccountRequired
	}
	if res.StatusCode != 200 {
		return out, fmt.Errorf("/v1/auth/whoami: %s", stringsTrim(string(b)))
	}
	return out, json.Unmarshal(b, &out)
}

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

const (
	FeedbackPath = "/v1/feedback"

	FeedbackBodyMax       = 16 << 10
	FeedbackMessageMax    = 4000
	FeedbackEmailMax      = 254
	FeedbackRecentMax     = 3
	FeedbackErrorLinesMax = 25
	FeedbackErrorLineMax  = 300

	FeedbackPerSourceBurst  = 3
	FeedbackPerSourcePerDay = 10
	FeedbackGlobalBurst     = 20
	FeedbackGlobalPerDay    = 100
)

var ErrFeedbackUnavailable = errors.New("feedback is not available on this deployment")

type FeedbackRequest struct {
	Message     string               `json:"message"`
	Email       string               `json:"email,omitempty"`
	Diagnostics *FeedbackDiagnostics `json:"diagnostics,omitempty"`
}

type FeedbackDiagnostics struct {
	CLIVersion     string            `json:"cli_version"`
	OS             string            `json:"os"`
	Arch           string            `json:"arch"`
	Telemetry      string            `json:"telemetry"`
	CurrentPIN     string            `json:"current_pin,omitempty"`
	RecentSessions []FeedbackSession `json:"recent_sessions,omitempty"`
	Errors         []FeedbackLogLine `json:"errors,omitempty"`
}

type FeedbackSession struct {
	PIN        string    `json:"pin"`
	LastActive time.Time `json:"last_active"`
}

type FeedbackLogLine struct {
	PIN  string `json:"pin"`
	Line string `json:"line"`
}

type FeedbackResponse struct {
	ID string `json:"id"`
}

// Must render byte-identically on both sides: the CLI prints it as the consent
// preview and the control plane writes it into the filed issue.
func (d FeedbackDiagnostics) Render() string {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return fmt.Sprintf("(could not encode: %v)", err)
	}
	return string(b)
}

func (c *Client) SendFeedback(ctx context.Context, fb FeedbackRequest) (FeedbackResponse, error) {
	if err := c.EnsureAwake(ctx); err != nil {
		return FeedbackResponse{}, err
	}
	body, err := json.Marshal(fb)
	if err != nil {
		return FeedbackResponse{}, err
	}
	req, err := newVersionedRequest(ctx, http.MethodPost, c.Base+FeedbackPath, bytes.NewReader(body))
	if err != nil {
		return FeedbackResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http().Do(req)
	if err != nil {
		return FeedbackResponse{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	msg := stringsTrim(string(b))
	if msg == "" {
		msg = res.Status
	}
	switch {
	case res.StatusCode == http.StatusCreated || res.StatusCode == http.StatusOK:
		var out FeedbackResponse
		if err := json.Unmarshal(b, &out); err != nil {
			return FeedbackResponse{}, fmt.Errorf("feedback: unreadable reply: %w", err)
		}
		return out, nil
	case res.StatusCode == http.StatusNotFound:
		return FeedbackResponse{}, ErrFeedbackUnavailable
	case res.StatusCode == http.StatusTooManyRequests:
		if ra := strings.TrimSpace(res.Header.Get("Retry-After")); ra != "" {
			msg += " (retry after " + ra + "s)"
		}
		return FeedbackResponse{}, fmt.Errorf("%w: %s", ErrRateLimited, msg)
	case res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusRequestEntityTooLarge:
		return FeedbackResponse{}, fmt.Errorf("%w: %s", ErrBadRequest, msg)
	default:
		return FeedbackResponse{}, fmt.Errorf("feedback: %s", msg)
	}
}

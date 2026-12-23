package controlplane

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const (
	leaveLimit    = 10 * time.Second
	leaveRetryFor = time.Second
	leaveRetryMin = 100 * time.Millisecond
)

type statusError struct {
	code int
	text string
}

func (e *statusError) Error() string { return e.text }

// Leave is LeaveMember for a daemon that is stopping: a passing failure is
// tried again for up to leaveRetryFor, and an answer that this member is
// already out is a success.
func (c *Client) Leave(ctx context.Context, pin, id string) error {
	ctx, cancel := context.WithTimeout(ctx, leaveLimit)
	defer cancel()
	retryUntil := time.Now().Add(leaveRetryFor)
	for wait := leaveRetryMin; ; wait *= 2 {
		err := c.LeaveMember(ctx, pin, id)
		if errors.Is(err, ErrNoSession) || errors.Is(err, ErrUnauthorized) {
			return nil
		}
		if err == nil || !passing(err) || time.Now().Add(wait).After(retryUntil) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}

func passing(err error) bool {
	var status *statusError
	return errors.Is(err, ErrUnavailable) || errors.Is(err, ErrRateLimited) ||
		errors.As(err, &status) && status.code >= http.StatusInternalServerError
}

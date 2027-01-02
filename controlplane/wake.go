package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"
)

var (
	wakeLimit    = 30 * time.Second
	wakeConnect  = 10 * time.Second
	wakeSayAfter = 2 * time.Second
	wakeRetry    = time.Second
)

var ErrNoConnection = fmt.Errorf("%w: no connection", ErrUnavailable)

var errNoAnswerYet = errors.New("no answer yet")

// Wake waits for a control plane that may be asleep to answer.
func (c *Client) Wake(ctx context.Context) (Health, error) {
	return c.wake(ctx, func() {
		controlClientLog.Infof("waking Clubhouse up… this can take up to %d seconds", int(wakeLimit.Seconds()))
	})
}

// WakeQuietly is Wake for a caller that says itself what it waits for.
func (c *Client) WakeQuietly(ctx context.Context) (Health, error) {
	return c.wake(ctx, func() {})
}

func (c *Client) wake(ctx context.Context, sayWaking func()) (Health, error) {
	ctx, cancel := context.WithTimeout(ctx, wakeLimit)
	defer cancel()
	var connected atomic.Bool
	giveUp := time.AfterFunc(wakeConnect, func() {
		if !connected.Load() {
			cancel()
		}
	})
	defer giveUp.Stop()
	say := time.AfterFunc(wakeSayAfter, func() {
		if connected.Load() {
			sayWaking()
		}
	})
	defer say.Stop()

	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	var last error
	for {
		h, err := c.askAwake(ctx)
		if err == nil {
			c.wakeTried.Store(true)
			return h, nil
		}
		if !connected.Load() {
			return Health{}, fmt.Errorf("%w: %v", ErrNoConnection, err)
		}
		if !errors.Is(err, errNoAnswerYet) && ctx.Err() == nil {
			return Health{}, err
		}
		if ctx.Err() == nil || last == nil {
			last = err
		}
		select {
		case <-ctx.Done():
			return Health{}, fmt.Errorf("%w: %v", ErrUnavailable, last)
		case <-time.After(wakeRetry):
		}
	}
}

func (c *Client) askAwake(ctx context.Context) (Health, error) {
	req, err := newVersionedRequest(ctx, http.MethodGet, c.Base+"/healthz", nil)
	if err != nil {
		return Health{}, err
	}
	patient := *c.http()
	patient.Timeout = 0
	res, err := patient.Do(req)
	if err != nil {
		return Health{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	switch {
	case res.StatusCode == http.StatusUpgradeRequired:
		return Health{}, upgradeRequired("/healthz", b)
	case res.StatusCode >= http.StatusInternalServerError:
		return Health{}, fmt.Errorf("%w: %s", errNoAnswerYet, res.Status)
	case res.StatusCode >= 300:
		return Health{}, &statusError{code: res.StatusCode, text: "/healthz: " + res.Status}
	}
	var h Health
	return h, json.Unmarshal(b, &h)
}

// EnsureAwake is Wake for a client that has WakeFirst set and hasn't tried yet.
func (c *Client) EnsureAwake(ctx context.Context) error {
	if !c.WakeFirst || c.wakeTried.Load() {
		return nil
	}
	c.wakeMu.Lock()
	defer c.wakeMu.Unlock()
	if c.wakeTried.Load() {
		return nil
	}
	_, err := c.Wake(ctx)
	if ctx.Err() == nil {
		c.wakeTried.Store(true)
	}
	if errors.Is(err, ErrUnavailable) {
		return err
	}
	return nil
}

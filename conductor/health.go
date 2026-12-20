package conductor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

var ErrHealthUnknown = errors.New("the dev server's address is not known yet")

func HTTPHealthDynamic(urlFor func(ctx context.Context) string) func(ctx context.Context) error {
	client := sessionnet.LocalhostAwareClient()
	client.Timeout = 5 * time.Second
	return func(ctx context.Context) error {
		url := ""
		if urlFor != nil {
			url = urlFor(ctx)
		}
		if url == "" {
			return ErrHealthUnknown
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil
		}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("dev server unreachable at %s: %w", url, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 500 {
			return fmt.Errorf("dev server answered %s with %s", url, resp.Status)
		}
		return nil
	}
}

func SessionDevURL(ctx context.Context, client *controlplane.Client, pin string, host *canonical.Host) string {
	if client == nil {
		return ""
	}
	url, err := client.EndpointURL(ctx, pin, controlplane.EndpointDev)
	if err != nil {
		return ""
	}
	return url
}

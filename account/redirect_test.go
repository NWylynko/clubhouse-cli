package account_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestAccountCredentialsNeverFollowARedirectToAnotherHost(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	var mu sync.Mutex
	var leaked []string
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		if v := r.Header.Get(controlplane.AccountHeader); v != "" {
			leaked = append(leaked, r.URL.Path+" header "+v)
		}
		if strings.Contains(string(b), "club_rt_secret") {
			leaked = append(leaked, r.URL.Path+" body")
		}
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer elsewhere.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	c := controlplane.NewClient(redirector.URL)
	c.Account = func(context.Context) (string, error) { return "club_at_secret.secret", nil }
	ctx := context.Background()
	_, _ = c.Token(ctx, controlplane.TokenRequest{GrantType: controlplane.GrantRefreshToken, RefreshToken: "club_rt_secret.secret"})
	_ = c.Logout(ctx, "club_rt_secret.secret")
	_, _ = c.WhoAmI(ctx, "club_at_secret.secret")
	_, _ = c.AccountDevices(ctx, "club_at_secret.secret")
	_, _ = c.Claim(ctx, controlplane.ClaimRequest{PIN: "redir1", HostMachine: "h", MemberName: "n", MemberRole: controlplane.RoleHost})
	_, _ = c.JoinMember(ctx, "redir1", controlplane.MemberJoinRequest{Name: "n"})
	rctx, cancel := context.WithTimeout(ctx, 2e9)
	_, _ = c.Redeem(rctx, "redir1", controlplane.RedeemRequest{Name: "n", RequestID: "r"}, nil)
	cancel()
	mu.Lock()
	defer mu.Unlock()
	if len(leaked) != 0 {
		t.Fatalf("account credentials followed a redirect to another host: %v", leaked)
	}
}

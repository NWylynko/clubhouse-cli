package controlplane_test

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestEveryControlPlaneRequestCarriesTheClientVersionHeader(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())

	type seen struct{ method, path, version string }
	var mu sync.Mutex
	var got []seen
	record := func(r *http.Request) {
		mu.Lock()
		got = append(got, seen{r.Method, r.URL.Path, r.Header.Get(controlplane.VersionHeader)})
		mu.Unlock()
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		switch {
		case strings.HasSuffix(r.URL.Path, "/redeem"):
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: accepted\ndata: %s\n\n", `{"decision":"accepted","memberId":"m-ver"}`)
			w.(http.Flusher).Flush()
		case strings.HasSuffix(r.URL.Path, "/events"):
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: session\ndata: %s\n\n", `{"session":{"pin":"verhdr"},"events":[]}`)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"session":{"pin":"verhdr"}}`)
		}
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := controlplane.NewClient(srv.URL)

	if _, err := c.Claim(ctx, controlplane.ClaimRequest{PIN: "verhdr", MemberName: "host"}); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if _, err := c.ClaimLease(ctx, "verhdr", controlplane.LeaseRequest{Service: controlplane.ServiceGit, MemberID: "m-ver"}); err != nil {
		t.Fatalf("claim lease: %v", err)
	}
	if _, err := c.Redeem(ctx, "verhdr", controlplane.RedeemRequest{Name: "alice", RequestID: "req-ver"}, nil); err != nil {
		t.Fatalf("redeem: %v", err)
	}
	c.Watch(ctx, "verhdr")
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, s := range got {
			if strings.HasSuffix(s.path, "/events") {
				return true
			}
		}
		return false
	}, "the watch stream never opened")
	cancel()
	c.PublishEventBestEffort(ctx, "verhdr", "sync.pushed", nil)
	c.FlushBuffer(context.Background())

	mu.Lock()
	defer mu.Unlock()
	if len(got) < 5 {
		t.Fatalf("only %d requests reached the server: %+v", len(got), got)
	}
	var bare []string
	for _, s := range got {
		if s.version != controlplane.ClientVersion {
			bare = append(bare, fmt.Sprintf("%s %s (version header %q)", s.method, s.path, s.version))
		}
	}
	if len(bare) > 0 {
		t.Fatalf("these requests reached the control plane without %s=%s:\n\t%s",
			controlplane.VersionHeader, controlplane.ClientVersion, strings.Join(bare, "\n\t"))
	}
}

func TestEveryControlPlaneRequestIsBuiltByTheOneHelper(t *testing.T) {
	const helper = "newVersionedRequest"
	src := filepath.Join("..", "..", "clubhouse-cli", "controlplane")
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var offenders []string
	sawHelper := false
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(src, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fn.Name.Name == helper {
				sawHelper = true
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || pkg.Name != "http" || !strings.HasPrefix(sel.Sel.Name, "NewRequest") {
					return true
				}
				if fn.Name.Name == helper {
					return true
				}
				offenders = append(offenders, fmt.Sprintf("%s: %s builds http.%s directly",
					name, fn.Name.Name, sel.Sel.Name))
				return true
			})
		}
	}
	if !sawHelper {
		t.Fatalf("no %s in this package — every control-plane request must be built by one helper "+
			"so a future call site cannot ship without %s (plan 48 step 2)", helper, controlplane.VersionHeader)
	}
	if len(offenders) > 0 {
		t.Fatalf("these build a control-plane request outside %s, so they carry no %s:\n\t%s",
			helper, controlplane.VersionHeader, strings.Join(offenders, "\n\t"))
	}
}

func carriesClientVersionStamp(makefile, flags string) bool {
	const stamped = "controlplane.ClientVersion"
	assignments := map[string]string{}
	for _, line := range strings.Split(makefile, "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(name), "+:?"))
		assignments[name] += value
	}
	value := assignments[flags]
	if strings.Contains(value, stamped) {
		return true
	}
	for name, v := range assignments {
		if strings.Contains(v, stamped) && strings.Contains(value, "$("+name+")") {
			return true
		}
	}
	return false
}

func waitFor(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(msg)
}

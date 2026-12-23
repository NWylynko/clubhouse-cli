package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/nwylynko/clubhouse-cli/cli"
	"github.com/nwylynko/clubhouse-cli/share"
	"github.com/spf13/pflag"
)

var npmShareFlags = regexp.MustCompile(`(?s)const SHARE_FLAGS = new Set\(\[(.*?)\]\);`)
var npmFlagLiteral = regexp.MustCompile(`"(-[^"]+)"`)

func TestTheNpmWrapperKnowsExactlyTheFlagsClubShareAccepts(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "npm", "lib", "club.js"))
	if err != nil {
		t.Fatal(err)
	}
	m := npmShareFlags.FindSubmatch(b)
	if m == nil {
		t.Fatal("npm/lib/club.js has no SHARE_FLAGS set")
	}
	var got []string
	for _, lit := range npmFlagLiteral.FindAllSubmatch(m[1], -1) {
		got = append(got, string(lit[1]))
	}
	share := child(cli.NewRootCmd(), "share")
	var want []string
	add := func(f *pflag.Flag) {
		want = append(want, "--"+f.Name)
		if f.Shorthand != "" {
			want = append(want, "-"+f.Shorthand)
		}
	}
	share.Flags().VisitAll(add)
	share.InheritedFlags().VisitAll(add)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("npx clubhouse.sh runs club share only when every flag is one share accepts, so SHARE_FLAGS in npm/lib/club.js must list exactly share's flags\n got: %v\nwant: %v", got, want)
	}
}

var npmAgentEnv = regexp.MustCompile(`(?s)const AGENT_ENV = \[(.*?)\];`)

func TestTheNpmWrapperDetectsTheSameAgentsAsClubShare(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "npm", "lib", "club.js"))
	if err != nil {
		t.Fatal(err)
	}
	m := npmAgentEnv.FindSubmatch(b)
	if m == nil {
		t.Fatal("npm/lib/club.js has no AGENT_ENV list")
	}
	var got []string
	for _, lit := range regexp.MustCompile(`"([^"]+)"`).FindAllSubmatch(m[1], -1) {
		got = append(got, string(lit[1]))
	}
	want := append(share.AgentEnvNames(), "CI")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("AGENT_ENV in npm/lib/club.js must list what share.DetectAgent looks for\n got: %v\nwant: %v", got, want)
	}
}

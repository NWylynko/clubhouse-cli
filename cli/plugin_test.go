package cli_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/cli"
	"github.com/spf13/cobra"
)

var (
	pluginShellCall = regexp.MustCompile("npx clubhouse\\.sh([^`\\n]*)")
	pluginScriptArg = regexp.MustCompile(`club\([^,]+, \[([^\]]*)\]\)`)
	pluginLiteral   = regexp.MustCompile(`"([^"]*)"`)
)

func TestThePluginOnlyRunsCommandsAndFlagsClubHas(t *testing.T) {
	var calls [][]string
	err := filepath.WalkDir(filepath.Join("..", "plugin"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		switch filepath.Ext(path) {
		case ".md":
			for _, m := range pluginShellCall.FindAllStringSubmatch(string(b), -1) {
				calls = append(calls, append([]string{path}, strings.Fields(m[1])...))
			}
		case ".js":
			for _, m := range pluginScriptArg.FindAllStringSubmatch(string(b), -1) {
				call := []string{path}
				for _, lit := range pluginLiteral.FindAllStringSubmatch(m[1], -1) {
					call = append(call, lit[1])
				}
				calls = append(calls, call)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) < 6 {
		t.Fatalf("found %d club invocations in plugin/, expected the join, sync, pull and hook calls: %v", len(calls), calls)
	}
	for _, call := range calls {
		file, args := call[0], call[1:]
		cmd := cli.NewRootCmd()
		i := 0
		for ; i < len(args); i++ {
			sub := child(cmd, args[i])
			if sub == nil {
				break
			}
			cmd = sub
		}
		if cmd.Parent() == nil && i < len(args) && !strings.HasPrefix(args[i], "-") {
			t.Errorf("%s: `npx clubhouse.sh %s`: club has no command %q", file, strings.Join(args, " "), args[i])
			continue
		}
		for _, a := range args[i:] {
			if !strings.HasPrefix(a, "--") {
				continue
			}
			name := strings.SplitN(strings.TrimPrefix(a, "--"), "=", 2)[0]
			if cmd.Flags().Lookup(name) == nil && cmd.InheritedFlags().Lookup(name) == nil {
				t.Errorf("%s: `npx clubhouse.sh %s`: `%s` has no flag --%s", file, strings.Join(args, " "), cmd.CommandPath(), name)
			}
		}
	}
}

func child(cmd *cobra.Command, name string) *cobra.Command {
	for _, c := range cmd.Commands() {
		if c.Name() == name || c.HasAlias(name) {
			return c
		}
	}
	return nil
}

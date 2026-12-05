package cli

import (
	"fmt"

	"github.com/nwylynko/clubhouse-cli/starter"
	"github.com/spf13/cobra"
)

func newStacksCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stacks",
		Short: "List the starter projects `club --stack <id>` can generate, and whether each runs on this machine",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "starters for `club --stack <id>` (✓ this machine has the toolchain; a managed box has them all)\n")
			for _, l := range starter.Languages {
				fmt.Fprintf(out, "\n  %s\n", l.Label)
				for _, s := range starter.ForLanguage(l.Key) {
					mark, note := "✓", ""
					if r := s.Unavailable(starter.Local{}); r != "" {
						mark, note = "✗", r
					}
					fmt.Fprintf(out, "  %s %-14s %-22s %s\n", mark, s.ID, s.Label, note)
				}
			}
			fmt.Fprintf(out, "\n  ✓ %-14s %s\n", starter.Empty, "no starter: an empty project")
			return nil
		},
	}
}

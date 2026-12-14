package cli

import (
	"github.com/nwylynko/clubhouse-cli/update"
	"github.com/spf13/cobra"
)

var updateBinaryDir = update.BinaryDir

func runUpdate(cmd *cobra.Command, _ []string) error {
	dir, err := updateBinaryDir()
	if err != nil {
		return err
	}
	if how := update.UpdateCommand(dir); how != "club update" {
		return plainError("this club came from npm, so `club update` can't replace it: npm puts its own copy back on the next run. Update it with: " + how)
	}
	return update.Apply(cmd.Context(), cmd.OutOrStdout(), dir)
}

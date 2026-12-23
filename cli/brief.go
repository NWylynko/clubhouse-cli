package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/contracts"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/syncengine"
	"github.com/spf13/cobra"
)

func newBriefCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   `brief ["<one line>"]`,
		Short: "Print the session's brief (what we're building), or set it for everyone",
		Long: "With no argument, prints the brief. With one, records it in .club/brief.md,\n" +
			"rewrites the \"What we're building\" section of AGENTS.md, and syncs both, so every\n" +
			"member's agent reads it after its next `club pull`. Any member can set it.",
		RunE: runBrief,
	}
	addPinFlag(c)
	return c
}

func runBrief(cmd *cobra.Command, args []string) error {
	s, p, err := sessionCtx(cmd)
	if err != nil {
		return err
	}
	work := workDir(p)
	out := cmd.OutOrStdout()
	brief := strings.Join(strings.Fields(strings.Join(args, " ")), " ")
	if brief == "" {
		b, _ := os.ReadFile(filepath.Join(work, filepath.FromSlash(contracts.BriefFile)))
		if cur := strings.TrimSpace(string(b)); cur != "" {
			fmt.Fprintln(out, cur)
			return nil
		}
		fmt.Fprintln(out, `no brief yet — set one with: club brief "what we're building"`)
		return nil
	}

	ctx := context.Background()
	if dirty := unsyncedFiles(ctx, work); len(dirty) > 0 {
		return fmt.Errorf("club brief publishes only the brief, and this work tree has unsynced changes: %s\n"+
			"finish them and `club sync --intent \"…\"` first, then run club brief again", strings.Join(dirty, ", "))
	}
	branch := s.Branch
	if branch == "" {
		branch = "client/local"
	}
	id := sbGit.SessionIdentity(s.Branch, s.PIN)
	followHost(ctx, s, p, id)
	if _, err := syncengine.Pull(ctx, work, "origin", mirrorDir(p), "", id); err != nil {
		return fmt.Errorf("bring in the latest main before changing the brief: %w", err)
	}
	path := filepath.Join(work, filepath.FromSlash(contracts.BriefFile))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(brief+"\n"), 0o644); err != nil {
		return err
	}
	if conductor.HasProject(ctx, work, s.PIN) {
		if err := conductor.MarkSetUp(work, "skipped: the brief was set with club brief on a session that already had a project"); err != nil {
			return err
		}
	}
	if err := contracts.Install(work, s.PIN); err != nil {
		return err
	}
	intent := "brief: " + brief
	if _, err := syncengine.Sync(ctx, work, branch, "origin", mirrorDir(p), intent, id, throughMove(s, p, id)); err != nil {
		return err
	}
	syncengine.AnnouncePushed(ctx, controlClient(cmd), s.PIN, clientName(), branch, work, intent)
	fmt.Fprintf(out, "brief set: %s\nsynced — every agent sees it in AGENTS.md after its next `club pull`\n", brief)
	return nil
}

func unsyncedFiles(ctx context.Context, work string) []string {
	status, err := sbGit.Output(ctx, work, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil
	}
	var dirty []string
	for _, line := range strings.Split(status, "\n") {
		if len(line) < 4 {
			continue
		}
		dirty = append(dirty, strings.TrimSpace(line[3:]))
	}
	return dirty
}

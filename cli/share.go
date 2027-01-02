package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/firstrun"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/share"
	"github.com/nwylynko/clubhouse-cli/update"
	"github.com/spf13/cobra"
)

func newShareCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "share",
		Short: "Share this folder with your team in one step: start a session from it and print the join link",
		Long: "Starts a Clubhouse session from the repo you're in and prints the join link for the team chat.\n" +
			"Shares what's committed (one branch). Uncommitted changes stay on this machine. Env and\n" +
			"secret files (.env*, keys, credentials) are left out and listed. No sign-in needed.\n\n" +
			"A person gets one prompt. A coding agent (no terminal, or an agent environment) is never\n" +
			"prompted: when the defaults are safe it starts the session in the background and prints the\n" +
			"join link; when only a person can answer (which branch, commit first, which folder) it prints\n" +
			"the one question to ask and the exact command to run after. --agent forces agent mode; --yes\n" +
			"accepts the defaults.",
		Args: cobra.NoArgs,
		RunE: runShare,
	}
	c.Flags().Bool("agent", false, "agent mode: never prompt; print the questions and the rerun command (default: auto-detected)")
	c.Flags().BoolP("yes", "y", false, "accept the defaults for every question not given as a flag")
	c.Flags().Bool("json", false, "in agent mode, print the questions as JSON")
	c.Flags().String("branch", "", "local branch to share (default: the current branch)")
	c.Flags().String("host", share.HostLaptop, "where the session's server runs: laptop or box")
	c.Flags().Bool("commit-first", true, "when the repo has no commits yet, commit what's here first (env/secret files left out)")
	c.Flags().String("from", "", "outside a git repo: folder (make this folder a repo and share it) or new (start a new blank app)")
	c.Flags().String("stack", "", "with --from=new: starter to build from (club stacks lists them)")
	c.Flags().String("prompt", "", "with --from=new: one line saying what you're building")
	addSandboxFlag(c)
	c.Flags().Bool("foreground", false, "run the session in this process even in agent mode")
	_ = c.Flags().MarkHidden("foreground")
	return c
}

func runShare(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	out := cmd.OutOrStdout()
	agent := share.DetectAgent(os.Getenv, isCharDevice(os.Stdin), isCharDevice(os.Stdout)).Agent
	if cmd.Flags().Changed("agent") {
		agent, _ = cmd.Flags().GetBool("agent")
	}
	yes, _ := cmd.Flags().GetBool("yes")
	asJSON, _ := cmd.Flags().GetBool("json")
	foreground, _ := cmd.Flags().GetBool("foreground")
	if _, err := rememberSandboxFlag(cmd); err != nil {
		return err
	}

	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	repo, err := share.Inspect(ctx, wd)
	if err != nil {
		return err
	}
	sit := share.Situation{Repo: repo, BoxesOff: boxesOff(ctx, cmd)}
	ans, set, err := shareAnswers(cmd, sit)
	if err != nil {
		return err
	}
	if repo.Guarded && (repo.IsRepo || ans.From != share.FromNew) {
		return fmt.Errorf("%w, or start a new blank app with `%s`", share.GuardFolder(repo.Root), update.Club("share --from=new"))
	}
	preview := share.PreviewShare(ctx, repo, ans.Branch)
	hint := share.UncommittedHint(repo.Uncommitted)
	if agent && !yes {
		twoWay := true
		if repo.IsRepo && repo.HasCommits {
			if c, err := share.SecretsInHistory(ctx, repo, ans.Branch); err == nil && len(c) > 0 {
				twoWay = false
			}
		}
		hint = share.SyncHint(repo.Uncommitted, twoWay)
	}
	invoked := os.Getenv(update.InvokedEnv)
	if invoked == "" {
		invoked = "club share"
	}
	if cmd.Flags().Changed("agent") && agent {
		invoked += " --agent"
	}

	switch {
	case agent && !foreground:
		if !yes && len(sit.NeedsHuman(set)) > 0 {
			if asJSON {
				fmt.Fprint(out, share.AgentJSON(sit, invoked, preview, hint))
			} else {
				fmt.Fprint(out, share.AgentBlock(sit, invoked, preview, hint))
			}
			return nil
		}
		if ans.Host == share.HostBox && sit.BoxesOff != "" {
			return fmt.Errorf("hosted boxes are unavailable right now: %s — rerun with --host=laptop", sit.BoxesOff)
		}
		sb := leaveSandboxToBackground(ctx, cmd, out, false)
		return startShareInBackground(ctx, out, sit.Flags(ans), asJSON, sb)
	case yes, agent:
	default:
		fmt.Fprint(out, share.HumanPrompt(sit, preview, hint))
		line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		reply, err := share.ParseReply(sit, ans, line)
		if err != nil {
			return err
		}
		if reply.Cancel {
			fmt.Fprintln(out, "cancelled — nothing was started")
			return nil
		}
		ans = reply.Answers
	}
	return startShare(ctx, cmd, sit, ans, agent, nil)
}

func startShare(ctx context.Context, cmd *cobra.Command, sit share.Situation, ans share.Answers, agent bool, extra []string) error {
	out, repo := cmd.OutOrStdout(), sit.Repo
	if ans.Host == share.HostBox && sit.BoxesOff != "" {
		return fmt.Errorf("hosted boxes are unavailable right now: %s — rerun with --host=laptop", sit.BoxesOff)
	}

	base := append([]string{}, extra...)
	if controlFlag != "" {
		base = append(base, "--control", controlFlag)
	}
	if agent {
		base = append(base, "--no-console")
	}
	onBox := func(args []string) []string {
		if ans.Host == share.HostBox {
			return append(args, "--box")
		}
		return args
	}

	if !repo.IsRepo && ans.From == share.FromNew {
		args := onBox(base)
		if ans.Host == share.HostLaptop && cmd.Flags().Changed("host") {
			args = append(args, "--box=false")
		}
		if ans.Stack != "" {
			args = append(args, "--stack", ans.Stack)
		}
		if ans.Prompt != "" {
			args = append(args, "--prompt", ans.Prompt)
		}
		if agent || ans.Stack != "" || ans.Prompt != "" {
			args = append(args, "--interactive=false")
		}
		return delegateRoot(ctx, cmd, args)
	}

	if !repo.HasCommits {
		if !ans.CommitFirst {
			return plainError("a session starts from a commit, and this folder has none — rerun with --commit-first, or commit yourself first")
		}
		var prep share.Prepared
		var err error
		repo, prep, err = share.CommitFirst(ctx, repo)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "committed %d files in %s\n", prep.Committed, repo.Root)
		if len(prep.Ignored) > 0 {
			fmt.Fprintf(out, "added to .gitignore: %s\n", strings.Join(prep.Ignored, ", "))
		}
		ans.Branch = repo.DefaultBranch()
	}

	committed, err := share.SecretsInHistory(ctx, repo, ans.Branch)
	if err != nil {
		return err
	}
	if len(committed) == 0 {
		shared := share.PreviewShare(ctx, repo, ans.Branch)
		fmt.Fprintf(out, "sharing %s, with its history\n", shared.Summary())
		args := append(base, "--seed-repo", repo.Root, "--seed-branch", ans.Branch,
			"--source-folder", repo.Root, "--source-branch", ans.Branch, "--interactive=false")
		if ans.Host == share.HostBox {
			fmt.Fprintln(out, share.ThenBoxLine)
			args = append(args, "--then-box")
		}
		printShareNotes(out, shared, share.SyncHint(repo.Uncommitted, true))
		return delegateRoot(ctx, cmd, args)
	}

	ex, err := share.Export(ctx, repo, ans.Branch)
	if err != nil {
		return err
	}
	defer ex.Cleanup()
	shared := share.Preview{Branch: ans.Branch, Files: ex.Files, LeftOut: mergeSorted(ex.LeftOut, share.LocalSecrets(ctx, repo))}
	fmt.Fprintf(out, "sharing %s\n", shared.Summary())
	fmt.Fprintln(out, share.CopySeedLine(committed))
	printShareNotes(out, shared, share.SyncHint(repo.Uncommitted, false))
	tip, err := sbGit.Output(ctx, repo.Root, "rev-parse", "refs/heads/"+ans.Branch)
	if err != nil {
		return err
	}
	return delegateRoot(ctx, cmd, append(onBox(base), "--seed", ex.Dir, "--source-folder", repo.Root, "--source-branch", ans.Branch,
		"--source-base", strings.TrimSpace(tip), "--interactive=false"))
}

func shareFromForm(cmd *cobra.Command, plan firstrun.Plan) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	out := cmd.OutOrStdout()
	if _, err := rememberSandboxFlag(cmd); err != nil {
		return err
	}
	repo, err := share.Inspect(ctx, plan.Repo.Root)
	if err != nil {
		return err
	}
	if repo.Guarded {
		return share.GuardFolder(repo.Root)
	}
	if !repo.IsRepo {
		return plainError("  " + plan.Repo.Root + " isn't a git repo any more, so nothing was started.")
	}
	sit := share.Situation{Repo: repo, BoxesOff: plan.BoxesOff}
	ans := sit.Defaults()
	if repo.HasBranch(plan.ShareBranch) {
		ans.Branch = plan.ShareBranch
	}
	if plan.Box {
		ans.Host = share.HostBox
	}
	if !repo.HasCommits {
		if p := share.PreviewShare(ctx, repo, ans.Branch); p.Files > 0 || len(p.LeftOut) > 0 {
			fmt.Fprint(out, share.CommitPrompt(p))
			line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			reply, perr := share.ParseReply(sit, ans, line)
			if perr != nil {
				return perr
			}
			if reply.Cancel || err != nil && line == "" {
				fmt.Fprintln(out, "cancelled — nothing was started")
				return nil
			}
		}
	}
	return startShare(ctx, cmd, sit, ans, false, shareAgentFlags(cmd, plan))
}

func shareAgentFlags(cmd *cobra.Command, plan firstrun.Plan) []string {
	var args []string
	for _, r := range []struct {
		flag  string
		agent firstrun.Agent
	}{{"--agent-merger", plan.Merger}, {"--agent-watcher", plan.Watcher}, {"--agent-setup", plan.Setup}} {
		if r.agent.Harness == "" {
			continue
		}
		v := r.agent.Harness
		if r.agent.Model != "" {
			v += ":" + r.agent.Model
		}
		args = append(args, r.flag, v)
	}
	if off, _ := cmd.Flags().GetBool("no-console"); off {
		args = append(args, "--no-console")
	}
	return args
}

func printShareNotes(out io.Writer, p share.Preview, hint string) {
	if n := p.SecretNote(); n != "" {
		fmt.Fprintln(out, n)
	}
	if hint != "" {
		fmt.Fprintln(out, hint)
	}
	fmt.Fprintln(out)
}

func shareAnswers(cmd *cobra.Command, sit share.Situation) (share.Answers, map[string]bool, error) {
	a := sit.Defaults()
	set := map[string]bool{}
	for _, f := range []string{"branch", "host", "commit-first", "from", "stack", "prompt"} {
		set[f] = cmd.Flags().Changed(f)
	}
	if set["branch"] {
		a.Branch, _ = cmd.Flags().GetString("branch")
		if !sit.Repo.HasBranch(a.Branch) {
			return a, set, fmt.Errorf("--branch %s: no such local branch (have: %s)", a.Branch, strings.Join(sit.Repo.Branches, ", "))
		}
	}
	if set["host"] {
		a.Host, _ = cmd.Flags().GetString("host")
		if a.Host != share.HostLaptop && a.Host != share.HostBox {
			return a, set, fmt.Errorf("--host %s: want laptop or box", a.Host)
		}
	}
	if set["commit-first"] {
		a.CommitFirst, _ = cmd.Flags().GetBool("commit-first")
	}
	if set["from"] {
		a.From, _ = cmd.Flags().GetString("from")
		if a.From != share.FromFolder && a.From != share.FromNew {
			return a, set, fmt.Errorf("--from %s: want folder or new", a.From)
		}
		if sit.Repo.IsRepo {
			return a, set, fmt.Errorf("--from only applies outside a git repo, and %s is one", sit.Repo.Root)
		}
	}
	a.Stack, _ = cmd.Flags().GetString("stack")
	a.Prompt, _ = cmd.Flags().GetString("prompt")
	if (a.Stack != "" || a.Prompt != "") && sit.Repo.IsRepo {
		return a, set, fmt.Errorf("--stack and --prompt start a new blank app; this folder is already a repo (run `%s` elsewhere for a new app)", update.Club("--stack"))
	}
	if a.Stack != "" || a.Prompt != "" {
		if set["from"] && a.From != share.FromNew {
			return a, set, errors.New("--stack and --prompt go with --from=new")
		}
		a.From, set["from"] = share.FromNew, true
	}
	return a, set, nil
}

func boxesOff(ctx context.Context, cmd *cobra.Command) string {
	h, err := controlClient(cmd).Wake(ctx)
	if err != nil {
		return ""
	}
	if h.Boxes == controlplane.BoxesOff || h.Boxes == controlplane.BoxesFull {
		if h.BoxesReason != "" {
			return h.BoxesReason
		}
		return "none free"
	}
	return ""
}

var shareDelegate func(args []string) error

func delegateRoot(ctx context.Context, cmd *cobra.Command, args []string) error {
	if shareDelegate != nil {
		return shareDelegate(args)
	}
	root := NewRootCmd()
	root.SetArgs(args)
	root.SetIn(cmd.InOrStdin())
	root.SetOut(cmd.OutOrStdout())
	root.SetErr(cmd.ErrOrStderr())
	return root.ExecuteContext(ctx)
}

func mergeSorted(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append(append([]string{}, a...), b...) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

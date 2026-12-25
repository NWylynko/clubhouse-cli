package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/spf13/cobra"
)

var traceOnce sync.Once

func setupTracing() {
	traceOnce.Do(func() {
		gitLog := logx.New("git")
		sbGit.Trace = func(dir string, args []string, dur time.Duration, err error) {
			if !logx.DebugEnabled() {
				return
			}
			where := dir
			if where == "" {
				where = "-"
			}
			if err != nil {
				gitLog.Debugf("%s  (%s, %s) FAILED: %v", argline(args), where, dur.Round(time.Millisecond), err)
				return
			}
			gitLog.Debugf("%s  (%s, %s)", argline(args), where, dur.Round(time.Millisecond))
		}
	})
}

func argline(args []string) string {
	const max = 8
	if len(args) <= max {
		return "git " + join(args)
	}
	return "git " + join(args[:max]) + " …"
}

func join(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		out += strings.ReplaceAll(a, "\n", "⏎")
	}
	return out
}

var Version = "0.0.0-dev"

const agentHelp = `For coding agents (no terminal): start in the background with --no-console and
a log file. Your club keeps running for the whole session, so never start it in
the foreground of a tool call.

  Share: club share --agent   shares the repo you're in with your team: prints the
         questions with their defaults and the exact command to rerun with answers.
  Start: nohup club --no-console --prompt "what we're building" > club.log 2>&1 &
         The PIN is on the log line "session minted as <PIN>"; the session is
         ready at "session <PIN> live".
  Brief: club brief "what we're building" --pin <PIN>   sets or changes it (any member can)
  Admit: club members --pin <PIN>               lists who is waiting to join
         club members accept <id> --pin <PIN>   lets one in (any member can)
  Join:  club join <PIN> --wait --name <name>
         Joins in the background and waits until you're let in: prints
         "admitted" and the work tree ~/.club/sessions/<PIN>/work (exit 0), or
         "declined" (exit 2). If your tool call times out, run it again.
         club status --pin <PIN> prints waiting, admitted, declined or not running.
         Once admitted, read the work tree's AGENTS.md and follow it.
  Leave: club leave --pin <PIN>   this machine leaves; club join brings it back
  End:   club end --pin <PIN> --yes   ends it for everyone — only if your human asks`

var controlFlag string

func stub(plan string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		fmt.Fprintf(cmd.OutOrStdout(), "%s: not implemented yet — see %s\n", cmd.CommandPath(), plan)
		return nil
	}
}

func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "club",
		Short: "Coordinate many AI agents building one live product",
		Long: "Clubhouse lets multiple AI agents dump code into one project at once and keeps the\n" +
			"result coherent and runnable. Run with no arguments to start a session, or\n" +
			"`club join <pin>` (or just `club <pin>`) to join one. Most verbs are invoked by\n" +
			"your agent (via the contract club installs into the repo), not by you.\n\n" +
			agentHelp,
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          runHost,
	}
	root.SetVersionTemplate("{{.Name}} version {{.Version}} (wire " + controlplane.ClientVersion + ")\n")
	addHostFlags(root)
	root.Flags().Bool("interactive", false, "ask the first-run questions (default: auto — only on a terminal, and never with --once)")
	root.Flags().Bool("box", false, "run this session on a box the control plane provisions (no ssh target, no docker here)")
	root.Flags().String("box-ssh", "", "BYO: provision the box on a machine you own — <user@host>, or `local` for this machine")
	root.Flags().String("agent-merger", "", "agent for the merger role as harness[:model] (overrides --conductor)")
	root.Flags().String("agent-watcher", "", "agent for the error-watcher role as harness[:model] (overrides --conductor)")
	root.Flags().String("agent-setup", "", "agent for the setup role as harness[:model] (overrides --conductor)")
	root.Flags().String("seed-repo", "", "start main from this repo's real history on --seed-branch (used by club share)")
	root.Flags().String("seed-branch", "", "with --seed-repo: the branch whose history becomes main")
	root.Flags().String("source-folder", "", "the folder the session was shared from, so `club sync` works there (used by club share)")
	root.Flags().String("source-branch", "", "with --source-folder: the branch that folder shares")
	root.Flags().String("source-base", "", "with --source-folder: the commit the session's files were copied from")
	root.Flags().Bool("then-box", false, "once the session is live on this machine, move it onto a hosted box (used by club share)")
	for _, f := range []string{"source-folder", "source-branch", "source-base", "then-box"} {
		_ = root.Flags().MarkHidden(f)
	}
	_ = root.Flags().MarkHidden("seed-repo")
	_ = root.Flags().MarkHidden("seed-branch")
	addSandboxFlag(root)
	root.Flags().String("mirror", "", "git URL for the durability snapshot; the token is read from $GITHUB_TOKEN/$GH_TOKEN here and never published")
	root.PersistentFlags().StringVar(&controlFlag, "control", "", "control plane URL (default: "+controlplane.DefaultURL+")")

	hostCmd := &cobra.Command{
		Use:    "_host",
		Short:  "Serve a session under a given PIN (internal: used by `box add`)",
		Hidden: true,
		RunE:   runHost,
	}
	addHostFlags(hostCmd)
	hostCmd.Flags().String("pin", "", "session PIN to serve (≥6 alphanumeric)")
	hostCmd.Flags().Bool("takeover", false, "claim this PIN even if another member serves its git")
	_ = hostCmd.Flags().MarkHidden("takeover")

	join := &cobra.Command{
		Use:   "join <pin>",
		Short: "Join a session by PIN and bootstrap this laptop's agent into the game",
		Args:  cobra.MaximumNArgs(1),
		RunE:  runJoin,
	}
	join.Flags().String("name", "", "your name in the session, also your branch (default: this computer's username, or its hostname for shared accounts like root or node)")
	join.Flags().Bool("wait", false, "join in the background and wait until you're let in: prints admitted and the work tree (exit 0), declined (exit 2), or still waiting at --timeout (exit 3)")
	addSandboxFlag(join)
	join.Flags().Duration("timeout", 0, "with --wait, stop waiting after this long (e.g. 90s); the join keeps running in the background")
	addConsoleFlag(join)

	syncCmd := &cobra.Command{
		Use:   "sync",
		Short: "Pull + integrate the latest main, then push your finished work (run at each task boundary)",
		Long: "Pull + integrate the latest main, then push your finished work (run at each task boundary).\n\n" +
			"In a folder you shared with `club share`, it carries your commits and uncommitted changes up\n" +
			"(env/secret files left out; new files only once you `git add` them, and it lists the ones it left),\n" +
			"syncs, then merges teammates' work into your current branch with a\n" +
			"normal git merge. It never resets or rewrites your history. It stops and says why if you're on\n" +
			"another branch, teammates changed files you have uncommitted edits in, or the sync would take back\n" +
			"changes you synced earlier (you discarded them here; --yes to remove them for the team too).\n" +
			"Caches and build output (node_modules/, .godot/, Unity's Library/, DerivedData/, .gradle/ …) never sync.\n" +
			"A change over 4000 files or 40 MiB stops with the biggest paths listed; --force syncs it anyway.\n" +
			"A session started from a copy of the files (a secret in the history) syncs one way only.",
		RunE: runSync,
	}
	addPinFlag(syncCmd)
	addIntentFlag(syncCmd)
	addDuringDemoFlag(syncCmd)
	syncCmd.Flags().Bool("yes", false, "in a folder you shared: sync even if it removes changes you synced from here earlier")
	addForceFlag(syncCmd)

	push := &cobra.Command{
		Use:   "push",
		Short: "Push your finished work up to the merger (internal half of sync)",
		RunE:  runPush,
	}
	addPinFlag(push)
	addIntentFlag(push)
	addDuringDemoFlag(push)
	addForceFlag(push)

	pull := &cobra.Command{
		Use:   "pull",
		Short: "Pull + integrate the latest main into your branch (internal half of sync)",
		RunE:  runPull,
	}
	addPinFlag(pull)
	addForceFlag(pull)

	repoint := &cobra.Command{
		Use:   "repoint",
		Short: "Retarget this work tree's origin at wherever the session's git is served now (auto on sync; use for forced moves)",
		RunE:  runRepoint,
	}
	repoint.Flags().String("to", "", "git URL to point origin at (default: resolve PIN via control plane)")
	addPinFlag(repoint)

	runCmd := &cobra.Command{
		Use:                "run",
		Hidden:             true,
		DisableFlagParsing: true,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("`club run` was removed. To run a command in your own work tree, `club open` and run it there. To run it on the session's box, use `club box run <cmd>`.")
		},
	}

	devSetupCmd := &cobra.Command{
		Use:                "dev-setup",
		Hidden:             true,
		DisableFlagParsing: true,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("`club dev-setup` was removed. Use `club dev`: it installs and starts your branch's dev server in the sandbox, and prints its URL.")
		},
	}

	conductorCmd := &cobra.Command{
		Use:    "conductor",
		Short:  "Run the conductor fleet against the session's git (internal)",
		Hidden: true,
		RunE:   runConductor,
	}
	conductorCmd.Flags().Bool("once", false, "tick the fleet once and exit")
	conductorCmd.Flags().String("remote", "", "git URL of the session's git to drive; empty = wherever it is served now, or this machine's main/ when nobody serves it")
	addPinFlag(conductorCmd)
	daemon := &cobra.Command{
		Use:    "_daemon",
		Short:  "The long-running join daemon: keep the local main mirror fresh (internal)",
		Hidden: true,
		RunE:   runDaemon,
	}
	daemon.Flags().Bool("once", false, "refresh the mirror once and exit")
	addPinFlag(daemon)

	elect := &cobra.Command{
		Use:   "elect",
		Short: "Elect this laptop's harness CLI as the conductor runner for a remote/cloud box",
		Long: "For a cloud box someone else owns, elect this machine as the conductor runner.\n" +
			"AI roles shell out to your local harness CLI (Claude Code / Codex / Cursor) under\n" +
			"your subscription — login never lands on the box. Local machines do not need election.",
		RunE: runElect,
	}
	elect.Flags().String("name", "", "elector name (default: session branch or $USER)")
	elect.Flags().String("harness", "", "harness CLI: claude|codex|grok (default: first installed)")
	elect.Flags().String("model", "", "optional model override")
	elect.Flags().Bool("revoke", false, "revoke the current harness-runner election")
	elect.Flags().Bool("self", false, "self-elect as local conductor (no remote box)")
	elect.Flags().String("box", "", "remote box work root to install the runner marker into")
	addPinFlag(elect)

	take := &cobra.Command{
		Use:   "take <git|dev|conductor|all>",
		Short: "Run a session service on this machine (refused while another member is serving it)",
		Long: "Claim a service lease for this machine. Services are placed automatically —\n" +
			"this is the override, and the way a returning creator picks its services back up.\n" +
			"A service another member is actively serving is NOT taken: hand it off from there,\n" +
			"or use --force only for an owner that has wedged.",
		Args: cobra.ExactArgs(1),
		RunE: runTake,
	}
	take.Flags().Bool("force", false, "take a service from a LIVE owner (wedged-owner escape hatch)")
	addPinFlag(take)

	handOff := &cobra.Command{
		Use:   "hand-off <git|dev|conductor|all>",
		Short: "Give a session service up, so another member takes it over",
		Args:  cobra.ExactArgs(1),
		RunE:  runHandOff,
	}
	handOff.Flags().String("to", "", "member to hand it to (default: whoever ranks best)")
	addPinFlag(handOff)

	services := &cobra.Command{
		Use:   "services",
		Short: "Show where each session service is running right now",
		RunE:  runServices,
	}
	addPinFlag(services)

	mon := &cobra.Command{
		Use:   "monitor",
		Short: "Live read-only view of a session: members, endpoints, convergence",
		RunE:  runMonitor,
	}
	mon.Flags().Bool("once", false, "print one snapshot and exit (scripting / CI)")
	mon.Flags().Bool("json", false, "emit the resolved session as JSON from the control plane")
	mon.Flags().Bool("local", false, "read local disk only (skip control plane)")
	mon.Flags().Duration("interval", 2*time.Second, "refresh interval")
	addPinFlag(mon)

	updateCmd := &cobra.Command{
		Use:   "update",
		Short: "Replace this club with the latest release",
		Args:  cobra.NoArgs,
		RunE:  runUpdate,
	}

	root.AddCommand(hostCmd, join, syncCmd, push, pull, repoint, runCmd, conductorCmd, daemon, elect, take, handOff, services, newStatusCmd(), newBriefCmd(), newMembersCmd(), newAccessCmd(), newTelemetryCmd(), newReportCmd(), newFeedbackCmd(), mon, newBoxCmd(), newOpenCmd(), newExportCmd(), newHarnessVerbCmd(harness.Claude), newHarnessVerbCmd(harness.Codex), newSiteCmd(), newDevCmd(), devSetupCmd, newStacksCmd(), updateCmd, newLoginCmd(), newLogoutCmd(), newWhoAmICmd(), newAuthCmd(), newLeaveCmd(), newEndCmd(), newResumeCmd(), newDemoCmd(), newShareCmd(), newDoctorCmd())
	return root
}

func addHostFlags(cmd *cobra.Command) {
	cmd.Flags().String("stack", "", "`<id>` of the starter project to start from, e.g. nextjs, fastapi, go-nethttp (club stacks lists them; empty for none)")
	cmd.Flags().String("prompt", "", "one line saying what we're building (e.g. \"a todo app with auth\"); with --stack the setup role builds it on top of the starter, without it the setup role scaffolds from it; every joined agent's contract quotes it")
	cmd.Flags().String("brief", "", "same as --prompt")
	cmd.Flags().String("seed", "", "optional local directory to seed main from")
	cmd.Flags().String("seed-url", "", "optional git remote URL to seed main from")
	cmd.Flags().String("conductor", "", "harness CLI for the conductor fleet: claude|codex|grok")
	cmd.Flags().String("model", "", "optional model override for the harness CLI")
	cmd.Flags().Bool("once", false, "start session, print join info, and exit (tests / scripting)")
	cmd.Flags().Bool("serve-only", false, "cloud-box mode: serve git + track main, but defer merging to the elected conductor (no local harness)")
	cmd.Flags().String("dev", "", "dev-server command to supervise on main (e.g. \"npm run dev\"); its logs are served at /logs for the error-watcher")
	cmd.Flags().String("install", "", "dependency-install command to run in the checkout of main before the supervised --dev process (e.g. \"npm install\"); empty with --dev auto-detects from lockfiles")
	addConsoleFlag(cmd)
}

func addConsoleFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("no-console", false, "print the plain line log instead of the live session console")
}

func newBoxCmd() *cobra.Command {
	boxCmd := &cobra.Command{
		Use:   "box",
		Short: "Provision and drive the session's cloud dev box",
	}

	add := &cobra.Command{
		Use:   "add [user@host]",
		Short: "Move the running session onto a box: a hosted one with no target, or your own machine over ssh",
		Long: "With no target: ask Clubhouse for a hosted box for the running session. It starts from the\n" +
			"session's live git (history included), keeps running when every laptop closes, and git and the\n" +
			"dev server move to it on their own. Counts against the box limits.\n\n" +
			"With a target (user@host, or --local): provision a container there.\n" +
			"Default: docker pull the published multi-arch image matching this CLI's version\n" +
			"(ghcr.io/nwylynko/clubhouse-box:<version>, or --image) and run it.\n" +
			"No binary is shipped and nothing is built on the box.\n\n" +
			"No registry needed: if the pull fails but the box already holds that image,\n" +
			"the box boots it with a warning. Build it there with `make box-image` — the\n" +
			"registry-less path while CI has published no tag.\n\n" +
			"For developing club itself or air-gapped boxes, pass --build-local\n" +
			"--binary <linux/amd64 path> to ship + docker build on the target (the old\n" +
			"plan-14 path). Private registries: `docker login` on the box first\n" +
			"(club never ships registry credentials).",
		RunE: runBoxAdd,
	}
	add.Flags().Bool("build-local", false, "build the image on the box from a shipped binary instead of pulling a published image (for developing club / registry-less boxes)")
	add.Flags().String("binary", "", "path to the club linux/amd64 binary to ship (required with --build-local; ignored on the pull path)")
	add.Flags().String("image", "", "image ref to pull (default: ghcr.io/nwylynko/clubhouse-box:<CLI-version>); with --build-local, the local tag to build (default clubhouse-box)")
	add.Flags().String("pull", "always", "when to docker pull on the default path: always|missing")
	add.Flags().Bool("require-version-match", false, "error when the container's club --version differs from this CLI (default: warn)")
	add.Flags().String("seed", "", "local directory to seed the box's main from")
	add.Flags().String("seed-url", "", "override the git URL the box seeds main from (default: the session's live git, resolved from the control plane)")
	add.Flags().Bool("serve-only", false, "box serves git + tracks main but runs no on-box merger")
	add.Flags().String("dev", "", "dev-server command the box supervises (e.g. \"npm run dev\"); its logs are served at /logs for the elected conductor's error-watcher")
	add.Flags().String("install", "", "dependency-install command the box runs in its checkout of main before --dev (e.g. \"npm install\"); empty with --dev auto-detects from lockfiles")
	add.Flags().String("brief", "", "one line saying what we're building; the box records it on main and the setup role scaffolds from it")
	add.Flags().String("volume", "", "host path to mount at the box's $HOME/.club (persist across restarts)")
	add.Flags().Bool("local", false, "provision on this machine instead of over ssh (you are already on the box)")
	add.Flags().String("name", "", "container name (default clubhouse-<pin>)")
	add.Flags().Bool("drain", false, "quiesce expectation: catch-up main from --seed-url / whoever serves git now before flipping rendezvous")
	add.Flags().Bool("no-cutover", false, "provision only — do not flip the session rendezvous onto the box")
	addPinFlag(add)

	runOnBox := &cobra.Command{
		Use:   "run <command>...",
		Short: "Run a command in the session box and stream its output",
		Long:  "Runs a command in the box work tree over the session network. Use `--` before the remote command when its flags would collide with this CLI.",
		RunE:  runSessionBoxRun,
	}
	addPinFlag(runOnBox)

	logs := &cobra.Command{
		Use:   "logs",
		Short: "Show the session box's supervised logs",
		Long:  "Fetches the published /logs stream (dev server + install) over the session network — not docker logs from this machine.",
		RunE:  runSessionBoxLogs,
	}
	addPinFlag(logs)

	rm := &cobra.Command{
		Use:   "rm",
		Short: "Remove the session's box",
		Long:  "Shuts the box down, destroys it, and clears the control-plane record. The session keeps running.",
		RunE:  runSessionBoxRm,
	}
	rm.Flags().Bool("yes", false, "remove without confirmation")
	addPinFlag(rm)

	boxCmd.AddCommand(add, runOnBox, logs, rm)
	return boxCmd
}

func rootPinGuidance(root *cobra.Command, args []string) string {
	target, _, err := root.Find(args)
	if err != nil || target != root {
		return ""
	}
	var pin string
	for i, a := range args {
		switch {
		case a == "--pin" && i+1 < len(args):
			pin = args[i+1]
		case strings.HasPrefix(a, "--pin="):
			pin = strings.TrimPrefix(a, "--pin=")
		default:
			continue
		}
		return fmt.Sprintf("a PIN identifies an existing session — join it with 'club join %s'. "+
			"'club' with no arguments starts a new one.", pin)
	}
	return ""
}

func barePINJoin(args []string) []string {
	root := NewRootCmd()
	if target, _, _ := root.Find(args); target != root {
		return nil
	}
	join, _, err := root.Find([]string{"join"})
	if err != nil || join == root {
		return nil
	}
	join.InitDefaultHelpFlag()
	if err := join.ParseFlags(args); err != nil {
		return nil
	}
	pos := join.Flags().Args()
	if len(pos) != 1 || controlplane.ValidatePIN(pos[0]) != nil {
		return nil
	}
	return append([]string{"join"}, args...)
}

func unknownRootWord(root *cobra.Command, args []string, err error) bool {
	target, _, _ := root.Find(args)
	return target == root && strings.HasPrefix(err.Error(), "unknown command ")
}

type plainError string

func (e plainError) Error() string { return string(e) }

func Run(args []string, out, errW io.Writer) int {
	defer sbGit.StopAll(5 * time.Second)
	setupTracing()
	root := NewRootCmd()
	if msg := rootPinGuidance(root, args); msg != "" {
		fmt.Fprintln(errW, "error:", msg)
		return 1
	}
	if joinArgs := barePINJoin(args); joinArgs != nil {
		args = joinArgs
	}
	root.SetArgs(args)
	root.SetOut(out)
	root.SetErr(errW)
	if err := root.Execute(); err != nil {
		if unknownRootWord(NewRootCmd(), args, err) {
			fmt.Fprintln(errW, "error:", err)
			fmt.Fprintln(errW, "to join a session: club join <pin>")
			return 1
		}
		var code exitCode
		if errors.As(err, &code) {
			if code.msg != "" {
				fmt.Fprintln(errW, "error:", code.msg)
			}
			return code.code
		}
		var plain plainError
		if errors.As(err, &plain) {
			fmt.Fprintf(errW, "\n%s\n\n", plain)
			return 1
		}
		fmt.Fprintln(errW, "error:", err)
		return 1
	}
	return 0
}

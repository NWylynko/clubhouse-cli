package share

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/update"
)

const (
	HostLaptop = "laptop"
	HostBox    = "box"
	FromFolder = "folder"
	FromNew    = "new"
)

type Answers struct {
	Branch      string
	Host        string
	CommitFirst bool
	From        string
	Stack       string
	Prompt      string
}

type Situation struct {
	Repo     Repo
	BoxesOff string
}

type Question struct {
	Flag    string   `json:"flag"`
	Ask     string   `json:"question"`
	Options []string `json:"options,omitempty"`
	Default string   `json:"default"`
	Notes   []string `json:"notes,omitempty"`
	Only    string   `json:"only_with,omitempty"`
}

func (s Situation) MultiBranch() bool { return s.Repo.IsRepo && len(s.Repo.Branches) > 1 }

func (s Situation) DefaultFrom() string {
	if s.Repo.Files == 0 && !s.Repo.Guarded {
		return FromNew
	}
	return FromFolder
}

func (s Situation) Defaults() Answers {
	return Answers{
		Branch:      s.Repo.DefaultBranch(),
		Host:        HostLaptop,
		CommitFirst: true,
		From:        s.DefaultFrom(),
	}
}

func (s Situation) Questions() []Question {
	var qs []Question
	switch {
	case !s.Repo.IsRepo:
		qs = append(qs, Question{
			Flag: "--from", Ask: "This folder is not a git repo. Work from this folder, or start a new blank app?",
			Options: []string{FromFolder, FromNew}, Default: s.DefaultFrom(),
			Notes: []string{
				"folder: makes this folder a git repo and commits it (env/secret files and node_modules are left out and added to .gitignore)",
				"new: starts a new blank app from a starter instead (see --stack and --prompt)",
			},
		}, Question{
			Flag: "--stack", Ask: "Which starter to build the new app from (`" + update.Club("stacks") + "` lists them)?",
			Default: "", Only: "--from=new",
		}, Question{
			Flag: "--prompt", Ask: "One line saying what you're building.",
			Default: "", Only: "--from=new",
		})
	case !s.Repo.HasCommits:
		qs = append(qs, Question{
			Flag: "--commit-first", Ask: "This repo has no commits yet, and a session needs one. Commit what's here first?",
			Options: []string{"true", "false"}, Default: "true",
			Notes: []string{"env/secret files and node_modules are left out of the commit and added to .gitignore"},
		})
	case s.MultiBranch():
		qs = append(qs, Question{
			Flag: "--branch", Ask: "This repo has more than one local branch. Which one should the team start from?",
			Options: s.Repo.Branches, Default: s.Repo.DefaultBranch(),
		})
	}
	host := Question{
		Flag: "--host", Ask: "Where should the session's server run?",
		Options: []string{HostLaptop, HostBox}, Default: HostLaptop,
		Notes: []string{
			"laptop: free; the session's server stops serving when this laptop sleeps or leaves",
			"box: a hosted box keeps running when every laptop closes; it counts against the box limits and may not be available",
		},
	}
	if s.BoxesOff != "" {
		host.Notes = append(host.Notes, "hosted boxes are unavailable right now: "+s.BoxesOff)
	}
	return append(qs, host)
}

func (s Situation) Unanswered(set map[string]bool) []Question {
	var out []Question
	for _, q := range s.Questions() {
		if q.Only != "" || set[strings.TrimPrefix(q.Flag, "--")] {
			continue
		}
		out = append(out, q)
	}
	return out
}

func (s Situation) NeedsHuman(set map[string]bool) []Question {
	var out []Question
	for _, q := range s.Unanswered(set) {
		if q.Flag != "--host" {
			out = append(out, q)
		}
	}
	return out
}

func (s Situation) Flags(a Answers) []string {
	var args []string
	for _, q := range s.Questions() {
		switch q.Flag {
		case "--from":
			args = append(args, "--from="+a.From)
		case "--stack":
			if a.From == FromNew {
				args = append(args, "--stack="+a.Stack)
			}
		case "--prompt":
			if a.From == FromNew {
				args = append(args, "--prompt="+a.Prompt)
			}
		case "--commit-first":
			args = append(args, fmt.Sprintf("--commit-first=%t", a.CommitFirst))
		case "--branch":
			args = append(args, "--branch="+a.Branch)
		case "--host":
			args = append(args, "--host="+a.Host)
		}
	}
	return args
}

func (s Situation) Rerun(invoked string, a Answers) string {
	args := []string{invoked}
	for _, f := range s.Flags(a) {
		name, val, _ := strings.Cut(f, "=")
		args = append(args, name+"="+shellQuote(val))
	}
	return strings.Join(args, " ")
}

func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:@+=", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

type Preview struct {
	Branch  string
	Files   int
	LeftOut []string
}

func PreviewShare(ctx context.Context, r Repo, branch string) Preview {
	p := Preview{Branch: branch}
	if r.Guarded {
		return p
	}
	var all []string
	if r.IsRepo && r.HasCommits && r.HasBranch(branch) {
		ls, err := sbGit.Output(ctx, r.Root, "ls-tree", "-r", "-z", "--name-only", "refs/heads/"+branch)
		if err == nil {
			all = nulList(ls)
		}
		left := map[string]bool{}
		for _, f := range all {
			switch {
			case DependencyDir(f) != "":
				left[dirOf(f, DependencyDir(f))] = true
			case IsSecret(f):
				left[f] = true
			default:
				p.Files++
			}
		}
		for _, f := range LocalSecrets(ctx, r) {
			left[f] = true
		}
		p.LeftOut = sortedKeys(left)
		return p
	}
	keep, left := candidateFiles(ctx, r)
	p.Files, p.LeftOut = len(keep), left
	return p
}

func UncommittedHint(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 uncommitted change stays on this machine for now."
	default:
		return fmt.Sprintf("%d uncommitted changes stay on this machine for now.", n)
	}
}

func (p Preview) Summary() string {
	what := fmt.Sprintf("%d files", p.Files)
	if p.Files == 1 {
		what = "1 file"
	}
	if p.Branch != "" {
		what = p.Branch + " · " + what
	}
	if len(p.LeftOut) > 0 {
		what += " · left out: " + strings.Join(p.LeftOut, ", ")
	}
	return what
}

func (p Preview) SecretNote() string {
	var secrets []string
	for _, f := range p.LeftOut {
		if !strings.HasSuffix(f, "/") {
			secrets = append(secrets, f)
		}
	}
	if len(secrets) == 0 {
		return ""
	}
	return "Not shared: " + strings.Join(secrets, ", ") + ". Send secrets to teammates directly (a password manager or a DM), never through the repo."
}

func AskHuman(qs []Question) string {
	var parts []string
	for _, q := range qs {
		ask := q.Ask
		if len(q.Options) > 0 {
			ask = strings.TrimSuffix(ask, "?") + " (" + strings.Join(q.Options, " or ") + ")?"
		}
		if q.Only != "" {
			ask = "With " + q.Only + ": " + ask
		}
		parts = append(parts, ask)
	}
	return strings.Join(parts, " ")
}

const afterRerun = "the command starts the session in the background and prints the join link (https://clubhouse.sh/<PIN>); give it to your human to paste in the team chat. Sign-in is not needed."

func AgentBlock(s Situation, invoked string, p Preview, uncommitted string) string {
	var b strings.Builder
	d := s.Defaults()
	need := s.NeedsHuman(nil)
	b.WriteString("Ask your human: " + AskHuman(need) + "\n")
	b.WriteString("Then run this, with their answer in place of the default:\n\n")
	fmt.Fprintf(&b, "  %s\n\n", s.Rerun(invoked, d))
	b.WriteString("Details:\n")
	for _, q := range s.Questions() {
		if q.Flag == "--host" {
			continue
		}
		val := q.Default
		if val == "" {
			val = "<none>"
		}
		fmt.Fprintf(&b, "  %s=%s\n      %s\n", q.Flag, val, q.Ask)
		if len(q.Options) > 0 {
			fmt.Fprintf(&b, "      options: %s\n", strings.Join(q.Options, ", "))
		}
		if q.Only != "" {
			fmt.Fprintf(&b, "      only with %s\n", q.Only)
		}
		for _, n := range q.Notes {
			fmt.Fprintf(&b, "      - %s\n", n)
		}
	}
	b.WriteString("  --host=laptop is the default: free, and the session runs on this machine. Use --host=box only if your human asks for a hosted box.\n")
	if s.BoxesOff != "" {
		b.WriteString("      - hosted boxes are unavailable right now: " + s.BoxesOff + "\n")
	}
	b.WriteString("\nWill share: " + p.Summary() + "\n")
	if n := p.SecretNote(); n != "" {
		b.WriteString(n + "\n")
	}
	if uncommitted != "" {
		b.WriteString(uncommitted + "\n")
	}
	b.WriteString("\nAfter you run it: " + afterRerun + "\n")
	return b.String()
}

type agentJSON struct {
	Ask         string     `json:"ask_human"`
	Rerun       string     `json:"rerun"`
	Questions   []Question `json:"questions"`
	Share       jsonShare  `json:"will_share"`
	Uncommitted string     `json:"uncommitted,omitempty"`
	Next        string     `json:"after_rerun"`
}

type jsonShare struct {
	Branch  string   `json:"branch,omitempty"`
	Files   int      `json:"files"`
	LeftOut []string `json:"left_out"`
	Note    string   `json:"note,omitempty"`
}

func AgentJSON(s Situation, invoked string, p Preview, uncommitted string) string {
	left := p.LeftOut
	if left == nil {
		left = []string{}
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(agentJSON{
		Ask:         AskHuman(s.NeedsHuman(nil)),
		Rerun:       s.Rerun(invoked, s.Defaults()),
		Questions:   s.Questions(),
		Share:       jsonShare{Branch: p.Branch, Files: p.Files, LeftOut: left, Note: p.SecretNote()},
		Uncommitted: uncommitted,
		Next:        afterRerun,
	})
	return buf.String()
}

func HumanPrompt(s Situation, p Preview, uncommitted string) string {
	var b strings.Builder
	switch {
	case s.Repo.Guarded:
		b.WriteString("Start a new blank app? [Y/n]")
		if s.BoxesOff == "" {
			b.WriteString(" · add b to host on a remote box")
		}
		b.WriteString(": ")
		return b.String()
	case !s.Repo.IsRepo:
		fmt.Fprintf(&b, "This folder isn't a git repo yet.\n  %s\n", p.Summary())
		if n := p.SecretNote(); n != "" {
			b.WriteString("  " + n + "\n")
		}
		if s.DefaultFrom() == FromNew {
			b.WriteString("It's empty, so: start a new blank app? [Y/n]")
		} else {
			b.WriteString("Work from this folder (Enter: makes it a repo and commits it) or start a new blank app (new)? · n to cancel")
		}
		if s.BoxesOff == "" {
			b.WriteString(" · add b to host on a remote box")
		}
		b.WriteString(": ")
		return b.String()
	case !s.Repo.HasCommits:
		fmt.Fprintf(&b, "This repo has no commits yet, and a session needs one.\n  will commit and share: %s\n", p.Summary())
	default:
		fmt.Fprintf(&b, "Start a Clubhouse session from this folder?\n  sharing: %s\n", p.Summary())
	}
	if n := p.SecretNote(); n != "" {
		b.WriteString("  " + n + "\n")
	}
	if uncommitted != "" {
		b.WriteString("  " + uncommitted + "\n")
	}
	if s.MultiBranch() {
		fmt.Fprintf(&b, "  branches: %s (type a name to share another)\n", strings.Join(s.Repo.Branches, ", "))
	}
	if !s.Repo.HasCommits {
		b.WriteString("Commit and start? [Y/n]")
	} else {
		b.WriteString("[Y/n]")
	}
	if s.BoxesOff == "" {
		b.WriteString(" · host on this laptop (Enter) or a remote box (b)")
	}
	b.WriteString(": ")
	return b.String()
}

func CommitPrompt(p Preview) string {
	var b strings.Builder
	fmt.Fprintf(&b, "This repo has no commits yet, and a session needs one.\n  will commit and share: %s\n", p.Summary())
	if n := p.SecretNote(); n != "" {
		b.WriteString("  " + n + "\n")
	}
	b.WriteString("Commit and start? [Y/n]: ")
	return b.String()
}

type Reply struct {
	Answers Answers
	Cancel  bool
}

func ParseReply(s Situation, base Answers, line string) (Reply, error) {
	r := Reply{Answers: base}
	for _, tok := range strings.Fields(line) {
		low := strings.ToLower(tok)
		switch {
		case low == "y" || low == "yes":
		case low == "n" || low == "no":
			r.Cancel = true
		case low == "b" || low == "box":
			if s.BoxesOff != "" {
				return r, fmt.Errorf("hosted boxes are unavailable right now: %s", s.BoxesOff)
			}
			r.Answers.Host = HostBox
		case low == "l" || low == "laptop":
			r.Answers.Host = HostLaptop
		case !s.Repo.IsRepo && (low == "new" || low == "a"):
			r.Answers.From = FromNew
		case !s.Repo.IsRepo && (low == "f" || low == "folder"):
			r.Answers.From = FromFolder
		case s.MultiBranch() && s.Repo.HasBranch(tok):
			r.Answers.Branch = tok
		default:
			return r, fmt.Errorf("didn't understand %q", tok)
		}
	}
	return r, nil
}

func LocalSecrets(ctx context.Context, r Repo) []string {
	ls, err := sbGit.Output(ctx, r.Root, "ls-files", "-z", "--others", "--directory", "--no-empty-directory")
	if err != nil {
		return nil
	}
	var out []string
	for _, f := range nulList(ls) {
		if !strings.HasSuffix(f, "/") && DependencyDir(f) == "" && IsSecret(f) {
			out = append(out, f)
		}
	}
	return out
}

const ThenBoxLine = "It starts on this laptop with your history, then moves onto a hosted box once it's live (the join link stays the same)."

func CopySeedLine(committedSecrets []string) string {
	if len(committedSecrets) == 0 {
		return ""
	}
	return "The session starts from a copy of the files, not the history: " +
		strings.Join(committedSecrets, ", ") + " was committed on this branch at some point, so the history stays here."
}

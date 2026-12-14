package share

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

var testID = sbGit.Identity{Name: "tester", Email: "tester@example.invalid"}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := (&sbGit.Cmd{Dir: dir, Env: testID.EnvVars()}).Output(context.Background(), args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func newRepo(t *testing.T, committed map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	if len(committed) > 0 {
		writeFiles(t, dir, committed)
		gitIn(t, dir, "add", "-A")
		gitIn(t, dir, "commit", "-q", "-m", "init")
	}
	return dir
}

func treeFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func TestAgentDetection(t *testing.T) {
	env := func(kv map[string]string) Getenv { return func(k string) string { return kv[k] } }
	cases := []struct {
		name     string
		env      map[string]string
		in, out  bool
		want     bool
		whyMatch string
	}{
		{"a person at a terminal", nil, true, true, false, ""},
		{"Claude Code", map[string]string{"CLAUDECODE": "1"}, true, true, true, "Claude Code"},
		{"Codex sandbox", map[string]string{"CODEX_SANDBOX": "seatbelt"}, true, true, true, "Codex"},
		{"Cursor agent", map[string]string{"CURSOR_AGENT": "1"}, true, true, true, "Cursor"},
		{"Gemini CLI", map[string]string{"GEMINI_CLI": "1"}, true, true, true, "Gemini"},
		{"CI", map[string]string{"CI": "true"}, true, true, true, "CI"},
		{"a generic $AGENT is not a signal", map[string]string{"AGENT": "1"}, true, true, false, ""},
		{"CI=false is a person", map[string]string{"CI": "false"}, true, true, false, ""},
		{"no stdin terminal", nil, false, true, true, "no terminal"},
		{"no stdout terminal", nil, true, false, true, "no terminal"},
	}
	for _, c := range cases {
		got := DetectAgent(env(c.env), c.in, c.out)
		if got.Agent != c.want || !strings.Contains(got.Why, c.whyMatch) {
			t.Errorf("%s: got %+v, want agent=%v why~%q", c.name, got, c.want, c.whyMatch)
		}
	}
}

func TestSecretFilesAreRecognisedAndTemplatesAreNot(t *testing.T) {
	secret := []string{".env", ".env.local", "apps/web/.env.production", "prod.env", ".dev.vars",
		"certs/server.pem", "tls.key", "credentials.json", "service-account-prod.json", "id_ed25519", ".netrc",
		".envrc", "web/.npmrc", ".pypirc", ".yarnrc.yml", "credentials", ".aws/credentials", ".git-credentials",
		"serviceAccountKey.json", "myapp-firebase-adminsdk-x1y2z-0123456789.json", "AuthKey_ABC123.p8"}
	shared := []string{".env.example", ".env.sample", "apps/web/.env.local.template", "README.md",
		"src/env.ts", "id_ed25519.pub", "id_rsa.pub", "keys.ts", "environment.json", "src/credentials.ts",
		"docs/credentials.md", ".yarnrc", "firebase.json"}
	for _, p := range secret {
		if !IsSecret(p) {
			t.Errorf("%s should be left out as a secret", p)
		}
	}
	for _, p := range shared {
		if IsSecret(p) {
			t.Errorf("%s should be shared, not treated as a secret", p)
		}
	}
	if got := DependencyDir("web/node_modules/react/index.js"); got != "node_modules" {
		t.Errorf("DependencyDir under node_modules = %q", got)
	}
	if got := DependencyDir("src/build.ts"); got != "" {
		t.Errorf("a file named like a build dir is source, got %q", got)
	}
}

func TestInspectReadsBranchesCommitsAndUncommittedChanges(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t, map[string]string{"index.js": "a\n", "README.md": "r\n"})
	gitIn(t, dir, "branch", "feature")
	writeFiles(t, dir, map[string]string{"index.js": "b\n", "new.js": "n\n", ".env.local": "S=1\n"})

	r, err := Inspect(ctx, filepath.Join(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !r.IsRepo || !r.HasCommits || r.Current != "main" {
		t.Fatalf("inspect: %+v", r)
	}
	if !reflect.DeepEqual(r.Branches, []string{"feature", "main"}) || r.DefaultBranch() != "main" {
		t.Fatalf("branches %v default %q", r.Branches, r.DefaultBranch())
	}
	if r.Uncommitted != 2 {
		t.Fatalf("uncommitted = %d, want 2 (index.js, new.js; .env.local is not counted)", r.Uncommitted)
	}
	if r.Files != 2 {
		t.Fatalf("files = %d, want 2 committed", r.Files)
	}

	sub := filepath.Join(dir, "src")
	_ = os.MkdirAll(sub, 0o755)
	if r2, _ := Inspect(ctx, sub); r2.Root != r.Root {
		t.Fatalf("from a subfolder the root is the git root: %q vs %q", r2.Root, r.Root)
	}

	empty := newRepo(t, nil)
	if r3, _ := Inspect(ctx, empty); !r3.IsRepo || r3.HasCommits || r3.Current != "main" {
		t.Fatalf("a repo with no commits: %+v", r3)
	}
	plain := t.TempDir()
	writeFiles(t, plain, map[string]string{"a.txt": "a"})
	if r4, _ := Inspect(ctx, plain); r4.IsRepo || r4.Files != 1 {
		t.Fatalf("a plain folder: %+v", r4)
	}
}

func TestExportSharesOnlyTheCommittedTreeOfTheBranchAndLeavesSecretsOut(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t, map[string]string{
		"index.js":                 "committed\n",
		".env":                     "COMMITTED_SECRET=1\n",
		".env.example":             "KEY=\n",
		"src/app.ts":               "app\n",
		"dist/bundle.js":           "built\n",
		"vendor/node_modules/x.js": "dep\n",
	})
	gitIn(t, dir, "checkout", "-q", "-b", "feature")
	writeFiles(t, dir, map[string]string{"feature.js": "f\n"})
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "feature")
	gitIn(t, dir, "checkout", "-q", "main")
	writeFiles(t, dir, map[string]string{"index.js": "uncommitted edit\n", "untracked.js": "u\n", ".env.local": "L=1\n"})

	r, err := Inspect(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	ex, err := Export(ctx, r, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer ex.Cleanup()
	if got, want := treeFiles(t, ex.Dir), []string{".env.example", "index.js", "src/app.ts"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exported %v, want %v", got, want)
	}
	if body, _ := os.ReadFile(filepath.Join(ex.Dir, "index.js")); string(body) != "committed\n" {
		t.Fatalf("export carried the uncommitted edit: %q", body)
	}
	if want := []string{".env", "dist/", "vendor/node_modules/"}; !reflect.DeepEqual(ex.LeftOut, want) {
		t.Fatalf("left out %v, want %v", ex.LeftOut, want)
	}
	if filepath.Base(ex.Dir) != filepath.Base(dir) {
		t.Fatalf("the export is named after the repo so the seed commit reads well: %s", ex.Dir)
	}

	exF, err := Export(ctx, r, "feature")
	if err != nil {
		t.Fatal(err)
	}
	defer exF.Cleanup()
	if _, err := os.Stat(filepath.Join(exF.Dir, "feature.js")); err != nil {
		t.Fatalf("exporting another branch shares that branch: %v", err)
	}

	p := PreviewShare(ctx, r, "main")
	if p.Files != 3 || !reflect.DeepEqual(p.LeftOut, []string{".env", ".env.local", "dist/", "vendor/node_modules/"}) {
		t.Fatalf("preview %+v", p)
	}
	if n := p.SecretNote(); !strings.Contains(n, ".env, .env.local") || strings.Contains(n, "dist/") {
		t.Fatalf("secret note %q", n)
	}
}

func TestCommitFirstMakesAPlainFolderARepoAndKeepsSecretsAndDependenciesOut(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json": "{}\n", "src/index.js": "x\n", ".env.local": "S=1\n",
		"node_modules/react/index.js": "dep\n",
	})
	r, _ := Inspect(ctx, dir)
	r2, prep, err := CommitFirst(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if !r2.IsRepo || !r2.HasCommits || r2.Current != "main" {
		t.Fatalf("after commit-first: %+v", r2)
	}
	tree := strings.Fields(gitIn(t, dir, "ls-tree", "-r", "--name-only", "HEAD"))
	if want := []string{".gitignore", "package.json", "src/index.js"}; !reflect.DeepEqual(tree, want) {
		t.Fatalf("committed %v, want %v", tree, want)
	}
	if want := []string{".env.local", "node_modules/"}; !reflect.DeepEqual(prep.LeftOut, want) {
		t.Fatalf("left out %v", prep.LeftOut)
	}
	ignore, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(ignore), "/.env.local") || !strings.Contains(string(ignore), "node_modules/") {
		t.Fatalf(".gitignore = %q", ignore)
	}
	if _, err := os.Stat(filepath.Join(dir, ".env.local")); err != nil {
		t.Fatal("the secret file must stay on disk")
	}
	if st := strings.TrimSpace(gitIn(t, dir, "status", "--porcelain")); st != "" {
		t.Fatalf("after commit-first the tree is clean apart from nothing, got:\n%s", st)
	}
}

func TestCommitFirstInAnEmptyRepoUnstagesASecretTheUserStaged(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t, nil)
	writeFiles(t, dir, map[string]string{"a.js": "a\n", ".gitignore": "dist/\n", ".env": "S=1\n"})
	gitIn(t, dir, "add", "-A")
	r, _ := Inspect(ctx, dir)
	if _, _, err := CommitFirst(ctx, r); err != nil {
		t.Fatal(err)
	}
	tree := gitIn(t, dir, "ls-tree", "-r", "--name-only", "HEAD")
	if strings.Contains(tree, ".env\n") {
		t.Fatalf("a staged .env was committed:\n%s", tree)
	}
	ignore, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if string(ignore) != "dist/\n/.env\n" {
		t.Fatalf(".gitignore keeps the user's rules and appends one: %q", ignore)
	}
}

func TestCommitFirstRefusesTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := GuardFolder(home); err == nil {
		t.Fatal("making the home folder a repo must be refused")
	}
	if err := GuardFolder(filepath.Join(home, "app")); err != nil {
		t.Fatalf("a project folder is fine: %v", err)
	}
}

func repoSituation(branches []string, current string, commits bool) Situation {
	return Situation{Repo: Repo{IsRepo: true, HasCommits: commits, Branches: branches, Current: current, Files: 3}}
}

func flags(qs []Question) []string {
	var out []string
	for _, q := range qs {
		out = append(out, q.Flag)
	}
	return out
}

func TestTheQuestionsMatchTheRepoState(t *testing.T) {
	cases := []struct {
		name string
		s    Situation
		want []string
	}{
		{"one branch: only where to host", repoSituation([]string{"main"}, "main", true), []string{"--host"}},
		{"several branches: which one", repoSituation([]string{"feat", "main"}, "feat", true), []string{"--branch", "--host"}},
		{"no commits: commit first", repoSituation(nil, "main", false), []string{"--commit-first", "--host"}},
		{"not a repo: folder or new app", Situation{Repo: Repo{Files: 2}}, []string{"--from", "--stack", "--prompt", "--host"}},
	}
	for _, c := range cases {
		if got := flags(c.s.Questions()); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	s := repoSituation([]string{"feat", "main"}, "feat", true)
	if d := s.Defaults(); d.Branch != "feat" || d.Host != HostLaptop {
		t.Fatalf("defaults: current branch and laptop, got %+v", d)
	}
	if got := flags(s.Unanswered(map[string]bool{"branch": true})); !reflect.DeepEqual(got, []string{"--host"}) {
		t.Fatalf("unanswered after --branch: %v", got)
	}
	if got := s.Unanswered(map[string]bool{"branch": true, "host": true}); len(got) != 0 {
		t.Fatalf("all answered: %v", got)
	}
	if got := (Situation{Repo: Repo{}}).DefaultFrom(); got != FromNew {
		t.Fatalf("an empty folder defaults to a new app, got %q", got)
	}
	nr := Situation{Repo: Repo{Files: 2}}
	if got := flags(nr.Unanswered(map[string]bool{"from": true, "host": true})); len(got) != 0 {
		t.Fatalf("--stack/--prompt are follow-ups, never required: %v", got)
	}
}

func TestTheRerunCommandAnswersEveryQuestion(t *testing.T) {
	s := repoSituation([]string{"feat x", "main"}, "main", true)
	got := s.Rerun("npx clubhouse.sh", s.Defaults())
	if got != "npx clubhouse.sh --branch=main --host=laptop" {
		t.Errorf("rerun %q", got)
	}
	a := s.Defaults()
	a.Branch = "feat x"
	if got := s.Rerun("club share", a); !strings.Contains(got, "--branch='feat x'") {
		t.Errorf("a branch with a space is quoted: %q", got)
	}
	nr := Situation{Repo: Repo{}}
	a = nr.Defaults()
	a.Stack, a.Prompt = "nextjs", "a todo app"
	if got := nr.Rerun("club share", a); !strings.Contains(got, "--from=new --stack=nextjs --prompt='a todo app'") {
		t.Errorf("new app rerun: %q", got)
	}
}

func TestTheAgentBlockLeadsWithWhatToAskTheHuman(t *testing.T) {
	s := repoSituation([]string{"feat", "main"}, "main", true)
	p := Preview{Branch: "main", Files: 12, LeftOut: []string{".env.local", "node_modules/"}}
	hint := UncommittedHint(3)
	block := AgentBlock(s, "club share", p, hint)
	for _, want := range []string{
		"Ask your human: This repo has more than one local branch. Which one should the team start from (feat or main)?\n",
		"\n  club share --branch=main --host=laptop\n",
		"--branch=main", "options: feat, main",
		"--host=laptop is the default", "Use --host=box only if your human asks",
		"main · 12 files · left out: .env.local, node_modules/",
		"Not shared: .env.local.", "3 uncommitted changes stay on this machine",
		"starts the session in the background", "https://clubhouse.sh/<PIN>",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("agent block lacks %q:\n%s", want, block)
		}
	}
	var parsed struct {
		Ask       string `json:"ask_human"`
		Rerun     string `json:"rerun"`
		Questions []struct {
			Flag    string `json:"flag"`
			Default string `json:"default"`
		} `json:"questions"`
		Share struct {
			LeftOut []string `json:"left_out"`
		} `json:"will_share"`
	}
	if err := json.Unmarshal([]byte(AgentJSON(s, "club share", p, hint)), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Rerun != "club share --branch=main --host=laptop" || !strings.HasPrefix(parsed.Ask, "This repo has more than one local branch.") || len(parsed.Questions) != 2 || parsed.Questions[0].Default != "main" ||
		len(parsed.Share.LeftOut) != 2 {
		t.Fatalf("json: %+v", parsed)
	}
	withBoxesOff := s
	withBoxesOff.BoxesOff = "at capacity"
	if !strings.Contains(AgentBlock(withBoxesOff, "club share", p, ""), "unavailable right now: at capacity") {
		t.Fatal("the block says when boxes are unavailable")
	}
}

func TestTheHumanAnswersOnePrompt(t *testing.T) {
	s := repoSituation([]string{"feat", "main"}, "main", true)
	prompt := HumanPrompt(s, Preview{Branch: "main", Files: 12, LeftOut: []string{".env.local"}}, UncommittedHint(1))
	for _, want := range []string{"Start a Clubhouse session from this folder?", "main · 12 files · left out: .env.local",
		"1 uncommitted change stays", "branches: feat, main", "[Y/n]", "remote box (b)"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Count(prompt, "?") > 1 {
		t.Errorf("one question only:\n%s", prompt)
	}
	cases := []struct {
		line   string
		host   string
		branch string
		cancel bool
		err    bool
	}{
		{"\n", HostLaptop, "main", false, false},
		{"y", HostLaptop, "main", false, false},
		{"b", HostBox, "main", false, false},
		{"feat b", HostBox, "feat", false, false},
		{"n", HostLaptop, "main", true, false},
		{"maybe", "", "", false, true},
	}
	for _, c := range cases {
		r, err := ParseReply(s, s.Defaults(), c.line)
		if (err != nil) != c.err {
			t.Errorf("%q: err %v", c.line, err)
			continue
		}
		if c.err {
			continue
		}
		if r.Answers.Host != c.host || r.Answers.Branch != c.branch || r.Cancel != c.cancel {
			t.Errorf("%q: %+v", c.line, r)
		}
	}
	off := s
	off.BoxesOff = "at capacity"
	if strings.Contains(HumanPrompt(off, Preview{}, ""), "remote box") {
		t.Error("no box option when boxes are unavailable")
	}
	if _, err := ParseReply(off, off.Defaults(), "b"); err == nil {
		t.Error("asking for a box when none is available is an error")
	}
	nr := Situation{Repo: Repo{Files: 2}}
	if r, _ := ParseReply(nr, nr.Defaults(), "new"); r.Answers.From != FromNew {
		t.Errorf("new → a new blank app: %+v", r)
	}
	if r, _ := ParseReply(nr, nr.Defaults(), ""); r.Answers.From != FromFolder {
		t.Errorf("Enter in a folder with files → work from it: %+v", r)
	}
}

func TestTheUncommittedHintIsOneLine(t *testing.T) {
	if UncommittedHint(0) != "" {
		t.Fatal("no hint without changes")
	}
	for _, n := range []int{1, 3} {
		if h := UncommittedHint(n); strings.Contains(h, "\n") || !strings.Contains(h, "stay") {
			t.Errorf("hint(%d) = %q", n, h)
		}
	}
}

func TestSecretsInHistoryFindsASecretThatWasCommittedAndLaterRemoved(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t, map[string]string{"a.js": "a\n"})
	r, _ := Inspect(ctx, dir)
	if got, err := SecretsInHistory(ctx, r, "main"); err != nil || len(got) != 0 {
		t.Fatalf("a clean history: %v %v", got, err)
	}
	writeFiles(t, dir, map[string]string{"config/.env.production": "K=1\n", ".env.example": "K=\n"})
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "oops")
	gitIn(t, dir, "rm", "-q", "config/.env.production")
	gitIn(t, dir, "commit", "-q", "-m", "remove")
	got, err := SecretsInHistory(ctx, r, "main")
	if err != nil || !reflect.DeepEqual(got, []string{"config/.env.production"}) {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestExportLeavesOutSymlinksThatPointOutsideTheRepoOrAtASecretAndTheSeedCopyStaysInside(t *testing.T) {
	ctx := context.Background()
	outside := t.TempDir()
	writeFiles(t, outside, map[string]string{"id_rsa": "PRIVATE KEY\n"})
	dir := newRepo(t, map[string]string{"src/app.js": "app\n", ".gitignore": ".env\n"})
	writeFiles(t, dir, map[string]string{".env": "S=1\n"})
	for name, target := range map[string]string{
		"inside.js":      "src/app.js",
		"up.txt":         "../../etc/hostname",
		"key":            filepath.Join(outside, "id_rsa"),
		"env":            ".env",
		"srcdir":         "src",
		"src/sibling.js": "app.js",
	} {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "links")
	r, _ := Inspect(ctx, dir)
	ex, err := Export(ctx, r, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer ex.Cleanup()
	if want := []string{"env", "key", "srcdir", "up.txt"}; !reflect.DeepEqual(ex.LeftOut, want) {
		t.Fatalf("left out %v, want %v", ex.LeftOut, want)
	}
	for _, kept := range []string{"inside.js", "src/sibling.js"} {
		if target, err := os.Readlink(filepath.Join(ex.Dir, filepath.FromSlash(kept))); err != nil || target == "" {
			t.Fatalf("a link to a file inside the repo is kept as a link: %s %v", kept, err)
		}
	}

	seeded := t.TempDir()
	if err := canonical.CopyTree(ex.Dir, seeded); err != nil {
		t.Fatalf("the seed copy of the export: %v", err)
	}
	for _, f := range treeFiles(t, seeded) {
		body, _ := os.ReadFile(filepath.Join(seeded, f))
		if strings.Contains(string(body), "PRIVATE KEY") || strings.Contains(string(body), "S=1") {
			t.Fatalf("a secret from behind a symlink reached the seed: %s", f)
		}
	}
	if body, _ := os.ReadFile(filepath.Join(seeded, "inside.js")); string(body) != "app\n" {
		t.Fatalf("an in-repo link seeds as its file's content: %q", body)
	}
}

func TestSecretsInHistoryFindsASecretAddedOnlyInAMergeCommit(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t, map[string]string{"a.js": "a\n"})
	gitIn(t, dir, "checkout", "-q", "-b", "side")
	writeFiles(t, dir, map[string]string{"b.js": "b\n"})
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "side")
	gitIn(t, dir, "checkout", "-q", "main")
	writeFiles(t, dir, map[string]string{"c.js": "c\n"})
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "main")
	gitIn(t, dir, "merge", "-q", "--no-ff", "--no-commit", "side")
	writeFiles(t, dir, map[string]string{".env": "ADDED_IN_MERGE=1\n"})
	gitIn(t, dir, "add", "-f", ".env")
	gitIn(t, dir, "commit", "-q", "-m", "merge side")
	if only := gitIn(t, dir, "log", "--format=", "--name-only", "main"); strings.Contains(only, ".env") {
		t.Fatalf("precondition: .env appears only in the merge commit's own changes, but a plain log shows it:\n%s", only)
	}
	r, _ := Inspect(ctx, dir)
	got, err := SecretsInHistory(ctx, r, "main")
	if err != nil || !reflect.DeepEqual(got, []string{".env"}) {
		t.Fatalf("a .env added only while resolving a merge must be found: %v %v", got, err)
	}
}

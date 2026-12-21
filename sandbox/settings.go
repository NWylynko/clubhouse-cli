package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Settings struct {
	Network    Network    `json:"network"`
	Filesystem Filesystem `json:"filesystem"`
}

type Network struct {
	AllowedDomains          []string `json:"allowedDomains"`
	DeniedDomains           []string `json:"deniedDomains"`
	DeniedResolvedAddresses []string `json:"deniedResolvedAddresses,omitempty"`
	StrictAllowlist         bool     `json:"strictAllowlist"`
}

type Filesystem struct {
	DenyRead   []Path `json:"denyRead"`
	AllowRead  []Path `json:"allowRead"`
	AllowWrite []Path `json:"allowWrite"`
	DenyWrite  []Path `json:"denyWrite"`
}

type Path struct {
	Path    string `json:"path"`
	Literal bool   `json:"literal"`
}

type Spec struct {
	Srt       string
	Home      string
	ClubHome  string
	RunDir    string
	ConfigDir string
	TempDirs  []string
	Scaffold  bool
	OwnTmp    bool
}

// Measured with Claude Code 2.1.337 under srt 0.0.84 (SRT_DEBUG=1, nothing else
// allowed): api.anthropic.com carries every API call; platform.claude.com is
// its OAuth TOKEN_URL (/v1/oauth/token), which a sign-in refresh calls.
// Also attempted, and not needed for `claude -p`: mcp-proxy.anthropic.com
// (claude.ai MCP connectors) and http-intake.logs.us5.datadoghq.com (telemetry).
var claudeHosts = []string{"api.anthropic.com", "platform.claude.com"}

var lanRanges = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
	"100.64.0.0/10",
	"169.254.0.0/16", "fe80::/10",
	"fc00::/7",
}

var credentialPaths = []string{
	".ssh", ".aws", ".config/gh", ".kube", ".docker",
	".gnupg", ".netrc", ".git-credentials", ".npmrc", ".pypirc",
	".config/gcloud", ".azure",
}

var claudeRunsCodeFrom = []string{
	"settings.json", "settings.local.json", "CLAUDE.md", ".claude.json",
	"commands", "agents", "skills", "plugins", "hooks", "output-styles",
}

var claudeState = map[string]bool{
	".credentials.json": true, "history.jsonl": true,
	"projects": true, "sessions": true, "session-env": true, "shell-snapshots": true,
	"todos": true, "statsig": true, "backups": true, "cache": true, "debug": true,
	"file-history": true, "plans": true, "paste-cache": true, "telemetry": true,
	"ide": true, "tasks": true, "logs": true,
}

func ClaudeConfigDir(home string) string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	return filepath.Join(home, ".claude")
}

func ClaudeCustomEndpoint() string {
	for _, k := range []string{"ANTHROPIC_BASE_URL", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
		if os.Getenv(k) != "" {
			return k
		}
	}
	return ""
}

func TempDirs() []string {
	return tempDirs([]string{"/tmp", os.TempDir()})
}

func tempDirs(in []string) []string {
	out := make([]string, 0, len(in))
	for _, p := range in {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		out = append(out, p)
	}
	return uniqueClean(out)
}

func ClaudeSettings(spec Spec) Settings {
	registries := Registries(spec.RunDir)
	if len(registries) == 0 && spec.Scaffold {
		registries = AllRegistries()
	}
	s := Settings{
		Network: Network{
			AllowedDomains:          uniqueSorted(append(slices.Clone(claudeHosts), registries...)),
			DeniedDomains:           []string{},
			DeniedResolvedAddresses: slices.Clone(lanRanges),
			StrictAllowlist:         true,
		},
	}
	fs := &s.Filesystem
	for _, rel := range credentialPaths {
		fs.DenyRead = append(fs.DenyRead, lit(filepath.Join(spec.Home, filepath.FromSlash(rel))))
	}
	fs.DenyRead = append(fs.DenyRead, lit(spec.ClubHome))
	cache := cacheDir(spec)
	fs.AllowRead = append(fs.AllowRead, lit(spec.RunDir), lit(cache))
	if pkg := srtPackage(spec.Srt); pkg != "" {
		fs.AllowRead = append(fs.AllowRead, lit(pkg))
	}

	for _, p := range uniqueClean(append([]string{spec.RunDir, spec.ConfigDir, cache}, spec.TempDirs...)) {
		fs.AllowWrite = append(fs.AllowWrite, lit(p))
	}
	deny := map[string]bool{}
	for _, rel := range claudeRunsCodeFrom {
		deny[rel] = true
	}
	if entries, err := os.ReadDir(spec.ConfigDir); err == nil {
		for _, e := range entries {
			if !claudeState[e.Name()] {
				deny[e.Name()] = true
			}
		}
	}
	names := make([]string, 0, len(deny))
	for n := range deny {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		fs.DenyWrite = append(fs.DenyWrite, lit(filepath.Join(spec.ConfigDir, n)))
	}
	return s
}

func srtPackage(srt string) string {
	if srt == "" {
		return ""
	}
	real, err := filepath.EvalSymlinks(srt)
	if err != nil {
		return ""
	}
	return filepath.Dir(filepath.Dir(real))
}

func lit(p string) Path { return Path{Path: p, Literal: true} }

func sessionRoot(clubHome, dir string) string {
	sessions := filepath.Join(clubHome, "sessions")
	rel, err := filepath.Rel(sessions, dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	return filepath.Join(sessions, strings.SplitN(rel, string(filepath.Separator), 2)[0])
}

func runKey(spec Spec) string {
	if root := sessionRoot(spec.ClubHome, spec.RunDir); root != "" {
		return filepath.Base(root)
	}
	sum := sha256.Sum256([]byte(spec.RunDir))
	return "dir-" + hex.EncodeToString(sum[:6])
}

func settingsDir(spec Spec) string {
	return filepath.Join(spec.ClubHome, "sandbox", runKey(spec))
}

func cacheDir(spec Spec) string { return filepath.Join(settingsDir(spec), "cache") }

func tmpDir(spec Spec) string { return filepath.Join(cacheDir(spec), "tmp") }

func uniqueClean(in []string) []string {
	var out []string
	for _, p := range in {
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func uniqueSorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

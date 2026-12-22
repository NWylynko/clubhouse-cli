package harness

import (
	"slices"
	"strings"
)

var secretEnv = []string{
	"SSH_AUTH_SOCK",
	"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GITLAB_TOKEN", "BITBUCKET_TOKEN",
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	"GOOGLE_APPLICATION_CREDENTIALS", "AZURE_CLIENT_SECRET",
	"NPM_TOKEN", "NODE_AUTH_TOKEN", "HF_TOKEN", "DOCKER_AUTH_CONFIG",
	"CLOUDFLARE_API_TOKEN", "VERCEL_TOKEN", "NETLIFY_AUTH_TOKEN", "FLY_API_TOKEN",
	"CLUB_MEMBER_SECRET", "CLUB_MIRROR_TOKEN", "CLUB_TELEMETRY_KEY",
}

func AgentEnv(n Name, environ []string) []string {
	drop := slices.Clone(secretEnv)
	for other, keys := range authEnv {
		if other != n {
			drop = append(drop, keys...)
		}
	}
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(drop, k) {
			out = append(out, kv)
		}
	}
	return out
}

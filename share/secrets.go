package share

import (
	"path"
	"strings"

	"github.com/nwylynko/clubhouse-cli/canonical"
)

var shareableEnvSuffixes = []string{".example", ".sample", ".template", ".dist", ".defaults"}

var secretNames = map[string]bool{
	".dev.vars":              true,
	".netrc":                 true,
	".pgpass":                true,
	"credentials.json":       true,
	"client_secret.json":     true,
	"id_rsa":                 true,
	"id_dsa":                 true,
	"id_ecdsa":               true,
	"id_ed25519":             true,
	".htpasswd":              true,
	"secrets.json":           true,
	"secrets.yaml":           true,
	"secrets.yml":            true,
	"secrets.toml":           true,
	"terraform.tfvars":       true,
	".terraform.tfstate":     true,
	"firebase-adminsdk.json": true,
	".envrc":                 true,
	".npmrc":                 true,
	".pypirc":                true,
	".yarnrc.yml":            true,
	"credentials":            true,
	".git-credentials":       true,
	"serviceaccountkey.json": true,
}

var secretExts = map[string]bool{
	".pem": true, ".key": true, ".p12": true, ".pfx": true,
	".keystore": true, ".jks": true, ".tfstate": true, ".p8": true,
}

func IsSecret(rel string) bool {
	base := path.Base(strings.ReplaceAll(rel, "\\", "/"))
	lower := strings.ToLower(base)
	if lower == ".env" || strings.HasPrefix(lower, ".env.") || strings.HasSuffix(lower, ".env") {
		for _, s := range shareableEnvSuffixes {
			if strings.HasSuffix(lower, s) {
				return false
			}
		}
		return true
	}
	if secretNames[lower] {
		return true
	}
	if strings.HasSuffix(lower, ".json") && (strings.HasPrefix(lower, "service-account") || strings.Contains(lower, "-firebase-adminsdk-")) {
		return true
	}
	if strings.HasSuffix(lower, ".pub") {
		return false
	}
	return secretExts[path.Ext(lower)]
}

func DependencyDir(rel string) string {
	parts := strings.Split(strings.ReplaceAll(rel, "\\", "/"), "/")
	for _, p := range parts[:len(parts)-1] {
		for _, d := range canonical.SeedGuardDirs() {
			if p == d {
				return d
			}
		}
	}
	return ""
}

func isDependencyName(name string) bool {
	for _, d := range canonical.SeedGuardDirs() {
		if name == d {
			return true
		}
	}
	return false
}

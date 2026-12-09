package session

import (
	"os"
	"os/user"
	"strings"
)

var sharedAccounts = map[string]bool{
	"": true, "agent": true, "root": true, "node": true, "ubuntu": true, "user": true,
	"runner": true, "admin": true, "vscode": true, "codespace": true, "ec2-user": true,
}

func DefaultMemberName() string {
	if n := BranchSafeName(os.Getenv("USER")); !sharedAccounts[n] {
		return n
	}
	if u, err := user.Current(); err == nil {
		if n := BranchSafeName(u.Username); !sharedAccounts[n] {
			return n
		}
	}
	if h, err := os.Hostname(); err == nil {
		if n := BranchSafeName(strings.SplitN(h, ".", 2)[0]); n != "" {
			return n
		}
	}
	return "agent"
}

func BranchSafeName(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

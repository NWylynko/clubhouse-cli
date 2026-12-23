package durability

import "testing"

func TestNormalizeRemoteURL(t *testing.T) {
	ok := map[string]string{
		"":                                   "",
		"   ":                                "",
		"git@github.com:org/repo.git":        "https://github.com/org/repo.git",
		"ssh://git@github.com/org/repo.git":  "https://github.com/org/repo.git",
		"  git@github.com:org/repo  ":        "https://github.com/org/repo",
		"https://github.com/org/repo.git":    "https://github.com/org/repo.git",
		"http://localhost:3000/org/repo.git": "http://localhost:3000/org/repo.git",
		"file:///tmp/mirror.git":             "file:///tmp/mirror.git",
	}
	for in, want := range ok {
		got, err := NormalizeRemoteURL(in)
		if err != nil || got != want {
			t.Errorf("NormalizeRemoteURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	for _, in := range []string{
		"git@gitlab.com:org/repo.git",
		"ssh://git@git.example.invalid/org/repo.git",
		"ssh://git@github.com.example.invalid/org/repo.git",
		"ssh://git@github.com:22/org/repo.git",
		"ssh://git@github.com/",
		"ssh://git@github.com/../etc",
		"ssh://someone@github.com/org/repo.git",
		"ssh://git:fake-login@github.com/org/repo.git",
		"git@github.com:",
		"git@github.com:../etc",
		"git@github.com:org/repo.git --upload-pack=x",
		"-oProxyCommand=x",
		"org/repo",
	} {
		if got, err := NormalizeRemoteURL(in); err == nil {
			t.Errorf("NormalizeRemoteURL(%q) = %q, nil; want an error, never a silent drop", in, got)
		}
	}
}

package box_test

import (
	"bytes"
	"testing"

	"github.com/nwylynko/clubhouse-cli/box"
	"github.com/nwylynko/clubhouse-cli/cli"
)

func TestParseVersionOutput(t *testing.T) {
	cases := map[string]string{
		"club version v1.2.3 (wire v1.2.3)\n":                     "v1.2.3",
		"club version v1.2.3\n":                                   "v1.2.3",
		"club version v1.2.3-4-gabc (wire v1.2.3-4-gabc)\nmore\n": "v1.2.3-4-gabc",
	}
	for in, want := range cases {
		if got := box.ParseVersionOutput(in); got != want {
			t.Errorf("ParseVersionOutput(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseVersionOutputReadsTheRootVersionTemplate(t *testing.T) {
	root := cli.NewRootCmd()
	root.Version = "v9.8.7-6-gdeadbee"
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--version"})
	if err := root.Execute(); err != nil {
		t.Fatalf("club --version: %v", err)
	}
	if got := box.ParseVersionOutput(out.String()); got != root.Version {
		t.Fatalf("ParseVersionOutput(%q) = %q, want %q", out.String(), got, root.Version)
	}
}

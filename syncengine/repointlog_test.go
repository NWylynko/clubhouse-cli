package syncengine

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/logx"
)

func TestRepointingToAnotherLocalForwarderPortIsNotNews(t *testing.T) {
	var buf bytes.Buffer
	prev := logx.SetOutput(&buf)
	defer logx.SetOutput(prev)
	defer logx.SetLevel(logx.SetLevel(logx.LevelInfo))

	logRepoint("http://127.0.0.1:41001/git", "http://127.0.0.1:41877/git")
	if buf.Len() != 0 {
		t.Fatalf("a new local forwarder port was logged at info:\n%s", buf.String())
	}
	logRepoint("http://127.0.0.1:41001/git", "https://box.example/git")
	if !strings.Contains(buf.String(), "box.example") {
		t.Fatalf("a real move of the session's git was not logged:\n%s", buf.String())
	}
}

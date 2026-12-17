package controlplane_test

import (
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

var feedbackAllowlist = []string{
	"diagnostics",
	"diagnostics.arch",
	"diagnostics.cli_version",
	"diagnostics.current_pin",
	"diagnostics.errors",
	"diagnostics.errors.line",
	"diagnostics.errors.pin",
	"diagnostics.os",
	"diagnostics.recent_sessions",
	"diagnostics.recent_sessions.last_active",
	"diagnostics.recent_sessions.pin",
	"diagnostics.telemetry",
	"email",
	"message",
}

func jsonPaths(t reflect.Type, prefix string, out *[]string) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() == reflect.Map || t.Kind() == reflect.Interface {
		*out = append(*out, prefix+" (open-ended "+t.Kind().String()+")")
		return
	}
	if t.Kind() != reflect.Struct || t == reflect.TypeOf(time.Time{}) {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		*out = append(*out, path)
		jsonPaths(f.Type, path, out)
	}
}

func TestFeedbackCarriesOnlyTheAllowlistedFields(t *testing.T) {
	var got []string
	jsonPaths(reflect.TypeOf(controlplane.FeedbackRequest{}), "", &got)
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(feedbackAllowlist, "\n") {
		t.Fatalf("club feedback's payload changed shape. Every field it carries is something a user is "+
			"asked to send us; a new one needs docs/what-is-recorded.md updated in both repos, then this list.\n"+
			"got:\n  %s\nallowlist:\n  %s", strings.Join(got, "\n  "), strings.Join(feedbackAllowlist, "\n  "))
	}
}

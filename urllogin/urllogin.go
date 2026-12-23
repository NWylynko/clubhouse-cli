// Package urllogin finds and removes the user name and password in a URL.
package urllogin

import (
	"net/url"
	"regexp"
	"strings"
)

// A login ends at the last @ before the path. \uXXXX is how encoding/json
// writes & < and > inside a string, with more backslashes when nested.
var inText = regexp.MustCompile(`://(?:[^/?#\s"\\]|\\+u[0-9a-fA-F]{4})*@`)

// Strip removes the login from every URL in text, which may be a log line.
func Strip(text string) string { return inText.ReplaceAllLiteralString(text, "://") }

// In says whether address has a login in it. A password with a / in it makes
// the address unreadable as a URL, so an unreadable one with an @ counts too.
func In(address string) bool {
	if inText.MatchString(address) {
		return true
	}
	_, err := url.Parse(address)
	return err != nil && strings.Contains(address, "://") && strings.Contains(address, "@")
}

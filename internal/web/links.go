package web

import (
	"net/url"
	"strings"
)

// A configured link may be a path on this instance or an HTTP(S) URL.
// Leave invalid destinations as plain text, including links with no host.
func validLink(href string) bool {
	if href == "" || strings.TrimSpace(href) != href || strings.Contains(href, `\`) {
		return false
	}
	u, err := url.Parse(href)
	if err != nil || u.User != nil {
		return false
	}
	if u.Scheme == "" {
		return !strings.HasPrefix(href, "//")
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

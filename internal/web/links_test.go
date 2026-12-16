package web

import "testing"

func TestConfiguredLinkDestinations(t *testing.T) {
	for _, href := range []string{"", "https:", "file:///home", "mailto:person@example.org", "//other.org", "https://user@example.org", "ftp://host", "data:text/plain,test", " https://example.org"} {
		if validLink(href) {
			t.Errorf("accepted %q", href)
		}
	}
	for _, href := range []string{"/views/all", "https://example.org/help", "http://localhost:55938/help?search=foo", "#help"} {
		if !validLink(href) {
			t.Errorf("rejected %q", href)
		}
	}
}

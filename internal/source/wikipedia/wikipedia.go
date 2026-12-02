// Package wikipedia is the only place that knows how Wikipedia articles are addressed.
package wikipedia

import (
	"net/url"
	"path"
	"strings"
)

const (
	// SeedURL is the page the crawler starts from.
	SeedURL = "https://en.wikipedia.org/wiki/Elasticsearch"

	host          = "en.wikipedia.org"
	articlePrefix = "/wiki/"
)

// ArticleLink resolves href against base and returns the canonical article URL
// when href points at an en.wikipedia.org main-namespace article.
// base may be nil when href is already absolute, which is the case for the seed
// and for the final URL after a redirect.
func ArticleLink(base *url.URL, href string) (string, bool) {
	href = strings.TrimSpace(href)
	if href == "" {
		return "", false
	}
	ref, err := url.Parse(href)
	if err != nil || hasQuery(ref) {
		return "", false
	}

	resolved, ok := resolve(base, ref)
	if !ok || hasQuery(resolved) {
		return "", false
	}
	return canonicalArticle(resolved)
}

func resolve(base *url.URL, ref *url.URL) (*url.URL, bool) {
	if ref.IsAbs() {
		return ref, true
	}
	if base == nil {
		return nil, false
	}
	return base.ResolveReference(ref), true
}

func canonicalArticle(u *url.URL) (string, bool) {
	if u == nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	if u.Hostname() != host || u.Port() != "" {
		return "", false
	}

	decoded, err := url.PathUnescape(u.EscapedPath())
	if err != nil {
		return "", false
	}
	decoded = path.Clean(decoded)
	if !strings.HasPrefix(decoded, articlePrefix) {
		return "", false
	}
	title := strings.TrimPrefix(decoded, articlePrefix)
	if title == "" || strings.Contains(title, "/") || strings.Contains(title, ":") {
		return "", false
	}

	canon := url.URL{
		Scheme: "https",
		Host:   host,
		Path:   decoded,
	}
	return canon.String(), true
}

func hasQuery(u *url.URL) bool {
	return u != nil && (u.ForceQuery || u.RawQuery != "")
}

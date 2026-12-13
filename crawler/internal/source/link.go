// Package source decides which URLs belong to a site and rewrites them into one canonical form.
package source

import (
	"net/url"
	"path"
	"strings"
)

// Rule selects which resolved URLs are in scope and how they are canonicalized.
// Host is matched exactly. Scheme is the scheme written into the canonical URL.
// An empty Scheme becomes https. AllowQuery and AllowPort default to false.
// MatchPath receives the path remainder after PathPrefix.
// A nil MatchPath accepts any non-empty remainder.
type Rule struct {
	Host       string
	PathPrefix string
	Scheme     string
	AllowQuery bool
	AllowPort  bool
	MatchPath  func(remainder string) bool
}

// Match resolves href against base and returns the canonical URL when it matches rule.
// base may be nil when href is already absolute.
// The canonical URL keeps only the rule scheme, the rule host, and the cleaned path.
func Match(base *url.URL, href string, rule Rule) (string, bool) {
	href = strings.TrimSpace(href)
	if href == "" {
		return "", false
	}
	ref, err := url.Parse(href)
	if err != nil {
		return "", false
	}
	if !rule.AllowQuery && hasQuery(ref) {
		return "", false
	}

	resolved, ok := resolve(base, ref)
	if !ok || (!rule.AllowQuery && hasQuery(resolved)) {
		return "", false
	}
	return canonical(resolved, rule)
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

func canonical(u *url.URL, rule Rule) (string, bool) {
	if u == nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	if u.Hostname() != rule.Host {
		return "", false
	}
	if !rule.AllowPort && u.Port() != "" {
		return "", false
	}

	decoded, err := url.PathUnescape(u.EscapedPath())
	if err != nil {
		return "", false
	}
	decoded = path.Clean(decoded)
	if rule.PathPrefix != "" && !strings.HasPrefix(decoded, rule.PathPrefix) {
		return "", false
	}
	remainder := strings.TrimPrefix(decoded, rule.PathPrefix)
	if rule.MatchPath != nil {
		if !rule.MatchPath(remainder) {
			return "", false
		}
	} else if remainder == "" {
		return "", false
	}

	outScheme := rule.Scheme
	if outScheme == "" {
		outScheme = "https"
	}
	canon := url.URL{
		Scheme: outScheme,
		Host:   rule.Host,
		Path:   decoded,
	}
	return canon.String(), true
}

func hasQuery(u *url.URL) bool {
	return u != nil && (u.ForceQuery || u.RawQuery != "")
}

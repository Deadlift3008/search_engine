// Package wikipedia is the only place that knows how Wikipedia articles are addressed.
package wikipedia

import (
	"net/url"
	"strings"

	"search_engine/crawler/internal/source"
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
	return source.Match(base, href, source.Rule{
		Host:       host,
		PathPrefix: articlePrefix,
		Scheme:     "https",
		MatchPath:  mainNamespace,
	})
}

func mainNamespace(title string) bool {
	return title != "" && !strings.Contains(title, "/") && !strings.Contains(title, ":")
}

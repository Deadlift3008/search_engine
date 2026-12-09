package wikipedia

import (
	"net/url"
	"testing"
)

func TestArticleLink(t *testing.T) {
	base := mustParse(t, SeedURL)

	tests := []struct {
		name string
		base *url.URL
		href string
		want string
		ok   bool
	}{
		{name: "seed", href: SeedURL, want: SeedURL, ok: true},
		{name: "file", base: base, href: "/wiki/File:Logo.svg", ok: false},
		{name: "encoded colon", base: base, href: "/wiki/File%3ALogo.svg", ok: false},
		{name: "category", base: base, href: "/wiki/Category:Search_engines", ok: false},
		{name: "talk", base: base, href: "/wiki/Talk:Elasticsearch", ok: false},
		{name: "special", base: base, href: "/wiki/Special:Random", ok: false},
		{name: "wikipedia namespace", base: base, href: "/wiki/Wikipedia:About", ok: false},
		{name: "help", base: base, href: "/wiki/Help:Contents", ok: false},
		{name: "portal", base: base, href: "/wiki/Portal:Technology", ok: false},
		{name: "template", base: base, href: "/wiki/Template:Quote", ok: false},
		{name: "user", base: base, href: "/wiki/User:Example", ok: false},
		{name: "edit link", base: base, href: "/w/index.php?title=Go&action=edit", ok: false},
		{name: "other language", href: "https://de.wikipedia.org/wiki/Elasticsearch", ok: false},
		{name: "mobile host", href: "https://en.m.wikipedia.org/wiki/Go", ok: false},
		{name: "external", href: "https://example.com/wiki/Go", ok: false},
		{name: "slash in title", base: base, href: "/wiki/Foo/Bar", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ArticleLink(tt.base, tt.href)
			if ok != tt.ok {
				t.Fatalf("ArticleLink(%q) ok=%v, want %v (got %q)", tt.href, ok, tt.ok, got)
			}
			if ok && got != tt.want {
				t.Fatalf("ArticleLink(%q) = %q, want %q", tt.href, got, tt.want)
			}
		})
	}
}

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

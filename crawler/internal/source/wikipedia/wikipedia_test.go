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
		{name: "relative", base: base, href: "/wiki/Go", want: "https://en.wikipedia.org/wiki/Go", ok: true},
		{name: "absolute http", href: "http://en.wikipedia.org/wiki/Go", want: "https://en.wikipedia.org/wiki/Go", ok: true},
		{name: "fragment", base: base, href: "/wiki/Go#History", want: "https://en.wikipedia.org/wiki/Go", ok: true},
		{name: "fragment only", base: base, href: "#History", want: SeedURL, ok: true},
		{name: "protocol relative", base: base, href: "//en.wikipedia.org/wiki/Go", want: "https://en.wikipedia.org/wiki/Go", ok: true},
		{name: "trailing slash", base: base, href: "/wiki/Go/", want: "https://en.wikipedia.org/wiki/Go", ok: true},
		{
			name: "parentheses",
			base: base,
			href: "/wiki/Go_(programming_language)",
			want: "https://en.wikipedia.org/wiki/Go_%28programming_language%29",
			ok:   true,
		},
		{
			name: "encoded parentheses",
			href: "https://en.wikipedia.org/wiki/Go_%28programming_language%29",
			want: "https://en.wikipedia.org/wiki/Go_%28programming_language%29",
			ok:   true,
		},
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
		{name: "query", base: base, href: "/wiki/Go?oldid=1", ok: false},
		{name: "absolute query", href: "https://en.wikipedia.org/wiki/Go?oldid=1", ok: false},
		{name: "edit link", base: base, href: "/w/index.php?title=Go&action=edit", ok: false},
		{name: "other language", href: "https://de.wikipedia.org/wiki/Elasticsearch", ok: false},
		{name: "mobile host", href: "https://en.m.wikipedia.org/wiki/Go", ok: false},
		{name: "external", href: "https://example.com/wiki/Go", ok: false},
		{name: "slash in title", base: base, href: "/wiki/Foo/Bar", ok: false},
		{name: "port", href: "https://en.wikipedia.org:443/wiki/Go", ok: false},
		{name: "empty", base: base, href: "  ", ok: false},
		{name: "relative without base", href: "/wiki/Go", ok: false},
		{name: "mailto", base: base, href: "mailto:a@b.c", ok: false},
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

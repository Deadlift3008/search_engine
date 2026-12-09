package source

import (
	"net/url"
	"testing"
)

func TestMatch(t *testing.T) {
	base := mustParse(t, "https://example.com/docs/Start")
	rule := Rule{Host: "example.com", PathPrefix: "/docs/", Scheme: "https"}

	tests := []struct {
		name string
		base *url.URL
		href string
		rule Rule
		want string
		ok   bool
	}{
		{name: "relative", base: base, href: "/docs/Go", rule: rule, want: "https://example.com/docs/Go", ok: true},
		{name: "absolute http", href: "http://example.com/docs/Go", rule: rule, want: "https://example.com/docs/Go", ok: true},
		{name: "fragment", base: base, href: "/docs/Go#History", rule: rule, want: "https://example.com/docs/Go", ok: true},
		{name: "fragment only", base: base, href: "#History", rule: rule, want: "https://example.com/docs/Start", ok: true},
		{name: "protocol relative", base: base, href: "//example.com/docs/Go", rule: rule, want: "https://example.com/docs/Go", ok: true},
		{name: "trailing slash", base: base, href: "/docs/Go/", rule: rule, want: "https://example.com/docs/Go", ok: true},
		{
			name: "parentheses",
			base: base,
			href: "/docs/Go_(programming_language)",
			rule: rule,
			want: "https://example.com/docs/Go_%28programming_language%29",
			ok:   true,
		},
		{
			name: "encoded parentheses",
			href: "https://example.com/docs/Go_%28programming_language%29",
			rule: rule,
			want: "https://example.com/docs/Go_%28programming_language%29",
			ok:   true,
		},
		{name: "nested path", base: base, href: "/docs/Foo/Bar", rule: rule, want: "https://example.com/docs/Foo/Bar", ok: true},
		{name: "query", base: base, href: "/docs/Go?oldid=1", rule: rule, ok: false},
		{name: "absolute query", href: "https://example.com/docs/Go?oldid=1", rule: rule, ok: false},
		{
			name: "query allowed",
			href: "https://example.com/docs/Go?oldid=1",
			rule: Rule{Host: "example.com", PathPrefix: "/docs/", Scheme: "https", AllowQuery: true},
			want: "https://example.com/docs/Go",
			ok:   true,
		},
		{name: "port", href: "https://example.com:443/docs/Go", rule: rule, ok: false},
		{
			name: "port allowed",
			href: "https://example.com:443/docs/Go",
			rule: Rule{Host: "example.com", PathPrefix: "/docs/", Scheme: "https", AllowPort: true},
			want: "https://example.com/docs/Go",
			ok:   true,
		},
		{name: "empty", base: base, href: "  ", rule: rule, ok: false},
		{name: "relative without base", href: "/docs/Go", rule: rule, ok: false},
		{name: "mailto", base: base, href: "mailto:a@b.c", rule: rule, ok: false},
		{name: "other host", href: "https://other.example/docs/Go", rule: rule, ok: false},
		{name: "wrong prefix", base: base, href: "/wiki/Go", rule: rule, ok: false},
		{
			name: "empty remainder",
			href: "https://example.com/",
			rule: Rule{Host: "example.com", PathPrefix: "/", Scheme: "https"},
			ok:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Match(tt.base, tt.href, tt.rule)
			if ok != tt.ok {
				t.Fatalf("Match(%q) ok=%v, want %v (got %q)", tt.href, ok, tt.ok, got)
			}
			if ok && got != tt.want {
				t.Fatalf("Match(%q) = %q, want %q", tt.href, got, tt.want)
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

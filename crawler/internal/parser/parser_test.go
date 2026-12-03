package parser

import (
	"net/url"
	"strings"
	"testing"

	"search_engine/crawler/internal/source/wikipedia"
)

func TestExtractWikipediaArticles(t *testing.T) {
	const page = "https://en.wikipedia.org/wiki/Elasticsearch"
	body := `
		<html><body>
			<a href="/wiki/Go">go</a>
			<a href="/wiki/File:Logo.svg">file</a>
			<a href="/wiki/Go#History">dup</a>
			<a href="https://en.wikipedia.org/wiki/Apache_Lucene?oldid=1">query</a>
			<a href="https://de.wikipedia.org/wiki/Go">de</a>
			<a href="/wiki/Apache_Lucene">lucene</a>
			<link href="/wiki/Hidden">
			<a>empty</a>
		</body></html>`

	got, err := New(wikipedia.ArticleLink).Extract(page, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"https://en.wikipedia.org/wiki/Go",
		"https://en.wikipedia.org/wiki/Apache_Lucene",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestExtractOtherSource(t *testing.T) {
	const page = "https://docs.example/guide/Start"
	body := `
		<html><body>
			<a href="/guide/Next">next</a>
			<a href="/guide/File:X">colon</a>
			<a href="/wiki/Go">wiki</a>
			<a href="https://en.wikipedia.org/wiki/Go">wiki abs</a>
			<a href="/guide/Next#section">dup</a>
			<a href="https://other.example/guide/No">other</a>
		</body></html>`

	got, err := New(exampleGuide).Extract(page, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"https://docs.example/guide/Next"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestAccept(t *testing.T) {
	p := New(wikipedia.ArticleLink)

	got, ok := p.Accept("http://en.wikipedia.org/wiki/Go#History")
	if !ok || got != "https://en.wikipedia.org/wiki/Go" {
		t.Fatalf("got %q ok=%v", got, ok)
	}
	if _, ok := p.Accept("/wiki/Go"); ok {
		t.Fatal("accepted a relative url without a base")
	}
	if _, ok := p.Accept("https://en.wikipedia.org/wiki/File:A.jpg"); ok {
		t.Fatal("accepted a file namespace url")
	}
}

func TestTitle(t *testing.T) {
	p := New(wikipedia.ArticleLink)

	got, err := p.Title(strings.NewReader(`<html><head><title>  Hello </title><title>Second</title></head></html>`))
	if err != nil {
		t.Fatal(err)
	}
	if got != "Hello" {
		t.Fatalf("title = %q", got)
	}

	got, err = p.Title(strings.NewReader(`<html><body><p>no title</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("title = %q, want empty", got)
	}
	if _, err := p.Title(nil); err == nil {
		t.Fatal("expected nil reader error")
	}
}

func TestExtractErrors(t *testing.T) {
	p := New(wikipedia.ArticleLink)
	if _, err := p.Extract("http://exa mple.com/wiki/Go", strings.NewReader(`<a href="/wiki/Go">x</a>`)); err == nil {
		t.Fatal("expected invalid page url error")
	}
	if _, err := p.Extract("/wiki/Go", strings.NewReader(`<a href="/wiki/Go">x</a>`)); err == nil {
		t.Fatal("expected relative page url error")
	}
	if _, err := p.Extract("https://en.wikipedia.org/wiki/Go", nil); err == nil {
		t.Fatal("expected nil reader error")
	}
	if _, err := New(nil).Extract("https://en.wikipedia.org/wiki/Go", strings.NewReader(`<a href="/wiki/Go">x</a>`)); err == nil {
		t.Fatal("expected nil link function error")
	}
}

// exampleGuide is a stand-in for a non-Wikipedia source.
func exampleGuide(base *url.URL, href string) (string, bool) {
	href = strings.TrimSpace(href)
	if href == "" {
		return "", false
	}
	ref, err := url.Parse(href)
	if err != nil || ref.RawQuery != "" || ref.ForceQuery {
		return "", false
	}
	var resolved *url.URL
	switch {
	case ref.IsAbs():
		resolved = ref
	case base == nil:
		return "", false
	default:
		resolved = base.ResolveReference(ref)
	}
	if resolved.Scheme != "https" || resolved.Host != "docs.example" {
		return "", false
	}
	cleaned := resolved.EscapedPath()
	const prefix = "/guide/"
	if !strings.HasPrefix(cleaned, prefix) {
		return "", false
	}
	title := strings.TrimPrefix(cleaned, prefix)
	if title == "" || strings.Contains(title, "/") || strings.Contains(title, ":") {
		return "", false
	}
	u := url.URL{Scheme: "https", Host: "docs.example", Path: cleaned}
	return u.String(), true
}

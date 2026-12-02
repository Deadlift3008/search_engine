// Package parser walks HTML and keeps the links a caller-supplied function accepts.
package parser

import (
	"fmt"
	"io"
	"net/url"

	"golang.org/x/net/html"
)

// LinkFunc reports whether href, resolved against base, should be crawled.
// It returns the canonical absolute URL used as the visited-set key.
// base may be nil when href is already absolute.
type LinkFunc func(base *url.URL, href string) (canonical string, ok bool)

// Parser extracts links by applying LinkFunc to every anchor.
type Parser struct {
	accept LinkFunc
}

// New returns a parser that keeps links accepted by accept.
func New(accept LinkFunc) *Parser {
	return &Parser{accept: accept}
}

// Extract returns the canonical links from anchors in document order.
// Duplicate targets on the same page are returned once.
func (p *Parser) Extract(pageURL string, r io.Reader) ([]string, error) {
	if p.accept == nil {
		return nil, fmt.Errorf("link function is nil")
	}
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, fmt.Errorf("parse page url: %w", err)
	}
	if !base.IsAbs() {
		return nil, fmt.Errorf("page url %q is not absolute", pageURL)
	}
	if r == nil {
		return nil, fmt.Errorf("nil document")
	}

	doc, err := html.Parse(r)
	if err != nil {
		return nil, err
	}

	var links []string
	seen := make(map[string]struct{})
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			if href, ok := anchorHref(n); ok {
				if canonical, ok := p.accept(base, href); ok {
					if _, exists := seen[canonical]; !exists {
						seen[canonical] = struct{}{}
						links = append(links, canonical)
					}
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)
	return links, nil
}

// Accept reports whether rawURL itself is in scope. It is used for the seed
// and for the final URL after redirects, where there is no page to resolve against.
func (p *Parser) Accept(rawURL string) (string, bool) {
	if p == nil || p.accept == nil {
		return "", false
	}
	return p.accept(nil, rawURL)
}

func anchorHref(n *html.Node) (string, bool) {
	for _, attr := range n.Attr {
		if attr.Key == "href" {
			return attr.Val, true
		}
	}
	return "", false
}

// Package parser walks HTML and keeps the links a caller-supplied function accepts.
package parser

import (
	"fmt"
	"io"
	"net/url"
	"strings"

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
	for n := doc; n != nil; n = nextNode(n, doc) {
		if n.Type != html.ElementNode || n.Data != "a" {
			continue
		}
		href, ok := anchorHref(n)
		if !ok {
			continue
		}
		canonical, ok := p.accept(base, href)
		if !ok {
			continue
		}
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}
		links = append(links, canonical)
	}
	return links, nil
}

// Title returns the text of the first title element with surrounding space removed.
// A document without a title returns an empty string.
func (p *Parser) Title(r io.Reader) (string, error) {
	if r == nil {
		return "", fmt.Errorf("nil document")
	}
	doc, err := html.Parse(r)
	if err != nil {
		return "", err
	}
	text, ok := findTitle(doc)
	if !ok {
		return "", nil
	}
	return strings.TrimSpace(text), nil
}

// Accept reports whether rawURL itself is in scope. It is used for the seed
// and for the final URL after redirects, where there is no page to resolve against.
func (p *Parser) Accept(rawURL string) (string, bool) {
	if p == nil || p.accept == nil {
		return "", false
	}
	return p.accept(nil, rawURL)
}

func findTitle(root *html.Node) (string, bool) {
	for n := root; n != nil; n = nextNode(n, root) {
		if n.Type == html.ElementNode && n.Data == "title" {
			return textContent(n), true
		}
	}
	return "", false
}

func textContent(root *html.Node) string {
	var b strings.Builder
	for n := root; n != nil; n = nextNode(n, root) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
	}
	return b.String()
}

// nextNode returns the next node in document order within root.
// Children are visited before the following sibling, and the walk stops at root.
func nextNode(n, root *html.Node) *html.Node {
	if n.FirstChild != nil {
		return n.FirstChild
	}
	for n != root && n != nil {
		if n.NextSibling != nil {
			return n.NextSibling
		}
		n = n.Parent
	}
	return nil
}

func anchorHref(n *html.Node) (string, bool) {
	for _, attr := range n.Attr {
		if attr.Key == "href" {
			return attr.Val, true
		}
	}
	return "", false
}

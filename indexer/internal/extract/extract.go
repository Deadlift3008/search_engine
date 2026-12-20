// Package extract turns stored HTML into a search document.
package extract

import (
	"fmt"
	"io"
	"strings"

	"golang.org/x/net/html"

	"search_engine/indexer/internal/schema"
)

// Document reads HTML and returns the schema document for the page.
// title is the text of the first title element with surrounding space removed.
// A missing title is an empty string.
// Headings h1, h2 and h3 are collected separately and also stay in body.
// When the page has #mw-content-text, body is that block without navigation,
// footer, infobox, navbox and service subtrees. Otherwise body is the page text
// outside those subtrees. script and style are dropped.
func Document(r io.Reader) (schema.Document, error) {
	if r == nil {
		return schema.Document{}, fmt.Errorf("nil document")
	}
	doc, err := html.Parse(r)
	if err != nil {
		return schema.Document{}, err
	}

	out := schema.Document{
		H1: []string{},
		H2: []string{},
		H3: []string{},
	}
	content := findByID(doc, "mw-content-text")
	var (
		body     strings.Builder
		nav      strings.Builder
		footer   strings.Builder
		infobox  strings.Builder
		navbox   strings.Builder
		service  strings.Builder
		sawTitle bool
	)
	for n := doc; n != nil; {
		skipChildren := false
		switch {
		case n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style"):
			skipChildren = true
		case n.Type == html.ElementNode && n.Data == "title" && !sawTitle:
			sawTitle = true
			out.Title = strings.TrimSpace(elementText(n))
		case n.Type == html.ElementNode && blockKind(n) != "":
			appendText(blockBuilder(blockKind(n), &nav, &footer, &infobox, &navbox, &service), elementText(n))
			skipChildren = true
		case n.Type == html.ElementNode && (n.Data == "h1" || n.Data == "h2" || n.Data == "h3"):
			text := collapse(elementText(n))
			if text != "" {
				switch n.Data {
				case "h1":
					out.H1 = append(out.H1, text)
				case "h2":
					out.H2 = append(out.H2, text)
				case "h3":
					out.H3 = append(out.H3, text)
				}
			}
		case n.Type == html.TextNode:
			if content == nil || within(n, content) {
				body.WriteString(n.Data)
				body.WriteByte(' ')
			}
		}
		n = nextNode(n, doc, skipChildren)
	}
	out.Body = collapse(body.String())
	out.Nav = collapse(nav.String())
	out.Footer = collapse(footer.String())
	out.Infobox = collapse(infobox.String())
	out.Navbox = collapse(navbox.String())
	out.Service = collapse(service.String())
	return out, nil
}

func blockBuilder(kind string, nav, footer, infobox, navbox, service *strings.Builder) *strings.Builder {
	switch kind {
	case "nav":
		return nav
	case "footer":
		return footer
	case "infobox":
		return infobox
	case "navbox":
		return navbox
	default:
		return service
	}
}

func blockKind(n *html.Node) string {
	id := attr(n, "id")
	switch id {
	case "mw-navigation", "mw-panel", "mw-panel-toc":
		return "nav"
	case "footer", "footer-places":
		return "footer"
	case "toc":
		return "service"
	}
	switch {
	case hasClass(n, "infobox"):
		return "infobox"
	case hasClass(n, "navbox"):
		return "navbox"
	case hasClass(n, "hatnote"), hasClass(n, "ambox"), hasClass(n, "metadata"),
		hasClass(n, "toc"), hasClass(n, "mw-editsection"), hasClass(n, "reflist"),
		hasClass(n, "references"), hasClass(n, "mw-references-wrap"):
		return "service"
	}
	return ""
}

func findByID(root *html.Node, id string) *html.Node {
	for n := root; n != nil; n = nextNode(n, root, false) {
		if n.Type == html.ElementNode && attr(n, "id") == id {
			return n
		}
	}
	return nil
}

func within(n, root *html.Node) bool {
	for n != nil {
		if n == root {
			return true
		}
		n = n.Parent
	}
	return false
}

func attr(n *html.Node, key string) string {
	for _, item := range n.Attr {
		if item.Key == key {
			return item.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, class string) bool {
	for _, item := range strings.Fields(attr(n, "class")) {
		if item == class {
			return true
		}
	}
	return false
}

func appendText(b *strings.Builder, text string) {
	text = collapse(text)
	if text == "" {
		return
	}
	if b.Len() > 0 {
		b.WriteByte(' ')
	}
	b.WriteString(text)
}

func collapse(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// elementText returns the text inside root, skipping script and style subtrees.
func elementText(root *html.Node) string {
	var b strings.Builder
	for n := root; n != nil; {
		skipChildren := n != root && n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style")
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		n = nextNode(n, root, skipChildren)
	}
	return b.String()
}

// nextNode returns the next node in document order within root.
// Children are visited before the following sibling. skipChildren stays on the
// current node and continues at its next sibling. The walk stops at root.
func nextNode(n, root *html.Node, skipChildren bool) *html.Node {
	if !skipChildren && n.FirstChild != nil {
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

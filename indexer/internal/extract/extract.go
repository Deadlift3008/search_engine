// Package extract turns stored HTML into the title and body of a search document.
package extract

import (
	"fmt"
	"io"
	"strings"

	"golang.org/x/net/html"
)

// Document reads HTML and returns the title and the body text.
// title is the text of the first title element with surrounding space removed.
// A missing title is an empty string.
// body is every text node outside script and style, collapsed to one line.
func Document(r io.Reader) (string, string, error) {
	if r == nil {
		return "", "", fmt.Errorf("nil document")
	}
	doc, err := html.Parse(r)
	if err != nil {
		return "", "", err
	}

	var (
		title    string
		sawTitle bool
		body     strings.Builder
	)
	for n := doc; n != nil; {
		skipChildren := false
		switch {
		case n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style"):
			skipChildren = true
		case n.Type == html.ElementNode && n.Data == "title" && !sawTitle:
			sawTitle = true
			title = strings.TrimSpace(elementText(n))
		case n.Type == html.TextNode:
			body.WriteString(n.Data)
			body.WriteByte(' ')
		}
		n = nextNode(n, doc, skipChildren)
	}
	return title, strings.Join(strings.Fields(body.String()), " "), nil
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

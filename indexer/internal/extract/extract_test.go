package extract

import (
	"strings"
	"testing"
)

func TestDocumentStripsScriptStyleAndCollapsesSpace(t *testing.T) {
	const page = `<!DOCTYPE html><html><head><title> Alpha  Title </title>` +
		`<style>p { color: red; }</style></head><body>` +
		`<script>secret()</script><p>Hello</p> <b>world</b></body></html>`

	doc, err := Document(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Alpha  Title" {
		t.Fatalf("title = %q", doc.Title)
	}
	if doc.Body != "Alpha Title Hello world" {
		t.Fatalf("body = %q", doc.Body)
	}
	if strings.Contains(doc.Body, "secret") || strings.Contains(doc.Body, "color") {
		t.Fatalf("body kept hidden text: %q", doc.Body)
	}
	for _, field := range []string{doc.Title, doc.Nav, doc.Footer, doc.Infobox, doc.Navbox, doc.Service} {
		if strings.Contains(field, "secret") || strings.Contains(field, "color") {
			t.Fatalf("hidden text leaked into %q", field)
		}
	}
	if doc.Nav != "" || doc.Footer != "" || doc.Infobox != "" || doc.Navbox != "" || doc.Service != "" {
		t.Fatalf("service fields = %+v", doc)
	}
}

func TestDocumentEmptyTitle(t *testing.T) {
	doc, err := Document(strings.NewReader(`<p>Only body</p>`))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "" {
		t.Fatalf("title = %q", doc.Title)
	}
	if doc.Body != "Only body" {
		t.Fatalf("body = %q", doc.Body)
	}
}

func TestDocumentNilReader(t *testing.T) {
	if _, err := Document(nil); err == nil {
		t.Fatal("expected error")
	}
}

func TestDocumentHeadingsStayInBody(t *testing.T) {
	const page = `<html><body><div id="mw-content-text">` +
		`<h1>Main heading</h1><h2>History</h2><h2>Features</h2><h3>Current</h3>` +
		`<p>Article text</p></div></body></html>`
	doc, err := Document(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.H1) != 1 || doc.H1[0] != "Main heading" {
		t.Fatalf("h1 = %#v", doc.H1)
	}
	if len(doc.H2) != 2 || doc.H2[0] != "History" || doc.H2[1] != "Features" {
		t.Fatalf("h2 = %#v", doc.H2)
	}
	if len(doc.H3) != 1 || doc.H3[0] != "Current" {
		t.Fatalf("h3 = %#v", doc.H3)
	}
	for _, part := range []string{"Main heading", "History", "Features", "Current", "Article text"} {
		if !strings.Contains(doc.Body, part) {
			t.Fatalf("body missing %q: %q", part, doc.Body)
		}
	}
}

func TestDocumentSeparatesWikiBlocks(t *testing.T) {
	const page = `<html><body>` +
		`<div id="mw-navigation">Site menu</div>` +
		`<div id="mw-panel">Side panel</div>` +
		`<div id="mw-content-text">` +
		`<div class="hatnote">See also note</div>` +
		`<table class="infobox"><tr><td>Infobox value</td></tr></table>` +
		`<p>Main article</p>` +
		`<div class="ambox">Notice</div>` +
		`<div class="metadata">Meta line</div>` +
		`<div id="toc" class="toc">Contents box</div>` +
		`<span class="mw-editsection">edit</span>` +
		`<div class="reflist">Reference one</div>` +
		`<table class="navbox"><tr><td>Navbox links</td></tr></table>` +
		`</div>` +
		`<div id="footer">Footer links</div>` +
		`</body></html>`
	doc, err := Document(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Body != "Main article" {
		t.Fatalf("body = %q", doc.Body)
	}
	if doc.Nav != "Site menu Side panel" {
		t.Fatalf("nav = %q", doc.Nav)
	}
	if doc.Footer != "Footer links" {
		t.Fatalf("footer = %q", doc.Footer)
	}
	if doc.Infobox != "Infobox value" {
		t.Fatalf("infobox = %q", doc.Infobox)
	}
	if doc.Navbox != "Navbox links" {
		t.Fatalf("navbox = %q", doc.Navbox)
	}
	for _, part := range []string{"See also note", "Notice", "Meta line", "Contents box", "edit", "Reference one"} {
		if !strings.Contains(doc.Service, part) {
			t.Fatalf("service missing %q: %q", part, doc.Service)
		}
	}
}

func TestDocumentFallbackBodySkipsServiceBlocks(t *testing.T) {
	const page = `<html><body><p>Visible text</p><div id="mw-navigation">Hidden menu</div></body></html>`
	doc, err := Document(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Body != "Visible text" {
		t.Fatalf("body = %q", doc.Body)
	}
	if doc.Nav != "Hidden menu" {
		t.Fatalf("nav = %q", doc.Nav)
	}
}

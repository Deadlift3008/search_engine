package extract

import (
	"strings"
	"testing"
)

func TestDocumentStripsScriptStyleAndCollapsesSpace(t *testing.T) {
	const page = `<!DOCTYPE html><html><head><title> Alpha  Title </title>` +
		`<style>p { color: red; }</style></head><body>` +
		`<script>secret()</script><p>Hello</p> <b>world</b></body></html>`

	title, body, err := Document(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	if title != "Alpha  Title" {
		t.Fatalf("title = %q", title)
	}
	if body != "Alpha Title Hello world" {
		t.Fatalf("body = %q", body)
	}
	if strings.Contains(body, "secret") || strings.Contains(body, "color") {
		t.Fatalf("body kept hidden text: %q", body)
	}
}

func TestDocumentEmptyTitle(t *testing.T) {
	title, body, err := Document(strings.NewReader(`<p>Only body</p>`))
	if err != nil {
		t.Fatal(err)
	}
	if title != "" {
		t.Fatalf("title = %q", title)
	}
	if body != "Only body" {
		t.Fatalf("body = %q", body)
	}
}

func TestDocumentNilReader(t *testing.T) {
	if _, _, err := Document(nil); err == nil {
		t.Fatal("expected error")
	}
}

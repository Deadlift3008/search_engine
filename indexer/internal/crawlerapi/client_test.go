package crawlerapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeliverAck(t *testing.T) {
	var acked string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if err := r.Body.Close(); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/v1/pages/deliver":
			if !strings.Contains(string(body), `"limit":2`) {
				t.Errorf("deliver body = %s", body)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"pages":[{"id":7,"url":"https://example.test/a","html":"<p>a</p>","attempt":3}]}`)
		case "/v1/pages/ack":
			acked = string(body)
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := client.Deliver(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].ID != 7 || pages[0].Attempt != 3 || pages[0].HTML != "<p>a</p>" {
		t.Fatalf("pages = %+v", pages)
	}
	if err := client.Ack(context.Background(), []Ref{{ID: 7, Attempt: 3}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(acked, `"id":7`) || !strings.Contains(acked, `"attempt":3`) {
		t.Fatalf("ack body = %s", acked)
	}
}

func TestExport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if err := r.Body.Close(); err != nil {
			t.Error(err)
		}
		if r.URL.Path != "/v1/pages/export" {
			http.NotFound(w, r)
			return
		}
		if !strings.Contains(string(body), `"limit":2`) || !strings.Contains(string(body), `"after_id":4`) {
			t.Errorf("export body = %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"pages":[{"id":7,"url":"https://example.test/a","html":"<p>a</p>"}]}`)
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := client.Export(context.Background(), 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].ID != 7 || pages[0].HTML != "<p>a</p>" {
		t.Fatalf("pages = %+v", pages)
	}
}

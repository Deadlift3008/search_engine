// Package delivery hands stored pages to other processes and waits for an explicit ack.
package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"search_engine/crawler/internal/storage/postgres"
)

const maxLimit = 1000

// NewHandler serves deliver, ack, fail, and export. maxAttempts is the last hand-out a page receives.
func NewHandler(store *postgres.Store, maxAttempts int) http.Handler {
	mux := http.NewServeMux()
	h := handler{store: store, maxAttempts: maxAttempts}
	mux.HandleFunc("POST /v1/pages/deliver", h.deliver)
	mux.HandleFunc("POST /v1/pages/ack", h.ack)
	mux.HandleFunc("POST /v1/pages/fail", h.fail)
	mux.HandleFunc("POST /v1/pages/export", h.export)
	return mux
}

type handler struct {
	store       *postgres.Store
	maxAttempts int
}

type pageBody struct {
	ID      int64  `json:"id"`
	URL     string `json:"url,omitempty"`
	HTML    string `json:"html,omitempty"`
	Attempt int    `json:"attempt"`
}

func (h handler) deliver(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Limit int `json:"limit"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Limit < 1 || req.Limit > maxLimit {
		writeError(w, http.StatusBadRequest, fmt.Errorf("limit must be from 1 to %d", maxLimit))
		return
	}
	pages, err := h.store.Deliver(r.Context(), req.Limit, h.maxAttempts)
	if err != nil {
		log.Printf("deliver: %v", err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(pages) > 0 {
		log.Printf("deliver pages=%d limit=%d", len(pages), req.Limit)
	}
	out := make([]pageBody, 0, len(pages))
	for _, page := range pages {
		out = append(out, pageBody{ID: page.ID, URL: page.URL, HTML: page.HTML, Attempt: page.Attempt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": out})
}

func (h handler) export(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Limit   int   `json:"limit"`
		AfterID int64 `json:"after_id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Limit < 1 || req.Limit > maxLimit {
		writeError(w, http.StatusBadRequest, fmt.Errorf("limit must be from 1 to %d", maxLimit))
		return
	}
	if req.AfterID < 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("after_id must be >= 0"))
		return
	}
	pages, err := h.store.Export(r.Context(), req.AfterID, req.Limit)
	if err != nil {
		log.Printf("export: %v", err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(pages) > 0 {
		log.Printf("export pages=%d limit=%d after_id=%d", len(pages), req.Limit, req.AfterID)
	}
	out := make([]pageBody, 0, len(pages))
	for _, page := range pages {
		out = append(out, pageBody{ID: page.ID, URL: page.URL, HTML: page.HTML})
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": out})
}

func (h handler) ack(w http.ResponseWriter, r *http.Request) {
	refs, err := readRefs(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := h.store.Ack(r.Context(), refs); err != nil {
		log.Printf("ack: %v", err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(refs) > 0 {
		log.Printf("ack pages=%d", len(refs))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h handler) fail(w http.ResponseWriter, r *http.Request) {
	refs, err := readRefs(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := h.store.Fail(r.Context(), refs, h.maxAttempts); err != nil {
		log.Printf("fail: %v", err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(refs) > 0 {
		log.Printf("fail pages=%d", len(refs))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func readRefs(r *http.Request) ([]postgres.Ref, error) {
	var req struct {
		Pages []pageBody `json:"pages"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	refs := make([]postgres.Ref, len(req.Pages))
	for i, page := range req.Pages {
		if page.ID < 1 || page.Attempt < 1 {
			return nil, fmt.Errorf("page id and attempt must be positive")
		}
		refs[i] = postgres.Ref{ID: page.ID, Attempt: page.Attempt}
	}
	return refs, nil
}

func readJSON(r *http.Request, dest any) error {
	defer func() {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
	}()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dest); err != nil {
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		log.Printf("write json: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// RunReaper releases expired leases until ctx is cancelled.
func RunReaper(ctx context.Context, store *postgres.Store, interval, lease time.Duration, maxAttempts int) error {
	for {
		n, err := store.Reap(ctx, lease, maxAttempts)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if n > 0 {
			log.Printf("reaped %d", n)
		}
		if err := wait(ctx, interval); err != nil {
			return nil
		}
	}
}

func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

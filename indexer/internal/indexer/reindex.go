package indexer

import (
	"context"
	"fmt"
	"log"
	"strings"

	"search_engine/indexer/internal/extract"
)

// Exporter reads stored pages without leasing them.
type Exporter interface {
	Export(ctx context.Context, afterID int64, limit int) ([]Page, error)
}

// VersionIndex creates a physical index and writes documents into it.
type VersionIndex interface {
	CreateVersion(ctx context.Context, version int) error
	BulkVersion(ctx context.Context, version int, docs []Document) ([]BulkResult, error)
	RefreshVersion(ctx context.Context, version int) error
}

// Reindex fills the physical index of version from every exported page.
// The alias is left unchanged.
func Reindex(ctx context.Context, source Exporter, index VersionIndex, embedder Embedder, dims, version, batchSize int) error {
	if source == nil || index == nil || embedder == nil {
		return fmt.Errorf("reindex source, index, and embedder are required")
	}
	if dims < 1 || version < 1 || batchSize < 1 {
		return fmt.Errorf("reindex settings must be positive")
	}
	if err := index.CreateVersion(ctx, version); err != nil {
		return err
	}
	var afterID int64
	for {
		pages, err := source.Export(ctx, afterID, batchSize)
		if err != nil {
			return err
		}
		if len(pages) == 0 {
			return index.RefreshVersion(ctx, version)
		}
		docs := make([]Document, 0, len(pages))
		for _, page := range pages {
			afterID = page.ID
			doc, err := extract.Document(strings.NewReader(page.HTML))
			if err != nil {
				return fmt.Errorf("extract %s: %w", page.URL, err)
			}
			doc.ID = page.ID
			doc.URL = page.URL
			vector, err := embedder.Embed(ctx, strings.TrimSpace(doc.Title+"\n"+doc.Body))
			if err != nil {
				return fmt.Errorf("embed %s: %w", page.URL, err)
			}
			if len(vector) != dims {
				return fmt.Errorf("embed %s: got %d dimensions", page.URL, len(vector))
			}
			doc.Embedding = vector
			docs = append(docs, doc)
		}
		results, err := index.BulkVersion(ctx, version, docs)
		if err != nil {
			return err
		}
		for _, result := range results {
			if !result.OK {
				return fmt.Errorf("index %d: %s", result.ID, result.Reason)
			}
		}
		log.Printf("reindex pages=%d after_id=%d", len(pages), afterID)
	}
}

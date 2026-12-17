//go:build !cgo

// Package chunker — no-CGO fallback for on-demand PDF section cropping.
//
// Without the native PDF backend, chunks pass through unchanged.
package chunker

import (
	"context"

	"ragflow/internal/ingestion/component/schema"

	"gorm.io/gorm"
)

func cropPDFPreviews(_ context.Context, _ *gorm.DB, _ schema.ChunkerFromUpstream, chunks []schema.ChunkDoc, _ string) []schema.ChunkDoc {
	return chunks
}

// Keep the inline image fallback when PDF rendering is unavailable.
func hasCropRegion(_ schema.ChunkDoc) bool { return false }

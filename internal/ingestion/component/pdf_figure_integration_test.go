//go:build integration && cgo

package component

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"testing"
	"time"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/mediacache"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/server"
	"ragflow/internal/storage"
)

// TestPDFFigureMediaLifecycle exercises rendering, the run cache and object
// storage without needing a layout model or a document database.
func TestPDFFigureMediaLifecycle(t *testing.T) {
	path := os.Getenv("RAGFLOW_PDF_MEDIA_CONFIG")
	if path == "" {
		t.Skip("set RAGFLOW_PDF_MEDIA_CONFIG to a test config with Kvrocks and MinIO")
	}
	if err := server.Init(path); err != nil {
		t.Fatal(err)
	}
	if err := kvrocks.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	kv := kvrocks.Get()
	store, err := storage.NewMinioStorage(server.GetConfig().GetMinioConfig())
	if err != nil {
		t.Fatal(err)
	}
	factory := storage.GetStorageFactory()
	previous := factory.GetStorage()
	factory.SetStorage(store)
	defer factory.SetStorage(previous)
	id := fmt.Sprintf("it-pdf-%d", time.Now().UnixNano())
	ctx := runtime.WithState(t.Context(), runtime.NewCanvasState("", ""))
	globals.SetTaskID(ctx, id)
	ctx = media.WithCache(ctx, mediacache.New(kv, id))
	defer mediacache.PurgeTask(ctx, kv, id)
	figure := cgoPositions()
	figure["doc_type_kwd"] = "image"
	figure["text"] = "diagram"
	result := parser.ParseResult{JSON: parser.MapsToItems([]map[string]any{figure})}
	if err := cachePDFFigures(ctx, makeTestPDF(1), &result); err != nil {
		t.Fatal(err)
	}
	item := result.JSON[0].ToMap()
	data, ref, err := ResolveMediaRef(ctx, item)
	if err != nil || ref == nil || ref.Scope != id {
		t.Fatalf("reference %v, error %v", ref, err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	defer store.RemoveEmptyBucket(ctx, id)
	defer store.Remove(ctx, id, "figure")
	if _, err := DefaultImageUploader(ctx, id, "figure", data); err != nil {
		t.Fatal(err)
	}
	if err := mediacache.PurgeTask(ctx, kv, id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ResolveMediaRef(ctx, item); !errors.Is(err, media.ErrMediaNotFound) {
		t.Fatalf("after purge: %v", err)
	}
	got, err := store.Get(ctx, id, "figure")
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("persistent image after purge: bytes=%d, error=%v", len(got), err)
	}
}

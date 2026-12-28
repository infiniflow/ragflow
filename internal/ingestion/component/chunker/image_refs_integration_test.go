//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

//go:build integration && cgo

package chunker

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/mediacache"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/server"
	"ragflow/internal/server/config"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/storage"
	"ragflow/internal/utility"
)

// A repeated asset shares a parser cache entry but has two independent anchors.
// The index protects both objects after the run cache has been purged.
func TestMarkdownImageReferencesLifecycle(t *testing.T) {
	path, host := os.Getenv("RAGFLOW_PDF_MEDIA_CONFIG"), os.Getenv("RAGFLOW_PDF_IMAGE_TEST_ES")
	if path == "" || host == "" {
		t.Skip("requires a Kvrocks and MinIO test config and Elasticsearch")
	}
	if err := server.Init(path); err != nil {
		t.Fatal(err)
	}
	kb := fmt.Sprintf("imageit%d", time.Now().UnixNano())
	const doc = "ordered"
	ctx, cancel := context.WithTimeout(withIngestionGlobals(t, kb, doc), time.Minute)
	defer cancel()
	kv, err := kvrocks.Dial(ctx, server.GetConfig().GetKvrocksConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer kv.GetClient().Close()
	store, err := storage.NewMinioStorage(server.GetConfig().GetMinioConfig())
	if err != nil {
		t.Fatal(err)
	}
	factory := storage.GetStorageFactory()
	previous := factory.GetStorage()
	factory.SetStorage(store)
	defer factory.SetStorage(previous)
	defer store.RemoveBucket(context.Background(), kb)
	eng, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts: host, Username: os.Getenv("ES_USERNAME"), Password: os.Getenv("ES_PASSWORD"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	index := "ragflow_" + kb
	defer eng.DropChunkStore(context.Background(), index, kb)

	run := component.NewImageUploadRun(&entity.IngestionTask{
		ID: kb, DocumentID: doc, DatasetID: kb, PipelineLogID: &kb,
	}, kv)
	ctx = component.WithImageUploadRun(media.WithCache(ctx, mediacache.New(kv, kb)), run)
	defer mediacache.PurgeTask(context.Background(), kv, kb)
	pending := 0
	settle := func(ctx context.Context) error {
		return run.Settle(ctx, func(images []entity.ImageRefOwner) error {
			pending = len(images)
			if err := chunkversion.RefreshImageOwners(ctx, eng, index, kb); err != nil {
				return err
			}
			return chunkversion.ReclaimImageRefs(ctx, eng, index, kb, doc, images)
		})
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer stop()
		if err := settle(cleanup); err != nil {
			t.Error(err)
		}
	}()
	p, _, err := parser.GetParser(utility.FileTypeMarkdown, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uri = "data:image/png;base64," + pngBase64
	source := "A🙂 ![first](" + uri + ") B ![second](" + uri + ") C"
	parsed := p.ParseWithResult(parser.WithInlineImages(ctx), "ordered.md", []byte(source))
	if parsed.Err != nil {
		t.Fatal(parsed.Err)
	}
	token, err := NewTokenChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences})
	if err != nil {
		t.Fatal(err)
	}
	out, err := (&imageUploadDecorator{inner: token}).Invoke(ctx, nil, map[string]any{
		"name": "ordered.md", "file_type": "markdown", "json": parsed.JSON,
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := outputChunks(t, out)
	if len(rows) != 1 {
		t.Fatalf("expected a single text chunk, got %d", len(rows))
	}
	if _, err := indexdoc.ProcessChunksForPipeline(rows, doc, "ordered.md", time.Now()); err != nil {
		t.Fatal(err)
	}
	refs := entity.StoredChunkImageRefs(rows[0])
	if len(refs) != 2 || refs[0].ImageID == refs[1].ImageID {
		t.Fatalf("expected two occurrences, got %+v", refs)
	}
	body := []rune(rows[0]["content_with_weight"].(string))
	for i, caption := range []string{"first", "second"} {
		offset := refs[i].TextOffset
		if refs[i].Caption != caption || offset < 0 || offset >= len(body) || !strings.HasSuffix(strings.TrimSpace(string(body[:offset])), []string{"A🙂", "B"}[i]) || strings.Contains(string(body), caption) {
			t.Fatalf("anchor %d in %q does not point to %q", offset, body, caption)
		}
	}
	if _, err := eng.InsertChunksNoRefresh(ctx, rows, index, kb, "English"); err != nil {
		t.Fatal(err)
	}
	if err := mediacache.PurgeTask(ctx, kv, kb); err != nil {
		t.Fatal(err)
	}
	// Simulate an interruption between publishing the row and acknowledging it.
	if err := settle(ctx); err != nil {
		t.Fatal(err)
	}
	if pending != 2 {
		t.Fatalf("settled %d uploads, want 2", pending)
	}
	owners, err := chunkversion.CollectImageRefs(ctx, eng, index, kb, doc)
	if err != nil || len(owners) != 2 {
		t.Fatalf("indexed owners: %v, error: %v", owners, err)
	}
	want, err := base64.StdEncoding.DecodeString(pngBase64)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		data, err := store.Get(ctx, kb, entity.ChunkImageObjectKey(kb, ref.ImageID))
		if err != nil || !bytes.Equal(data, want) {
			t.Fatalf("stored %s after cache purge: %d bytes, %v", ref.ImageID, len(data), err)
		}
	}
	if _, err := eng.DeleteChunks(ctx, map[string]any{"doc_id": doc}, index, kb); err != nil {
		t.Fatal(err)
	}
	if err := chunkversion.ReclaimImageRefs(ctx, eng, index, kb, doc, owners); err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		if exists, err := store.ObjectExists(ctx, kb, entity.ChunkImageObjectKey(kb, ref.ImageID)); err != nil || exists {
			t.Fatalf("deleted image %s: exists=%t, error=%v", ref.ImageID, exists, err)
		}
	}
}

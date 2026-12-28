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

// Package chunker holds the ingestion chunker components. The variants share
// the same upstream payload (schema.ChunkerFromUpstream) and the same output
// shape (schema.ChunkerOutputs); each registers via MustRegisterChunker from
// its own file.
//
// The package is intentionally separate from internal/agent/component/
// (the agent canvas) and from internal/ingestion/component/schema/
// (the wire types). Wiring it as a separate package keeps the
// registry tidy.
package chunker

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"

	"gorm.io/gorm"
)

// MustRegisterChunker registers a single chunker component under
// CategoryIngestion. Each chunker file carries exactly one
// init() that calls this with the registered component's name; the
// factory body resolves the typed constructor via newChunkerByName
// (in common.go).
// One helper call per file keeps the registration surface flat.
func MustRegisterChunker(name string) {
	factory := func(_ string, params map[string]any) (runtime.Component, error) {
		comp, err := newChunkerByName(name, params)
		if err != nil {
			return nil, err
		}
		return &imageUploadDecorator{inner: comp}, nil
	}
	runtime.MustRegister(name, runtime.CategoryIngestion, factory, runtime.Metadata{
		Version: "1.0.0",
		Inputs:  ChunkerInputs,
		Outputs: ChunkerOutputs,
	})
}

// imageUploadDecorator wraps a chunker component. Before upload it writes
// ck["id"] (the single source of chunk identity) for every chunk; then it runs
// uploadChunkMedia which reads ck["id"] and uploads raw or deferred images.
type imageUploadDecorator struct {
	inner runtime.Component
}

// Invoke runs the wrapped chunker, stamps deterministic chunk ids, and uploads
// any remaining inline or deferred media before the chunks leave the component.
func (d *imageUploadDecorator) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	out, err := d.inner.Invoke(ctx, db, inputs)
	if err != nil {
		return nil, err
	}
	// Chunkers report input-shape failures through _ERROR instead of a Go
	// error (the legacy flow contract). This decorator is the pipeline-facing
	// component, so promote that envelope to a real error: otherwise the run
	// continues with an empty chunk list and a malformed input looks like an
	// empty document.
	if msg, _ := out["_ERROR"].(string); strings.TrimSpace(msg) != "" {
		return nil, errors.New(msg)
	}
	// Accept the legacy []map[string]any carrier verbatim (no round-trip, so
	// the id-stamp/upload logic below sees the exact maps the chunker emitted).
	// The typed []ChunkDoc carrier is normalized via GetChunks, which also
	// bridges []any-of-map, so this choke point no longer silently skips the
	// whole id-stamp/upload pass on a carrier-type mismatch.
	var chunks []map[string]any
	switch v := out["chunks"].(type) {
	case []map[string]any:
		chunks = v
	default:
		if typed, ok := schema.GetChunks(out); ok {
			chunks = schema.ChunkDocsToMaps(typed)
			// Write the normalized carrier back so the in-place id-stamp and
			// image-drop mutations below propagate to the emitted envelope
			// (the legacy []map[string]any path shares the reference already).
			out["chunks"] = chunks
		}
	}
	if len(chunks) == 0 {
		return out, nil
	}

	if page, ok := d.inner.(*PageChunkerComponent); ok && page.param.forwardImage && page.param.references(ctx) {
		for _, key := range []string{"name", "file_type", "bucket", "path", "doc_id", "file", "lang"} {
			if v, ok := inputs[key]; ok {
				out[key] = v
			}
		}
		for _, row := range chunks {
			if row[schema.ChunkFiguresKey] != nil {
				return out, nil
			}
		}
	}
	chunks = previewChunks(ctx, chunks)
	out["chunks"] = chunks

	kbID, docID := resolveImageUploadContext(ctx, inputs)

	// Keep IDs assigned by streamed crop uploads or title-family processing.
	// Assign the rest before upload so the index and object storage use the same ID.
	var grouped []map[string]any
	start := 0
	seenPageIDs := make(map[string]int)
	for i, ck := range chunks {
		figures, _ := ck[schema.ChunkFiguresKey].([]schema.ChunkFigure)
		delete(ck, schema.ChunkFiguresKey)
		if len(figures) > 0 {
			// A configured parent carries the figures once, on its first child.
			end := i + 1
			if identity := ck[schema.ParentImageIdentityKey]; identity != nil {
				for end < len(chunks) && chunks[end][schema.ParentImageIdentityKey] == identity {
					end++
				}
			}
			children, err := uploadFigures(ctx, chunks[i:end], kbID, docID, figures)
			if err != nil {
				return nil, err
			}
			if len(children) > 0 {
				grouped = append(grouped, chunks[start:end]...)
				grouped = append(grouped, children...)
				start = end
			}
		}
		delete(ck, "media_omitted")
		if ck["media_preview"] == true {
			if text, _ := ck["text"].(string); strings.TrimSpace(removeTag(text)) == "" {
				delete(ck, "media_ref")
			}
		}
		delete(ck, "media_preview")
		if id, ok := ck["id"]; ok && id != "" {
			continue
		}
		text, err := requireChunkText(ck)
		if err != nil {
			return nil, err
		}
		if occurrence := docxTableImageIdentity(ck); occurrence != "" {
			text = occurrence
		} else if pageIdentity := pageScopedChunkIdentity(ck, text, seenPageIDs); pageIdentity != "" {
			text = pageIdentity
		} else if text == "" {
			docType, _ := ck["doc_type_kwd"].(string)
			matrix := chunkPositionMatrix(ck)
			if isMediaDocType(docType) && len(matrix) > 0 {
				text = mediaTextIdentity("", true, matrix)
			} else {
				image, _ := ck["image"].(string)
				imgID, _ := ck["img_id"].(string)
				text = mediaChunkIdentity(image, imgID, entity.MediaRefFromAny(ck["media_ref"]))
			}
		} else {
			docType, _ := ck["doc_type_kwd"].(string)
			text = mediaTextIdentity(text, isMediaDocType(docType), chunkPositionMatrix(ck))
		}
		ck["id"] = common.ChunkID(docID, text)
	}

	if !skipPreviewMedia(kbID, chunks) && kbID != "" {
		if _, err := uploadChunkMedia(ctx, chunks, ChunkImageUploader, kbID, docID); err != nil {
			return nil, err
		}
	}

	if grouped != nil {
		out["chunks"] = append(grouped, chunks[start:]...)
	}
	return out, nil
}

// A Word table can repeat both the image and its caption. The parser's
// table ID and media order identify the occurrence, and the digest identifies
// its original bytes independently of the VLM description and run cache.
func docxTableImageIdentity(ck map[string]any) string {
	table, _ := ck["parent_table_id"].(string)
	if ck["doc_type_kwd"] != "image" || table == "" {
		return ""
	}
	ref := entity.MediaRefFromAny(ck["media_ref"])
	order, ok := schema.NumericFromAny(ck["media_order"])
	if ref == nil || ref.Format != "docx" || !ok || order < 1 {
		return ""
	}
	return mediaChunkIDPrefix + table + ":" + strconv.FormatFloat(order, 'f', -1, 64) + ":" + ref.SHA256
}

// pageScopedChunkIdentity disambiguates non-PDF page-scoped chunks (such as
// presentation slides, split sub-chunks, and textless image-only slides) that
// carry identical text or media on different pages so they do not overwrite
// each other's chunk ID or uploaded image object.
func pageScopedChunkIdentity(ck map[string]any, text string, seen map[string]int) string {
	if len(chunkPositionMatrix(ck)) > 0 {
		return ""
	}
	page, ok := schema.NumericFromAny(ck["page_number"])
	if !ok || int(page) <= 0 {
		return ""
	}
	mediaKey := ""
	if ref := entity.MediaRefFromAny(ck["media_ref"]); ref != nil {
		mediaKey = ref.SHA256
	} else if imgID, _ := ck["img_id"].(string); imgID != "" {
		mediaKey = imgID
	} else if img, _ := ck["image"].(string); img != "" {
		mediaKey = img
	}
	pageStr := strconv.Itoa(int(page))
	mediaLenStr := strconv.Itoa(len(mediaKey))
	seenKey := pageStr + "\x00" + mediaLenStr + ":" + mediaKey + "\x00" + text
	occ := seen[seenKey]
	seen[seenKey] = occ + 1
	return "\x00page:" + pageStr + ":" + strconv.Itoa(occ) + ":" + mediaLenStr + ":" + mediaKey + "\x00" + text
}

// ChunkerInputs is the static, registered input descriptor shared
// by all chunker variants.
var ChunkerInputs = map[string]string{
	"chunks":        "Optional upstream chunk list (structured JSON form).",
	"name":          "Source document name. Not required on the payload: when absent it is read from the workflow-wide globals bag (CanvasState.Globals) via globals.GlobalOrInput.",
	"file_type":     "Canonical parser routing extension used by GeneralChunker.",
	"_created_time": "Optional upstream timestamp (RFC3339Nano, s).",
	"_elapsed_time": "Optional upstream elapsed time (s).",
}

// ChunkerOutputs is the static, registered output descriptor shared
// by all chunker variants.
//
// Note: this map is the component's emitted output only. Run-level metadata
// that downstream components still need — name, tenant_id, kb_id — is NOT
// re-emitted here; it lives in the workflow-wide CanvasState.Globals bag and
// is read directly from ctx (see runtime.CanvasState.Globals and
// globals.GlobalOrInput). Do not add those keys here.
var ChunkerOutputs = map[string]string{
	"chunks": "list[object]: per-chunk map (text + optional meta keys).",
	"_ERROR": "Set only on validation failure.",
}

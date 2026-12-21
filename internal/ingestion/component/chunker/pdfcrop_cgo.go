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

//go:build cgo

// Package chunker renders previews whose regions depend on the final chunks.
// Parser figures already carry their own deferred media references.
package chunker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"slices"
	"sync"
	"sync/atomic"

	"go.uber.org/zap"

	agentruntime "ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	"ragflow/internal/deepdoc/parser/pdf/util"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"

	"gorm.io/gorm"
)

// Decide whether to read the PDF after merging and splitting. A new text
// chunk can inherit coordinates without inheriting the input preview.
func cropPDFPreviews(ctx context.Context, db *gorm.DB, up schema.ChunkerFromUpstream, chunks []schema.ChunkDoc, caller string) []schema.ChunkDoc {
	if !slices.ContainsFunc(chunks, needsCrop) {
		return chunks
	}
	engine, err := newPDFEngineFromUpstream(ctx, db, up)
	if err != nil {
		common.Warn(caller+": could not open PDF for on-demand cropping", zap.Error(err))
	}
	if engine == nil {
		return chunks
	}
	defer engine.Close()
	return cropImageChunks(ctx, engine, chunks)
}

// newPDFEngineFromUpstream re-acquires the source PDF from storage using the
// same resolution the Parser uses, then opens a native engine. It returns
// (nil, nil) when no storage reference is present or the bytes are not a PDF,
// so callers can treat a nil engine as "no cropping".
func newPDFEngineFromUpstream(ctx context.Context, db *gorm.DB, up schema.ChunkerFromUpstream) (deepdoctype.PDFEngine, error) {
	var data []byte
	var err error
	switch {
	case up.Bucket != "" && up.Path != "":
		data, err = component.FetchBinary(ctx, up.Bucket, up.Path)
	case up.DocID != "":
		var ref *component.DocumentStorageRef
		ref, err = component.ResolveDocumentStorage(ctx, db, up.DocID)
		if err == nil && ref != nil {
			data, err = component.FetchRef(ctx, ref)
		}
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Only PDFs can be cropped. Guard against other binary types so a
	// non-PDF pipeline that happens to forward doc_id stays a no-op.
	if len(data) < 5 || string(data[:5]) != "%PDF-" {
		return nil, nil
	}
	return deepdocpdf.NewEngine(data)
}

// cropJob is one chunk's crop + PNG-encode work.
type cropJob func(context.Context)

const cropPoolQueueFactor = 4

var (
	cropPoolOnce sync.Once
	cropPool     *utility.WorkerPool[cropJob, struct{}]
)

// cropWorkerPool returns the process-wide crop worker pool. Concurrent
// documents share this pool, so crop concurrency is capped globally instead of
// per cropImageChunks call. It is created lazily so its default size sees the
// page concurrency registered at server start (pdf.SetPageConcurrency); package
// initialization would freeze the pre-config default.
func cropWorkerPool() *utility.WorkerPool[cropJob, struct{}] {
	cropPoolOnce.Do(func() {
		n := cropConcurrency()
		cropPool = utility.NewWorkerPool[cropJob, struct{}](
			n, n*cropPoolQueueFactor,
			func(ctx context.Context, job cropJob) (struct{}, error) {
				job(ctx)
				return struct{}{}, nil
			},
		)
	})
	return cropPool
}

// cropConcurrency returns the process-wide crop worker count. The CGO pdfium
// render is serialized by pdfsync.Mu inside the engine, so raising this mostly
// parallelises the pure-Go crop + PNG-encode path (CropSectionImage ->
// image/png), which was the dominant cost in the serial loop. Crop reuses the
// existing process-wide PDF page budget (pdf.SetPageConcurrency, resolved from
// CLI > env > config), so there is one source of truth for PDF concurrency.
func cropConcurrency() int {
	if n := deepdocpdf.PageConcurrency(); n > 0 {
		return n
	}
	return 1
}

// cropImageChunks crops image/table chunks and renders text previews (for
// text chunks that carry PDF positions, mirroring
// restore_pdf_text_previews). Each spanned page is rendered at most once and
// cached; the cache is shared across chunks so two chunks on the same page
// reuse one render.
//
// Concurrency: the per-chunk crop + PNG-encode (the dominant CPU cost,
// CropSectionImage -> image/png) is dispatched to the process-wide crop worker
// pool. The pdfium CGO render is serialized by pdfsync.Mu inside the engine, so
// concurrent renders are safe — only the Go-side encode runs in parallel.
func cropImageChunks(ctx context.Context, engine deepdoctype.PDFEngine, chunks []schema.ChunkDoc) []schema.ChunkDoc {
	if engine == nil {
		return chunks
	}

	// cache bounds peak memory (reference counting + LRU, see util.PageCache)
	// so a thousands-of-pages PDF no longer spills every rendered page into
	// RAM. This replaces the serial code's sliding-window eviction, which
	// relied on in-order processing and is unsafe under fan-out. render is
	// called outside the lock; the warning on failure is logged here so the
	// cache stays render-agnostic and unit-testable.
	cache := util.NewPageCache(0)
	render := func(pn int) (image.Image, bool) {
		img, rerr := deepdocpdf.RenderPageToImage(engine, pn)
		if rerr != nil || img == nil {
			common.Warn("cropImageChunks: render failed, skipping page",
				zap.Int("page", pn), zap.Error(rerr))
			return nil, false
		}
		return img, true
	}

	out := make([]schema.ChunkDoc, len(chunks))
	var candidateIndices []int
	for i := range chunks {
		ck := chunks[i]
		out[i] = ck
		if !needsCrop(ck) {
			continue
		}
		// Empty media without a caption, description or context cannot be retrieved.
		if isMediaChunk(ck) && canonicalChunkText(ck) == "" {
			continue
		}
		candidateIndices = append(candidateIndices, i)
	}
	if len(candidateIndices) == 0 {
		return out
	}

	total := int64(len(candidateIndices))
	// Establish the crop unit up front so the progress snapshot has an Active
	// position while the (potentially slow) render/upload loop runs. One counter
	// drives both the fraction and detail channels; a cancelled run reports none.
	var cropCounter *progress.Counter
	if ctx.Err() == nil {
		cropCounter = progress.NewCounter(ctx, progress.UnitImageCrop, uint32(total), progress.Window{Span: 1})
	}
	var settled atomic.Int64
	pool := cropWorkerPool()
	futs := make([]utility.WorkerPoolFuture[cropJob, struct{}], 0, len(candidateIndices))
	for _, idx := range candidateIndices {
		if ctx.Err() != nil {
			break
		}
		chunkIdx := idx
		fut, err := pool.Submit(ctx, func(jobCtx context.Context) {
			if jobCtx.Err() != nil {
				return
			}
			defer func() {
				if jobCtx.Err() == nil {
					done := settled.Add(1)
					if cropCounter != nil {
						cropCounter.Report(uint32(done), uint32(total))
					}
				}
			}()

			ck := out[chunkIdx]
			chunkType := cropChunkType(ck)
			var matrix [][]any
			if chunkType == "text" {
				matrix = mergePositionMatrix(ck.PDFPositions, ck.Positions)
			} else {
				raw := cropPositionMatrix(ck)
				matrix, _ = decodePositionRows(raw)
			}
			if len(matrix) == 0 {
				return
			}
			positions := util.LimitCropPositions(util.PositionsFromMatrix(matrix), util.MaxPreviewPages)
			if len(positions) == 0 {
				return
			}

			var img string
			if raster, err := deepdocpdf.CropLargePage(engine, positions, chunkType == "text"); err != nil {
				common.WarnCtx(ctx, "PDF preview crop failed", zap.Int("chunk", chunkIdx), zap.Error(err))
				return
			} else if raster != nil {
				data, err := util.EncodePNG(raster)
				if err != nil {
					return
				}
				img = base64.StdEncoding.EncodeToString(data)
			} else {
				img = cropChunkPreview(cache, render, chunkType, positions)
			}
			if img == "" {
				return
			}
			out[chunkIdx].Image = "data:image/png;base64," + img

			// Stream the freshly cropped preview to object storage and drop
			// the in-memory base64 immediately, instead of carrying every
			// chunk's image until the later batch upload pass
			// (imageUploadDecorator). The batch pass is idempotent: it skips
			// any chunk whose img_id is already set, so an upload that fails
			// here simply falls through to that retry path.
			if kbID, docID := resolveImageUploadContext(jobCtx, nil); kbID != "" {
				if rawBytes, derr := base64.StdEncoding.DecodeString(img); derr == nil {
					// Key the streamed upload under the chunk's canonical id,
					// so the MinIO object is stored under exactly the key the
					// decorator (imageUploadDecorator) later exposes as
					// ck["id"] and the persist/retrieval path looks it up by.
					// Preserve a pre-stamped position-only media id; otherwise
					// derive it from canonical text (folded media context and
					// stripped position tags), matching the decorator's text.
					chunkID := canonicalChunkID(docID, out[chunkIdx])
					if imgID, uerr := uploadOneImage(jobCtx, ChunkImageUploader, kbID, chunkID, rawBytes); uerr == nil {
						out[chunkIdx].ImgID = imgID
						out[chunkIdx].Image = ""
						out[chunkIdx].ID = chunkID
					} else {
						// Note: the document text is intentionally NOT logged
						// here (CWE-532). The upload is retried at the persist
						// stage, so the error is enough to diagnose.
						common.Warn("cropImageChunks: preview upload failed; will retry at persist stage",
							zap.Error(uerr))
					}
				}
			}
		})
		if err != nil {
			break
		}
		futs = append(futs, fut)
	}
	for _, fut := range futs {
		// Wait with a non-canceled context: a canceled job is skipped by the
		// pool, but an already-running job must finish before out is returned.
		res, _ := fut.Wait(context.Background())
		if res.Err != nil && ctx.Err() == nil {
			common.Warn("cropImageChunks: crop worker failed", zap.Error(res.Err))
		}
	}
	if ctx.Err() == nil {
		agentruntime.ReportComponentFraction(ctx, 1.0)
	}
	return out
}

// cropChunkPreview crops the preview of one chunk from the pages its positions
// span and returns it PNG-encoded in base64, or "" when no page resolved.
// The pages are released when cropping ends, even if it panics: the crop pool
// recovers the panic, and a page left referenced would stay pinned in cache.
func cropChunkPreview(cache *util.PageCache, render func(int) (image.Image, bool), chunkType string, positions []deepdoctype.Position) string {
	pages := make(map[int]image.Image, len(positions))
	defer func() {
		for pn := range pages {
			cache.Release(pn)
		}
	}()
	for _, pos := range positions {
		for _, pn := range pos.PageNumbers {
			if _, ok := pages[pn]; ok {
				continue
			}
			if img, ok := cache.Acquire(render, pn); ok {
				pages[pn] = img
			}
		}
	}
	// Proceed whenever at least one spanned page resolved to an image —
	// freshly rendered or served from the page cache.
	if len(pages) == 0 {
		return ""
	}
	if chunkType == "text" {
		return util.CropTextSectionPositions(positions, pages, deepdoctype.DlaScale)
	}
	// Media previews are clean position-only crops ( cropout): no 120pt
	// context bands, no edge dimming. The text path above is the only one that
	// keeps context.
	return util.CropMediaSectionPositions(positions, pages, deepdoctype.DlaScale)
}

// needsCrop reports whether a chunk should be cropped to a page-region
// preview from its PDF positions. Image/table chunks get their media region
// cropped; text chunks with positions get a rendered preview of the text
// region ( restore_pdf_text_previews). Cached or explicitly omitted
// figures never trigger an additional crop.
//
// The content type on doc_type_kwd alone decides the crop kind. Headings are
// text chunks and get the same text preview as any other body text, matching
// the historical behavior.
func needsCrop(ck schema.ChunkDoc) bool {
	if ck.Image != "" || ck.ImgID != "" {
		return false
	}
	switch cropChunkType(ck) {
	case "image":
		return ck.MediaRef == nil && string(ck.Extra["media_omitted"]) != "true" && hasCropRegion(ck)
	case "table", "text":
		return hasCropRegion(ck)
	default:
		return false
	}
}

// cropPositionMatrix selects _pdf_positions when it contains a positive-area
// box, otherwise positions. Inspect every row so a page-only first row does
// not hide a crop region in a later row. Return nil if neither has a region.
func cropPositionMatrix(ck schema.ChunkDoc) json.RawMessage {
	for _, raw := range []json.RawMessage{ck.PDFPositions, ck.Positions} {
		for _, row := range parser.PDFPositionRowsFromJSON(raw) {
			if row[2] > row[1] && row[4] > row[3] {
				return raw
			}
		}
	}
	return nil
}

// hasCropRegion reports whether the chunk carries a position with a
// positive-area box. A page-only position (page number, no geometry) carries
// page identity for the indexer but no region, so it must not trigger a crop.
func hasCropRegion(ck schema.ChunkDoc) bool {
	return len(cropPositionMatrix(ck)) > 0
}

// cropChunkType returns the content type that selects the crop. Callers must
// pass normalized chunks: General/Token clear structural layout before
// cropping, so passing raw parser items would lose their block-kind
// distinction here.
func cropChunkType(ck schema.ChunkDoc) string {
	return itemDocType(ck)
}

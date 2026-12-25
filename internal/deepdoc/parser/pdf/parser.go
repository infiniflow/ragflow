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

package pdf

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"sort"
	"strings"

	"go.uber.org/zap"

	"ragflow/internal/common"
	lyt "ragflow/internal/deepdoc/parser/pdf/layout"
	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	util "ragflow/internal/deepdoc/parser/pdf/util"
	doctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/utility"
)

// Parser is the core PDF text/layout extraction pipeline.
// Stateless after construction — safe to reuse across documents.
type Parser struct {
	Config pdf.ParserConfig
}

// pageResult is the per-page worker artifact. It is an alias of the wire
// result so the operator path and the page-service path feed the same document
// assembly routine — no conversion layer and no duplicate structure.
//
// Two signal levels govern page results (see doctype.PageParseResult):
// Err (plus Cancelled) is an explicit page failure or cancellation; Warnings
// with empty Err is a recoverable degradation such as a render or transport
// fallback. Worker-pool orchestration bugs still panic immediately.
type pageResult = doctype.PageParseResult

// errString renders an error into the serializable Err field; nil -> "".
func errString(e error) string {
	if e == nil {
		return ""
	}
	return e.Error()
}

// New creates a new Parser with the given config.
func NewParser(cfg pdf.ParserConfig) *Parser {
	return &Parser{Config: cfg}
}

// ── Public API ─────────────────────────────────────────────────────────────

// ── ParseRaw helper functions ───────────────────────────────────────────────

func documentPages(pageCount int) []int {
	pages := make([]int, pageCount)
	for pg := range pages {
		pages[pg] = pg
	}
	return pages
}

// resolvePagesToProcess converts the 1-indexed inclusive Config.Pages ranges
// into a sorted, de-duplicated slice of 0-indexed page numbers clamped to
// [0, pageCount-1]. Empty/nil ranges fall back to all pages (the historical
// behavior), so callers that leave Pages unset are unaffected.
func resolvePagesToProcess(ranges [][]int, pageCount int) []int {
	if len(ranges) == 0 {
		return documentPages(pageCount)
	}
	seen := make(map[int]struct{}, pageCount)
	out := make([]int, 0, pageCount)
	for _, r := range ranges {
		if len(r) != 2 {
			continue
		}
		from0 := r[0] - 1
		to0 := r[1] - 1
		if from0 < 0 {
			from0 = 0
		}
		if from0 > pageCount-1 {
			continue
		}
		if to0 > pageCount-1 {
			to0 = pageCount - 1
		}
		if to0 < from0 {
			continue
		}
		for pg := from0; pg <= to0; pg++ {
			if _, dup := seen[pg]; dup {
				continue
			}
			seen[pg] = struct{}{}
			out = append(out, pg)
		}
	}
	sort.Ints(out)
	return out
}

// extractOutlines extracts the PDF outlines, returning nil on error.
func (p *Parser) extractOutlines(engine pdf.PDFEngine) []pdf.Outline {
	outlines, outlineErr := engine.Outlines()
	if outlineErr != nil {
		common.Warn("deepdoc pdf parse: extract outlines failed; continuing without them",
			zap.Error(outlineErr))
		outlines = nil
	}
	return outlines
}

// ── Page worker pool ─────────────────────────────────────────────────────────

func (p *Parser) processPageBoxes(ctx context.Context, pageImg image.Image, chars []pdf.TextChar, pg int,
	renderErr error, isScanNoise bool, docAnalyzer pdf.DocAnalyzer, zoom float64,
) ([]pdf.TextBox, []pdf.TextChar, bool) {
	var ocrBoxes []pdf.TextBox
	ocrUsed := false

	if renderErr == nil && pageImg != nil {
		hasCleanChars := len(chars) > 0 && !isScanNoise && !util.IsGarbledPage(chars)
		if hasCleanChars {
			ocrBoxes = p.ocrMergeChars(ctx, pageImg, chars, docAnalyzer, pg, zoom)
			ocrUsed = ocrBoxes != nil
		} else {
			label := "scan page"
			if len(chars) > 0 && !isScanNoise {
				label = "garbled page"
			}
			ocrBoxes = p.ocrDetectAndRecognize(ctx, pageImg, docAnalyzer, pg, label, zoom)
			ocrUsed = ocrBoxes != nil
			if ocrUsed {
				// Synthetic OCR chars feed downstream median calculations.
				for j := range ocrBoxes {
					for _, r := range ocrBoxes[j].Text {
						chars = append(chars, pdf.TextChar{Text: string(r), PageNumber: pg})
						break
					}
				}
			} else if len(chars) > 0 {
				// Detect failed but chars exist: try the merge path.
				ocrBoxes = p.ocrMergeChars(ctx, pageImg, chars, docAnalyzer, pg, zoom)
				ocrUsed = ocrBoxes != nil
			}
		}
	}

	if !ocrUsed && len(chars) > 0 {
		if ocrBoxes == nil {
			ocrBoxes = lyt.CharsToBoxes(chars, pg, p.Config.SortByTop)
		}
	}

	// Mark OCR-derived boxes so OCR-only post-processing (layout.Dedup*)
	// can scope itself to them and never de-duplicate char-path content.
	if ocrUsed {
		for i := range ocrBoxes {
			ocrBoxes[i].IsOCR = true
		}
	}

	return ocrBoxes, chars, ocrUsed
}

// ── Internal pipeline steps ────────────────────────────────────────────────

// runAssembly merges per-page worker artifacts into the final document-wide
// state. Document-wide layout, table merge/replace, cross-page figures, and
// metrics aggregation happen here so page workers never mutate shared state.
// pageResults are expected to be sorted by page number.
func (p *Parser) assembleDocument(ctx context.Context, pages []int, pageResults []*pageResult, outlines []pdf.Outline, totalPages int) (*pdf.ParseResult, error) {
	result := &pdf.ParseResult{
		PageHeight: make(map[int]float64),
		PageWidth:  make(map[int]float64),
		Outlines:   outlines,
	}

	var boxes []pdf.TextBox
	pageChars := make(map[int][]pdf.TextChar)
	medianHeights := make(map[int]float64, len(pageResults))
	medianWidths := make(map[int]float64, len(pageResults))
	pageEnglish := make(map[int]bool, len(pageResults))

	for _, r := range pageResults {
		if r == nil {
			continue
		}
		if r.Err != "" && !r.Cancelled {
			common.Warn("deepdoc pdf parse: page worker failed",
				zap.Int("page", r.PageNumber), zap.String("err", r.Err))
		}
		// Store per-page PDF-point dimensions for buildLayout.
		if r.PageHeight > 0 {
			result.PageHeight[r.PageNumber] = r.PageHeight
		}
		if r.PageWidth > 0 {
			result.PageWidth[r.PageNumber] = r.PageWidth
		}
		// Worker Boxes already carry DLA/TSR annotations (worker-local
		// write-back happened inside processPage). Concatenate in page
		// order to rebuild the document-wide boxes slice.
		boxes = append(boxes, r.Boxes...)
		pageChars[r.PageNumber] = r.Chars
		medianHeights[r.PageNumber] = r.MedianH
		medianWidths[r.PageNumber] = r.MedianW
		pageEnglish[r.PageNumber] = r.IsEnglish
		if r.OCRUsed {
			medianHeights[r.PageNumber] = util.MedianCharHeight(r.Chars)
			medianWidths[r.PageNumber] = util.MedianCharWidth(r.Chars)
			pageEnglish[r.PageNumber] = util.DetectEnglishPage(r.Chars, nil)
		}
		// Tables and DLARegions are accumulated across pages in order.
		if len(r.Tables) > 0 {
			result.Tables = append(result.Tables, r.Tables...)
		}
		if len(r.DLARegions) > 0 {
			result.DLARegions = append(result.DLARegions, r.DLARegions...)
		}
	}

	if len(boxes) == 0 {
		return result, nil
	}

	// A TOC is a document prefix, so the box-shape signal is only meaningful
	// when this parse begins in the document's front matter. Pass the first
	// parsed page (0-based) so RemoveTOCBoxes can decide; -1 when nothing was
	// parsed.
	firstParsedPage := -1
	if len(pages) > 0 {
		firstParsedPage = pages[0]
	}
	if err := p.buildLayout(ctx, result, boxes, pageChars,
		medianHeights, medianWidths, pageEnglish, firstParsedPage, totalPages); err != nil {
		return nil, fmt.Errorf("buildLayout: %w", err)
	}
	return result, nil
}

// buildLayout consumes the assembled boxes + page-level artifacts and runs
// the global layout/table/figure pipeline. It is the only step that runs
// AssignColumn, TextMerge, FinalReadingOrderMerge, NaiveVerticalMerge, table
// merge, figure consolidation, BoxesToSections, and caption merge.
//
// firstParsedPage is the first 0-based page of the parsed subset, or -1 when
// unknown; RemoveTOCBoxes uses it to gate the TOC box-shape signal (see that
// function's doc comment).
// totalPages is the document's full page count, forwarded to
// RemoveHeaderFooterBoxes and RemoveTOCBoxes so their document-level judgments
// are not derived from the parsed page subset (see those functions' doc
// comments).
func (p *Parser) buildLayout(ctx context.Context,
	result *pdf.ParseResult,
	boxes []pdf.TextBox, pageChars map[int][]pdf.TextChar,
	medianHeights, medianWidths map[int]float64,
	pageEnglish map[int]bool,
	firstParsedPage int,
	totalPages int,
) error {
	result.Metrics.BoxesInitial = len(boxes)

	// Assign columns BEFORE dedup so DedupSubstringOverlaps can tell a real
	// OCR double-detection fragment (same column as its container) apart from
	// an independent short line in a DIFFERENT column whose text merely
	// happens to be a substring of a wide cross-gutter OCR box. Without the
	// column tag, double-column pages (e.g. 1例3个月) lose left-column lines
	// to the substring collapse. AssignColumn only reads box geometry, so it
	// is safe before any text merge.
	boxes = lyt.AssignColumn(boxes)

	// Collapse OCR duplicates BEFORE any merge step: overlapping same-text /
	// substring boxes must be dropped while still independent, otherwise
	// TextMerge/NaiveVerticalMerge concatenate them into duplicated text. The
	// same-column guard above keeps cross-column lines intact.
	boxes = lyt.DedupIdenticalText(boxes)
	boxes = lyt.DedupSubstringOverlaps(boxes)

	// Drop single-character ASCII boxes that repeat verbatim many times on
	// the SAME page — these are rotated watermark glyphs from templated PDFs.
	// Post-process placement ensures the same filter covers both the char-path
	// (passed through CharsToBoxes) and the OCR-merge path (passed through
	// ocrMergeChars); a layout-stage filter would only catch the former.
	boxes = lyt.FilterWatermarkBoxes(boxes)

	// Page-level content removal on intact box geometry. These MUST run before
	// TextMerge: RemoveTOCBoxes relies on leader-dot boxes (which TextMerge
	// folds into adjacent text) and RemoveHeaderFooterBoxes relies on header
	// boxes that TextMerge would otherwise merge into the first body section.
	//
	// Header/footer removal runs FIRST because its evidence is cross-page: it
	// counts how many of the document's pages carry the same margin text, while
	// TOC removal deletes whole pages. Running the TOC pass first would take
	// that margin text off the pages it deletes, dropping the count below the
	// half-the-pages bar, so a document with both options on would keep a
	// running header that either option removes on its own.
	//
	// The TOC pass is nearly indifferent to the order. It decides on page shapes
	// and absolute bookmark numbers, and the only boxes header/footer removal
	// takes from a TOC page are margin boxes, which never carried an entry
	// marker. They do count towards tocMinShortBoxes, so a TOC page sitting
	// exactly on that threshold can fall below it and be kept — a missed TOC
	// page, which is the direction this detector errs in regardless.
	//
	// firstParsedPage gates the TOC box-shape signal: a TOC is a document
	// prefix, so a parse restricted to a later page range must not read its own
	// first page as one (RemoveTOCBoxes allows it only inside the front-matter
	// window). The outline signal uses absolute page numbers and needs no gate.
	boxesBefore := len(boxes)
	if p.Config.RemoveHeaderFooter {
		boxes = lyt.RemoveHeaderFooterBoxes(boxes, result.PageHeight, totalPages)
		result.Metrics.BoxesHeaderFooterRemoved = boxesBefore - len(boxes)
		boxesBefore = len(boxes)
	}
	if p.Config.RemoveTOC {
		boxes = lyt.RemoveTOCBoxes(boxes, lyt.TOCPageRangeFromOutlines(result.Outlines), firstParsedPage, totalPages)
		result.Metrics.BoxesTOCRemoved = boxesBefore - len(boxes)
	}

	boxes = lyt.TextMerge(boxes, medianHeights)
	result.Metrics.BoxesTextMerge = len(boxes)

	// Preserve column-major content order while NaiveVerticalMerge promotes a
	// page-leading title isolated in its own column.
	boxes = lyt.FinalReadingOrderMerge(boxes)

	// Rejoin words a PDF split across a line break with a hyphen. Must run
	// after FinalReadingOrderMerge (consecutive lines are adjacent, same
	// column) and before NaiveVerticalMerge (which would otherwise glue the
	// halves with a space). See layout.Dehyphenate.
	boxes = lyt.Dehyphenate(boxes)

	boxes = lyt.NaiveVerticalMerge(boxes, medianHeights, medianWidths, pageEnglish)
	result.Metrics.BoxesVertMerge = len(boxes)
	if err := ctx.Err(); err != nil {
		return err
	}

	if len(result.Tables) > 0 {
		result.Tables = tbl.MergeTablesAcrossPages(result.Tables, medianHeights, result.PageHeight, boxes)
	}

	boxes = tbl.ExtractTableAndReplace(boxes, result.Tables)
	result.Metrics.TablesCount = len(result.Tables)
	boxes = tbl.ConsolidateFigures(boxes)

	// PageHeight is already in PDF-point space — computed in processPage.
	result.Sections = lyt.BoxesToSections(boxes, result.PageHeight)
	result.Metrics.BoxesFinal = len(result.Sections)
	result.Sections = tbl.MergeCaptions(result.Sections)
	result.Sections = lyt.JoinPageContinuations(result.Sections)
	return nil
}

func (p *Parser) ParsePageFromRender(ctx context.Context, pageImg image.Image, chars []pdf.TextChar, pageNumber int, zoom float64, docAnalyzer pdf.DocAnalyzer, features []doctype.PageFeature, boxes []pdf.TextBox) pdf.PageParseResult {
	ctx = context.WithValue(ctx, pageNumCtxKey, pageNumber)
	res := pageResultFromChars(pageNumber, chars)
	if pageImg != nil && zoom > 0 {
		res.PageHeight = float64(pageImg.Bounds().Dy()) / zoom
		res.PageWidth = float64(pageImg.Bounds().Dx()) / zoom
	}

	if err := ctx.Err(); err != nil {
		res.Err = err.Error()
		return res
	}
	issue := &pageIssue{}
	ctx = doctype.WithPageIssue(ctx, issue)
	if docAnalyzer == nil || !docAnalyzer.Health() {
		res.Err = "deepdoc: analyzer unavailable"
		return res
	}
	if pageImg == nil {
		res.Err = "deepdoc: nil page image"
		return res
	}

	// Single source of truth for the explicit-features contract.
	if err := doctype.ValidatePageRequest(features, len(boxes) > 0, false); err != nil {
		res.Err = err.Error()
		return res
	}
	runOCR, runLayout := false, false
	for _, f := range features {
		switch f {
		case doctype.PageFeatureOCR:
			runOCR = true
		case doctype.PageFeatureLayout:
			runLayout = true
		}
	}

	// OCR/box assembly: for a digital page, match embedded chars into boxes;
	// for a scan/garbled page, run OCR det+rec. Both emit PDF-point boxes.
	// updatedChars carries OCR-synthesised glyphs when OCR was used. It must be
	// written back so the ragflow-side assembleDocument can recompute median
	// height/width from the same chars the in-process path uses — otherwise an
	// OCR page falls back to a constant median and a false English flag.
	ocrBoxes := boxes
	if runOCR {
		var updatedChars []pdf.TextChar
		var ocrUsed bool
		ocrBoxes, updatedChars, ocrUsed = p.processPageBoxes(ctx, pageImg, chars, pageNumber, nil, res.IsScanNoise, docAnalyzer, zoom)
		res.OCRUsed = ocrUsed
		res.Chars = updatedChars
		res.Boxes = ocrBoxes
	}

	// DLA + table enrichment writes R/C/SP annotations back into ocrBoxes and
	// returns the annotated boxes plus assembled tables and DLA regions.
	if runLayout {
		annotated, tables, dlaRegions := p.enrichOnePageWithDeepDoc(
			ctx, pageImg, ocrBoxes, pageNumber, nil, docAnalyzer, zoom)
		res.Boxes = annotated
		res.Tables = tables
		res.DLARegions = dlaRegions
	}
	if issue.err != nil {
		res.Warnings = append(res.Warnings, issue.err.Error())
	}
	return res
}

// PageParser is the narrow surface the ragflow side needs from a page-level
// Deep Doc Parser service. Both the in-process LocalPageParser and the HTTP
// client satisfy it; PDF's own package defines it so the parser does not depend
// on any concrete implementation. It carries image.Image (not a base64 payload)
// so the pipeline never pays for an encode that only the remote transport needs.
type PageParser interface {
	ParsePage(ctx context.Context, in doctype.PageInput) (doctype.PageParseResult, error)
}

// ApplyRegion shifts a tile-local page result into whole-page coordinates when
// the input carries a Region. Both the local parser implementation and the HTTP
// handler call it so the two paths share one scale contract.
func ApplyRegion(res *doctype.PageParseResult, region *doctype.Region, zoom float64) {
	if region == nil {
		return
	}
	scale := zoom
	if scale <= 0 {
		scale = 1
	}
	res.Offset(region.OffsetX, region.OffsetY, scale)
}

// pageResultFromChars builds the char-derived page stats shared by all page
// paths. Median helpers fall back to constants in util on empty chars.
func pageResultFromChars(pg int, chars []pdf.TextChar) pageResult {
	return pageResult{
		PageNumber:  pg,
		MedianH:     util.MedianCharHeight(chars),
		MedianW:     util.MedianCharWidth(chars),
		IsEnglish:   util.DetectEnglishPage(chars, nil),
		IsScanNoise: util.IsScanNoise(util.FullTextFromChars(map[int][]pdf.TextChar{pg: chars})),
	}
}

// setPageSize records PDF-point page dimensions from the winning render.
func setPageSize(r *pageResult, img image.Image, zoom float64) {
	if img != nil && zoom > 0 {
		r.PageHeight = float64(img.Bounds().Dy()) / zoom
		r.PageWidth = float64(img.Bounds().Dx()) / zoom
	}
}

// mergePageResult folds page-service artifacts into page-local stats and size
// without overwriting either. Err/Cancelled are only set when reported so an
// explicit failure is never cleared. It is a function because pageResult is a
// type alias and Go does not allow methods on non-local alias types.
func mergePageResult(r *pageResult, pr doctype.PageParseResult) {
	r.Boxes = pr.Boxes
	r.Tables = pr.Tables
	r.DLARegions = pr.DLARegions
	r.OCRUsed = pr.OCRUsed
	r.Chars = pr.Chars
	if pr.Err != "" {
		r.Err = pr.Err
	}
	if pr.Cancelled {
		r.Cancelled = true
	}
	r.Warnings = append(r.Warnings, pr.Warnings...)
}

// parsePageViaParser renders one page and runs it through the PageParser,
// including the per-page zoom retry. It is the worker body for the shared page
// pool. A single pageResult is used on every branch so char-derived stats are
// never lost: Err (plus Cancelled) reports explicit failure or cancellation,
// while recoverable render/transport fallbacks are recorded in Warnings with
// empty Err (see doctype.PageParseResult).
func (p *Parser) parsePageViaParser(ctx context.Context, engine pdf.PDFEngine, pg int, zoom float64, pageParser PageParser) pageResult {
	if err := ctx.Err(); err != nil {
		return pageResult{PageNumber: pg, Err: err.Error(), Cancelled: errors.Is(err, context.Canceled)}
	}
	// Oversized pages are split into tiles, each parsed through the page
	// service with its whole-page Region. The server returns whole-page
	// coordinates, so results concatenate without field-level fixes.
	if w, h, large := oversized(engine, pg); large {
		return p.parseOversizedViaParser(ctx, engine, pg, zoom, pageParser, w, h)
	}
	chars, _ := engine.ExtractChars(pg)
	res := pageResultFromChars(pg, chars)

	img, rerr := engine.RenderPageImage(pg, zoom*72)
	if rerr != nil || img == nil {
		res.Cancelled = errors.Is(rerr, context.Canceled)
		if rerr != nil && (errors.Is(rerr, context.Canceled) || ctx.Err() != nil) {
			res.Err = rerr.Error()
			return res
		}
		reason := errString(rerr)
		if reason == "" {
			reason = "nil page image"
		}
		res.Warnings = append(res.Warnings, reason)
		if len(chars) > 0 && !res.IsScanNoise && !util.IsGarbledPage(chars) {
			res.Boxes = lyt.CharsToBoxes(chars, pg, p.Config.SortByTop)
			res.Chars = chars
		}
		return res
	}

	in := doctype.PageInput{PageNumber: pg, Image: img, Zoom: zoom, TextLayer: chars,
		Features: []doctype.PageFeature{doctype.PageFeatureOCR, doctype.PageFeatureLayout}}
	pr, perr := pageParser.ParsePage(ctx, in)
	if perr != nil {
		if errors.Is(perr, context.Canceled) || ctx.Err() != nil {
			res.Err = perr.Error()
			res.Cancelled = true
		} else {
			res.Warnings = append(res.Warnings, perr.Error())
		}
		res.Warnings = append(res.Warnings, pr.Warnings...)
		return res
	}
	// Per-page zoom retry at parity with the in-process path: if the page
	// produced no boxes at the default DLA zoom and Config.Zoom>=1, re-render
	// at min(Zoom*DlaScale, 9)*72 DPI and re-run the page parser. Skip retry
	// when a degradation warning was already produced (e.g. transport failure).
	winningImg, winningZoom := img, zoom
	if len(pr.Boxes) == 0 && pr.Err == "" && len(pr.Warnings) == 0 && p.Config.Zoom >= 1.0 {
		const maxRetryZoom = 9.0
		retryZoom := math.Min(p.Config.Zoom*pdf.DlaScale, maxRetryZoom)
		var retryImg image.Image
		var retryErr error
		if zoom > 0 {
			b := img.Bounds()
			factor := retryZoom / zoom
			if fitsInference(math.Ceil((float64(b.Dx())+.5)*factor), math.Ceil((float64(b.Dy())+.5)*factor)) {
				retryImg, retryErr = engine.RenderPageImage(pg, retryZoom*72)
			}
		}
		if retryErr == nil && retryImg != nil {
			winningImg, winningZoom = retryImg, retryZoom
			retryIn := doctype.PageInput{PageNumber: pg, Image: retryImg, Zoom: retryZoom, TextLayer: chars,
				Features: []doctype.PageFeature{doctype.PageFeatureOCR, doctype.PageFeatureLayout}}
			retried, rperr := pageParser.ParsePage(ctx, retryIn)
			if rperr != nil {
				if errors.Is(rperr, context.Canceled) || ctx.Err() != nil {
					res.Err = rperr.Error()
					res.Cancelled = true
				} else {
					res.Warnings = append(res.Warnings, rperr.Error())
				}
				res.Warnings = append(res.Warnings, retried.Warnings...)
				return res
			}
			pr = retried
		}
	}
	setPageSize(&res, winningImg, winningZoom)
	mergePageResult(&res, pr)
	return res
}

// parseOversizedViaParser handles an oversized page the way the in-process
// path does (saas oversize.go:87-143): a clean digital page emits native
// CharsToBoxes and skips tiling; a scanned page tiles at high resolution for
// text only. Both then run a single low-resolution whole-page overview that
// owns DLA/TSR and writes layout annotations back onto the text boxes.
// Median/chars/English are computed once here from the whole page and are
// never overwritten by sub-call results.
func (p *Parser) parseOversizedViaParser(ctx context.Context, engine pdf.PDFEngine, pg int, zoom float64, pageParser PageParser, w, h float64) pageResult {
	chars, _ := engine.ExtractChars(pg)
	res := pageResultFromChars(pg, chars)
	res.PageWidth, res.PageHeight = w, h
	res.Chars = chars

	overviewZoom := 4096 / math.Max(w, h)
	issue := &pageIssue{}
	ctx = doctype.WithPageIssue(ctx, issue)
	digital := len(chars) > 0 && !res.IsScanNoise && !util.IsGarbledPage(chars)
	if digital {
		res.Boxes = lyt.CharsToBoxes(chars, pg, p.Config.SortByTop)
	} else if p.parseOversizedTiles(ctx, engine, pg, pageParser, w, h, &res, issue) {
		return res
	}

	p.applyOversizedOverview(ctx, engine, pg, overviewZoom, pageParser, &res, issue)
	if issue.err != nil {
		res.Warnings = append(res.Warnings, issue.err.Error())
	}
	return res
}

// parseOversizedTiles runs OCR on page windows for a non-digital oversized page.
// It returns true when the caller must return res immediately (cancellation or tile setup refusal).
func (p *Parser) parseOversizedTiles(ctx context.Context, engine pdf.PDFEngine, pg int, pageParser PageParser, w, h float64, res *pageResult, issue *pageIssue) bool {
	tiles, err := pageWindows(int(math.Round(w*pdf.DlaScale)), int(math.Round(h*pdf.DlaScale)))
	if err != nil {
		res.Warnings = append(res.Warnings, err.Error())
		return true
	}
	renderer, ok := engine.(regionRenderer)
	if !ok {
		res.Warnings = append(res.Warnings, fmt.Sprintf("oversized page %d: no region renderer", pg+1))
		return true
	}
	for _, tile := range tiles {
		if err := ctx.Err(); err != nil {
			res.Err = errString(err)
			res.Cancelled = errors.Is(err, context.Canceled)
			return true
		}
		im, rerr := renderer.RenderRegion(pg, pdf.DlaDPI, tile.clip)
		if rerr != nil {
			doctype.RecordPageIssue(ctx, fmt.Errorf("render %v: %w", tile.clip, rerr))
			continue
		}
		region := &doctype.Region{
			OffsetX: float64(tile.clip.Min.X) / pdf.DlaScale,
			OffsetY: float64(tile.clip.Min.Y) / pdf.DlaScale,
		}
		// Tiles run OCR only: no DLA/TSR, so their boxes carry no LayoutType
		// and the overview can annotate them; tables/dla come from overview.
		pr, perr := pageParser.ParsePage(ctx, doctype.PageInput{
			PageNumber: pg, Image: im, Zoom: pdf.DlaScale, Region: region,
			Features: []doctype.PageFeature{doctype.PageFeatureOCR},
		})
		if perr != nil {
			// pr is a zero-value result on transport error; perr is the only signal.
			res.Warnings = append(res.Warnings, fmt.Sprintf("tile %v: %v", tile.clip, perr))
			continue
		}
		if pr.Err != "" {
			res.Warnings = append(res.Warnings, fmt.Sprintf("tile %v: %s", tile.clip, pr.Err))
		}
		res.Warnings = append(res.Warnings, pr.Warnings...)
		for _, b := range pr.Boxes {
			if !tileOwnsBox(b, tile) {
				continue
			}
			res.Boxes = append(res.Boxes, b)
		}
		if pr.OCRUsed {
			res.OCRUsed = true
		}
	}
	return false
}

// applyOversizedOverview runs one low-resolution whole-page layout pass. Only a
// successful overview owns boxes/tables/dla; an overview failure keeps text
// already collected from tiles or the embedded text layer and records warnings.
func (p *Parser) applyOversizedOverview(ctx context.Context, engine pdf.PDFEngine, pg int, overviewZoom float64, pageParser PageParser, res *pageResult, issue *pageIssue) {
	overviewImg, oerr := engine.RenderPageImage(pg, overviewZoom*72)
	if oerr != nil {
		doctype.RecordPageIssue(ctx, oerr)
		return
	}
	if overviewImg == nil {
		return
	}
	pr, perr := pageParser.ParsePage(ctx, doctype.PageInput{
		PageNumber: pg, Image: overviewImg, Zoom: overviewZoom,
		Features: []doctype.PageFeature{doctype.PageFeatureLayout},
		Boxes:    res.Boxes,
	})
	if perr != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("overview: %v", perr))
		return
	}
	if pr.Err != "" {
		res.Warnings = append(res.Warnings, "overview: "+pr.Err)
	}
	res.Warnings = append(res.Warnings, pr.Warnings...)
	if pr.Err == "" {
		res.Boxes = pr.Boxes
		res.Tables = pr.Tables
		res.DLARegions = pr.DLARegions
	}
}

// ParseWithPageClient parses a PDF by shipping each rendered page to a page-
// level Deep Doc Parser service instead of running DLA/OCR/TSR locally. ragflow
// still opens the PDF, renders pages and extracts the text layer; the service
// returns assembled boxes/tables. The resulting per-page artifacts are the very
// same type as the in-process path's pageResult, so assembleDocument/buildLayout
// are reused unchanged. On success the engine is carried on the result for the
// serialization step to release; on a page-level failure the assembled partial
// result is returned without the engine, and ParsePageService closes the engine
// on its own error path.
func (p *Parser) ParseWithPageClient(ctx context.Context, engine pdf.PDFEngine, pageParser PageParser) (*pdf.ParseResult, error) {
	pageCount, err := engine.PageCount()
	if err != nil {
		return nil, fmt.Errorf("page count: %w", err)
	}
	outlines := p.extractOutlines(engine)
	result := &pdf.ParseResult{
		PageHeight: make(map[int]float64),
		PageWidth:  make(map[int]float64),
		Outlines:   outlines,
	}
	if pageCount == 0 {
		return result, nil
	}
	if pageParser == nil {
		return nil, errors.New("pdf: page parser unavailable")
	}

	pages := resolvePagesToProcess(p.Config.Pages, pageCount)
	progress := &pageProgress{total: len(pages), onDone: p.Config.OnPageDone}
	zoom := pdf.DlaScale

	type taskResult = utility.WorkerPoolResult[pageTask, pageResult]
	resultCh := make(chan taskResult, len(pages))
	submitted := 0
	var firstErr error
	recordErr := func(e error) {
		if e != nil && firstErr == nil {
			firstErr = e
		}
	}
	for _, pg := range pages {
		task := pageTask{
			parser: p, engine: engine, pageNumber: pg,
			zoom: zoom, pageParser: pageParser, progress: progress,
		}
		if err := parserPageWorkerPool().SubmitTo(ctx, task, resultCh); err != nil {
			recordErr(err)
			break
		}
		submitted++
	}

	pageResults := make(map[int]*pageResult, submitted)
	for i := 0; i < submitted; i++ {
		tr := <-resultCh
		r := tr.Value
		r.PageNumber = tr.Input.pageNumber
		recordErr(tr.Err)
		if r.Err != "" {
			// Page failures (including cancellation) are carried on the wire
			// result as a string. Surface them as an error so a failed page is
			// never silently downgraded to a partial success. Keep the live
			// context error for cancellation so errors.Is still recognizes it.
			if cerr := ctx.Err(); cerr != nil && (r.Cancelled || r.Err == cerr.Error()) {
				recordErr(cerr)
			} else {
				recordErr(errors.New(r.Err))
			}
		}
		pageResults[r.PageNumber] = &r
	}

	ordered := make([]*pageResult, 0, len(pages))
	for _, pg := range pages {
		if r, ok := pageResults[pg]; ok {
			ordered = append(ordered, r)
		}
	}
	assembled, err := p.assembleDocument(ctx, pages, ordered, outlines, pageCount)
	if err != nil {
		return nil, err
	}
	// Collect warnings before any error return so degradation signals survive
	// both normal and hard-failure paths.
	for _, r := range ordered {
		if r == nil {
			continue
		}
		for _, w := range r.Warnings {
			assembled.Warnings = append(assembled.Warnings, fmt.Sprintf("page %d: %s", r.PageNumber+1, w))
		}
	}
	// Preserve a hard failure from page workers (e.g. cancellation) —
	// assembleDocument may still succeed on a partial result, which would
	// otherwise swallow the error. The partial document is returned so the
	// caller still sees the pages that did parse; the engine is not attached
	// on this path (the caller closes it on error).
	if firstErr != nil {
		return assembled, firstErr
	}
	// Carry the engine on the result so the JSON/markdown serialization
	// step can crop section images on demand, then release it. This also
	// fixes the previous engine leak (the engine was discarded here and
	// re-created unnecessarily downstream).
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(assembled.Warnings) > 0 && len(assembled.Sections) == 0 && len(assembled.Tables) == 0 {
		return nil, fmt.Errorf("PDF inference failed without usable output: %s", strings.Join(assembled.Warnings, "; "))
	}
	assembled.Engine = engine
	return assembled, nil
}

// ParsePageService parses raw PDF bytes via a page-level service. It opens the
// PDF engine and delegates to ParseWithPageClient, releasing the engine on its
// own error path (on success the engine is carried on the result for the caller
// to release, matching Parse).
func (p *Parser) ParsePageService(ctx context.Context, data []byte, pageParser PageParser) (*pdf.ParseResult, error) {
	engine, err := NewEngine(data)
	if err != nil {
		return nil, fmt.Errorf("pdfoxide.NewEngine: %w", err)
	}
	res, err := p.ParseWithPageClient(ctx, engine, pageParser)
	if err != nil {
		_ = engine.Close()
		if res != nil && len(res.Warnings) > 0 {
			return nil, fmt.Errorf("%w (warnings: %s)", err, strings.Join(res.Warnings, "; "))
		}
		return nil, err
	}
	return res, nil
}

// AssemblePageSections runs the full single-page layout assembly (the same
// buildLayout chain PDF pages use) on a page-service result. This restores the
// dedup/merge/ConsolidateFigures steps the image path needs. pageChars is nil
// because buildLayout does not read it; median/English maps are keyed by page 0.
func AssemblePageSections(ctx context.Context, boxes []pdf.TextBox, tables []pdf.TableItem,
	pageHeight, medianH, medianW float64, isEnglish bool, cfg pdf.ParserConfig) ([]pdf.Section, error) {
	result := &pdf.ParseResult{
		PageHeight: map[int]float64{0: pageHeight},
		Tables:     tables,
	}
	p := NewParser(cfg)
	if err := p.buildLayout(ctx, result, boxes,
		nil,
		map[int]float64{0: medianH},
		map[int]float64{0: medianW},
		map[int]bool{0: isEnglish},
		0, 1); err != nil {
		return nil, err
	}
	return result.Sections, nil
}

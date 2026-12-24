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

// Package doctype provides shared types, interfaces, and constants for the
// deepdoc parser pipeline.  All format-specific parsers (pdf, docx, xlsx, etc.)
// share these definitions.  The package has zero dependencies on sibling
// packages so that any sub-package can import it without circular imports.
package doctype

import (
	"context"
	"image"

	"ragflow/internal/utility/cjk"
)

// ── Pipeline types ────────────────────────────────────────────────────────

// PipelineMetrics records diagnostic counts at each pipeline stage.
type PipelineMetrics struct {
	BoxesInitial int
	// BoxesTOCRemoved / BoxesHeaderFooterRemoved count the boxes dropped by the
	// optional box-level content removal passes, so the box budget can be
	// reconciled: BoxesInitial - BoxesTOCRemoved - BoxesHeaderFooterRemoved >=
	// BoxesTextMerge.
	BoxesTOCRemoved          int
	BoxesHeaderFooterRemoved int
	BoxesTextMerge           int
	BoxesVertMerge           int
	BoxesFinal               int
	TablesCount              int
}

// ParseResult encapsulates all outputs from a single Parse() call.
type ParseResult struct {
	Warnings []string
	Sections []Section
	Tables   []TableItem
	// PageHeight and PageWidth record the PDF-point dimensions of
	// each page's winning render. These are computed from the render
	// image's pixel dimensions divided by the per-page zoom factor,
	// so downstream consumers get PDF-point values directly without
	// needing to track a per-page zoom map.
	PageHeight map[int]float64
	PageWidth  map[int]float64
	Metrics    PipelineMetrics
	Outlines   []Outline // PDF outlines/bookmarks extracted from the document

	DLARegions []DLAPageRegions

	// Engine is the native PDF backend used to lazily crop section
	// images on demand (e.g. for Markdown figure embeds or downstream
	// chunk-time cropping). It is populated by ParseRaw and carries
	// ownership of the engine: Parse does NOT close the engine, so the
	// caller must release it via Close once the result is fully
	// serialized. The JSON parse path closes it immediately after
	// serialization; the Markdown path crops figure images first, then
	// closes. Close is idempotent and safe to call on a nil result.
	Engine PDFEngine
}

// Figures returns all sections with LayoutType "figure".
// Computed on demand from Sections — no stored field.
func (r *ParseResult) Figures() []Section {
	return CollectFigures(r.Sections)
}

// Close releases the native PDF engine held by the result, if any. It is
// safe to call multiple times and on a nil/empty result.
func (r *ParseResult) Close() {
	if r != nil && r.Engine != nil {
		_ = r.Engine.Close()
		r.Engine = nil
	}
}

// DLAPageRegions holds DLA layout regions for one page.
type DLAPageRegions struct {
	Page    int
	Regions []DLARegion
}

// ── Character and text box types ──────────────────────────────────────────

// TextChar represents a single character extracted from a PDF page.
// JSON tags follow the /parse/page text_layer wire contract so the ragflow
// client and parser docker share one serialization of this type.
type TextChar struct {
	X0         float64 `json:"x0"`
	X1         float64 `json:"x1"`
	Top        float64 `json:"top"`
	Bottom     float64 `json:"bottom"`
	Text       string  `json:"text"`
	FontName   string  `json:"font_name"`
	FontSize   float64 `json:"font_size"`
	PageNumber int     `json:"page_number"`
	LayoutType string  `json:"layout_type"`
	LayoutNo   string  `json:"layout_no"`
	ColID      int     `json:"col_id"`
	R          int     `json:"r"`
}

func (c TextChar) Bounds() (float64, float64, float64, float64) {
	return c.X0, c.Top, c.X1, c.Bottom
}

// TextBox represents a rectangular region of text on a PDF page.
type TextBox struct {
	X0, X1      float64
	Top, Bottom float64
	Text        string
	PageNumber  int
	// HasPageNumber distinguishes a box whose PageNumber is a real page index
	// (including page 0, the first page, which is 0-based) from a box that was
	// built without page metadata. Without it, code that wants to skip the
	// page check when metadata is absent cannot tell "page 0" apart from
	// "no page", so the legitimate first page would be treated as missing and
	// matched against every other page's positions.
	HasPageNumber bool
	// Pages carries the full set of page numbers a box spans, when it is a
	// single logical region split across consecutive pages (e.g. a table
	// merged across pages by MergeTablesAcrossPages). When non-empty it
	// overrides PageNumber for page-span computation in BoxesToSections, so a
	// cross-page merged table records every page it occupies (not just the
	// anchor page).
	Pages []int
	// Positions retains each page's own rectangle for a box that spans pages
	// (a cross-page merged table). BoxesToSections prefers them over Pages so
	// every page is cropped with its own page-local geometry instead of one
	// page's rectangle being applied to the whole span.
	Positions  []Position
	LayoutType string
	LayoutNo   string
	// FigureBounds retains DLA geometry in PDF points until figure consolidation.
	FigureBounds *Position
	ColID        int
	// HasTableAnnotations marks that the post-TSR table annotation pass ran
	// for this box. R/C zero values are otherwise indistinguishable from
	// "not annotated".
	HasTableAnnotations bool
	R                   int
	// IsOCR marks a box produced by an OCR pass (ocrDetectAndRecognize /
	// ocrMergeChars), as opposed to one built from embedded PDF chars
	// (CharsToBoxes). It scopes OCR-only post-processing (see layout.Dedup*)
	// so char-path digital PDFs are never silently de-duplicated.
	IsOCR bool
	// Post-TSR table annotation fields (Python: R/H/C/SP tags)
	RTop, RBott   float64
	HTop, HBott   float64
	HLeft, HRight float64
	H             int
	C             int
	CLeft, CRight float64
	SP            int
}

func (b TextBox) Bounds() (float64, float64, float64, float64) {
	return b.X0, b.Top, b.X1, b.Bottom
}

// ── Position and section types ────────────────────────────────────────────

// Position represents a parsed position tag from @@...## format.
type Position struct {
	PageNumbers []int
	Left        float64
	Right       float64
	Top         float64
	Bottom      float64
}

// Section represents a text segment with its spatial position on a PDF page.
type Section struct {
	Text          string
	PositionTag   string
	LayoutType    string
	DocTypeKwd    string // "text"/"table"/"image" — assigned during post-processing
	Positions     []Position
	TableItem     *TableItem
	Image         string // base64-encoded cropped page image
	FigureCaption string
}

// CollectFigures returns all sections with LayoutType "figure".
func CollectFigures(sections []Section) []Section {
	if sections == nil {
		return nil
	}
	figures := make([]Section, 0)
	for _, s := range sections {
		if s.LayoutType == LayoutTypeFigure {
			figures = append(figures, s)
		}
	}
	return figures
}

// ── Table types ───────────────────────────────────────────────────────────

// TableItem represents a detected table or figure region.
type TableItem struct {
	Rows      [][]string
	Cells     []TSRCell
	Positions []Position
	Scale     float64
	CropOffX  float64
	CropOffY  float64
	Caption   string

	// RegionPositions preserves the table crop rectangle on each merged page.
	// It is a cache derived from Positions (one union rectangle per page,
	// with the anchor page overridden by Region*); extend it whenever
	// Positions grows.
	RegionPositions                                  []Position
	RegionLeft, RegionRight, RegionTop, RegionBottom float64
	Grid                                             [][]TSRCell
	// PreserveGridLayout keeps verified row and column boundaries through table rendering.
	PreserveGridLayout bool
	// GridColumnCenters stores verified TSR column centers in the merged Grid's crop frame.
	GridColumnCenters []float64
	// HeaderRows is the number of leading header rows detected when the table
	// was assembled. It is used by the cross-page merge guard to compare
	// table headers without re-deriving them from scratch.
	HeaderRows int
	// Page is the 0-based page index this table was detected on. It is set
	// by the pipeline and used by parity/replay harnesses to map replay
	// intermediates (which are keyed by page) back onto the correct table.
	Page int
	// RenderVH marks tables assembled by an EE V/H (vertical/horizontal span)
	// assembler. It is false for every OSS-built table; the EE tree's
	// AttachSpanInfo sets it and the EE tree's ConstructTableVH renders those
	// tables. It is a plain (non-build-tagged) field so the shared
	// ConstructTable can dispatch without branching on the edition.
	RenderVH bool
	// GridUnified is a reserved hook for an alternate renderer that consumes
	// a cross-page unified grid. When set, it tells that renderer item.Grid is
	// the text-bearing, Y-shifted and X-aligned structure to render, instead of
	// the ragged cell stream (a per-page concat in mixed crop frames). No code
	// in this tree sets it; a renderer that wants the unified-grid path must
	// opt in on the TableItem it renders.
	GridUnified bool
	// VHPageSpans, when set by MergeTablesAcrossPages for a cross-page V/H
	// table, records each source page's slice of the flat Cells and the crop
	// transform for that page. The EE renderer uses it to overlay each page's
	// boxes onto only that page's cells and to start a fresh <tr> per page,
	// constructing each table per (img, cells) slice. Empty for single-page
	// tables (which use the existing flat path).
	VHPageSpans []VHPageSpan
}

// VHPageSpan is one page's contribution to a cross-page V/H table's flat cell
// list. CellStart/CellEnd index into TableItem.Cells (half-open). Scale and
// CropOffX/CropOffY are that page's own crop transform, used to map that page's
// text boxes into the same crop-pixel frame as its cells before overlay.
type VHPageSpan struct {
	Page               int
	CellStart, CellEnd int
	Scale              float64
	CropOffX, CropOffY float64
}

// TSRCell represents one table cell from TSR.
type TSRCell struct {
	X0, Y0, X1, Y1 float64
	Text           string
	Label          string
	// Score is the TSR detection confidence. layouts_cleanup keeps the
	// higher-score line when two structure lines overlap, so table assembly
	// needs it to de-duplicate rows and columns consistently.
	Score float64
	// ColSpan / RowSpan record grid span from the v/h edge-clustering
	// assembler. 0 means no span. They are set only by the EE V/H builder;
	// the OSS pipeline leaves them at zero.
	ColSpan int
	RowSpan int
}

func (c TSRCell) Bounds() (float64, float64, float64, float64) {
	return c.X0, c.Y0, c.X1, c.Y1
}

// ── DeepDoc vision types ─────────────────────────────────────────────────

// DLARegion represents one detected layout region.
type DLARegion struct {
	X0, Y0, X1, Y1 float64
	Label          string
	Confidence     float64
}

func (r DLARegion) Bounds() (float64, float64, float64, float64) {
	return r.X0, r.Y0, r.X1, r.Y1
}

// OCRBox represents a detected text region from DeepDoc OCR detection.
type OCRBox struct {
	X0, Y0, X1, Y1, X2, Y2, X3, Y3 float64
}

// OCRText represents recognized text with confidence from DeepDoc OCR rec.
type OCRText struct {
	Text       string
	Confidence float64
}

// ── Parser configuration ──────────────────────────────────────────────────

// ParserConfig holds parser configuration.
type ParserConfig struct {
	Zoom               float64
	TableContextSize   int
	ImageContextSize   int
	AutoRotateTables   *bool
	SeparateTablesFigs bool
	SortByTop          bool
	// Pages restricts parsing to these 1-indexed inclusive page ranges.
	// nil/empty means parse all pages. Ranges beyond the document are clamped
	// at parse time; fully out-of-range ranges are skipped.
	Pages [][]int
	// RemoveTOC enables box-level table-of-contents page removal in
	// Parser.buildLayout. Detection relies on leader-dot boxes and per-box
	// geometry that are destroyed by the later TextMerge pass, so it is gated
	// onto the box-level pipeline there rather than the section-level
	// post-process.
	RemoveTOC bool
	// RemoveHeaderFooter enables box-level running header / footer removal in
	// Parser.buildLayout. It operates on intact box geometry (page zones and
	// cross-page text repetition) before TextMerge can fold a header box into
	// a body section.
	RemoveHeaderFooter bool
	// OnPageDone, when set, is called as each page finishes, from the worker
	// that parsed it — not after every page has been submitted — so the first
	// report arrives with the first completed page on any document size (done
	// counts completed pages, in completion order; total is the number of
	// pages to process). Calls are ordered and serialized but run on page
	// workers, so the callback must be fast and non-blocking. It lets callers
	// surface parse progress without the parser knowing about any progress
	// sink; nil disables the callback at zero cost.
	OnPageDone func(done, total int)
	// OnModelCall wraps one DeepDOC model operation. It lets the caller report
	// long-running inference without coupling the parser to a progress sink.
	OnModelCall func(ctx context.Context, operation string) func()
}

// DefaultParserConfig returns a ParserConfig with sensible defaults.
func DefaultParserConfig() ParserConfig {
	return ParserConfig{
		Zoom:               3,
		TableContextSize:   0,
		ImageContextSize:   0,
		SeparateTablesFigs: false,
	}
}

// DlaDPI is the DPI used for rendering page images for DeepDoc DLA/OCR.
const DlaDPI = 216

// DlaScale is the scale factor from PDF points (72 DPI) to DLA image space.
const DlaScale = DlaDPI / 72.0

// ── Layout type constants ─────────────────────────────────────────────────

const (
	LayoutTypeText      = "text"
	LayoutTypeTable     = "table"
	LayoutTypeFigure    = "figure"
	LayoutTypeEquation  = "equation"
	LayoutTypeTitle     = "title"
	LayoutTypeReference = "reference"
	LayoutTypeFooter    = "footer"
	LayoutTypeHeader    = "header"

	DLALabelFigureCaption = "figure caption"
	DLALabelTableCaption  = "table caption"
)

// GarbageLayoutScoreThreshold is the minimum confidence a garbage-layout
// region must reach to survive; below it the region is dropped.
const GarbageLayoutScoreThreshold = 0.4

// GarbageLayoutTypes are layout types dropped when their confidence is below
// GarbageLayoutScoreThreshold: footer, header, and reference.
var GarbageLayoutTypes = map[string]bool{
	LayoutTypeFooter:    true,
	LayoutTypeHeader:    true,
	LayoutTypeReference: true,
}

// ── Interfaces ────────────────────────────────────────────────────────────

// OCRAnalyzer is the OCR-only capability surface used by consumers that do not
// perform layout or table assembly (such as engineering-drawing crop recognition).
type OCRAnalyzer interface {
	Health() bool
	OCRDetect(ctx context.Context, cropped image.Image) ([]OCRBox, error)
	OCRRecognize(ctx context.Context, cropped image.Image) ([]OCRText, error)
}

// DocAnalyzer abstracts the four pluggable DeepDoc vision capabilities.
// Table recognition is exposed through Table() rather than a TSR method: the
// table builder owns TSR inference and the whole per-table assembly, so the
// separator/grid representation never leaks across this interface.
type DocAnalyzer interface {
	OCRAnalyzer
	DLA(ctx context.Context, pageImage image.Image) ([]DLARegion, error)
	Table() TableBuilder
}

// NativeDocAnalyzerFactory, when set, supplies the local in-process DeepDoc
// backend. The native backend (internal/deepdoc/parser/pdf/inference/
// native_analyzer) registers itself here from its Register at process start;
// the parser package then reads it without ever importing onnxruntime. It is
// nil in builds/tests that do not opt into the native backend. The setter lives
// in this dependency-free type package (rather than in the parser) so the
// native backend implementation can register itself without importing the
// parser, which would otherwise create a parser -> pdf -> native_analyzer ->
// parser import cycle.
var NativeDocAnalyzerFactory func() (DocAnalyzer, bool)

// SetNativeDocAnalyzerFactory registers the in-process DeepDoc analyzer.
func SetNativeDocAnalyzerFactory(f func() (DocAnalyzer, bool)) {
	NativeDocAnalyzerFactory = f
}

// ── Outline ────────────────────────────────────────────────────────────

// Outline represents one entry in a PDF's document outline (table of contents).
type Outline struct {
	Title      string
	Level      int
	PageNumber int // 1-indexed
}

// PDFEngine abstracts page extraction capabilities.
type PDFEngine interface {
	// ExtractChars returns the per-glyph text of one page. pageNum is a
	// 0-based page index. Each returned TextChar carries its bounding box
	// in PDF-point space (post-/Rotate and CropBox-corrected) and is the
	// finest-grained text unit: it is one glyph, not a word or line.
	// Downstream processPageBoxes / CharsToBoxes merge these chars into
	// line/word-level TextBoxes before DLA/TSR, so ExtractChars output is
	// never fed to layout analysis as-is.
	ExtractChars(pageNum int) ([]TextChar, error)
	RenderPage(pageNum int, dpi float64) ([]byte, error)
	RenderPageImage(pageNum int, dpi float64) (image.Image, error)
	RawData() []byte
	PageCount() (int, error)
	Outlines() ([]Outline, error)
	Close() error
}

// Tokenizer provides text tokenization matching rag_tokenizer.
type Tokenizer interface {
	Tag(token string) string
}

// SampleFunc samples up to n characters from a page's chars.
type SampleFunc func(chars []TextChar, n int) string

// TableMatch is the read-only per-table input spec: the DLA table region and
// the indices of the page boxes that belong to it. It lives in the
// dependency-free doctype package so the TableBuilder contract can reference
// it without importing the higher-level table package (which would form a
// cycle). boxes themselves stay a separate argument: WriteTableAnnotations
// writes R/C/SP back into the caller's slice, so a by-value copy here would
// silently drop the annotations the downstream layout pass consumes.
type TableMatch struct {
	Region DLARegion
	BoxIdx []int
}

// TableBuilder assembles one detected table. BuildTable is its only method:
// TSR inference, cell grouping, grid construction, span recovery and text
// back-fill are all private implementation details. It is deliberately
// OCR-free — rotation correction (which uses the page-level OCR component)
// runs in the page orchestrator before the corrected crop is handed here.
//
// Parameters:
//   - scale: page render scale (page-level cross-cutting context); image-space
//     inference results are divided by it to land in PDF-point space.
//   - croppedImg: the already-cropped (and possibly rotation-corrected) table
//     image, produced in-process from match.Region.
//   - match: read-only Region + BoxIdx spec.
//   - boxes: page-level shared slice; R/C/SP annotations are written back here.
type TableBuilder interface {
	BuildTable(ctx context.Context, scale float64, croppedImg image.Image,
		match TableMatch, boxes []TextBox) TableItem
}

// Rectangular is any 2D axis-aligned rectangle that can report its bounds.
type Rectangular interface {
	Bounds() (x0, y0, x1, y1 float64)
}

// IsCJK reports whether r is a CJK character (Han, Hiragana, Katakana or
// Hangul). It is cjk.IsCJK, shared with the code outside deepdoc.
var IsCJK = cjk.IsCJK

// HasCJK reports whether s contains a CJK character.
var HasCJK = cjk.HasCJK

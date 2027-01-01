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

// Parser dispatch resolves the parser backend and returns the structured
// ParseWithResult payload for component-boundary normalization.
//
// `parse_method` is carried through file metadata for downstream
// consumers, while the actual backend work stays in
// internal/parser/parser/*.

package component

import (
	"context"
	"fmt"
	"strings"

	agentruntime "ragflow/internal/agent/runtime"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

type parserSetupConfigurer interface {
	ConfigureFromSetup(setup map[string]any)
}

type parserLanguageConfigurer interface {
	SetLanguage(lang string)
}

// resolveParserFamily maps an already-selected parser type to its setup key.
// A type name must not be reinterpreted as another filename extension.
func resolveParserFamily(fileType utility.FileType) string {
	switch fileType {
	case utility.FileTypePPT, utility.FileTypePPTX:
		return "slides"
	case utility.FileTypeXLS, utility.FileTypeXLSX, utility.FileTypeCSV:
		return "spreadsheet"
	case utility.FileTypeMarkdown:
		return "markdown"
	case utility.FileTypeTXT, utility.FileTypeXML:
		return "text&code"
	case utility.FileTypeVISUAL:
		return "image"
	case utility.FileTypeAURAL:
		return "audio"
	default:
		return string(fileType)
	}
}

// configuredParserMethod returns the parse_method a template pinned for the
// file family, or "" when it did not set one.
func configuredParserMethod(setups map[string]schema.ParserSetup, fileType utility.FileType) string {
	method, _ := setups[resolveParserFamily(fileType)]["parse_method"].(string)
	return strings.TrimSpace(method)
}

// selectParserForRequest applies a registered override for the configured
// method, falling back to the ordinary file-type route.
func selectParserForRequest(fileType utility.FileType, data []byte, setups map[string]schema.ParserSetup) (parser.ParseResultProducer, utility.FileType, error) {
	return parser.GetParserWithMethod(fileType, configuredParserMethod(setups, fileType), data, false)
}

func configureParserLanguage(p any, lang string) {
	if lang == "" {
		return
	}
	if cfg, ok := p.(parserLanguageConfigurer); ok {
		cfg.SetLanguage(lang)
	}
}

func configureParserFromSetups(p any, fileType utility.FileType, setups map[string]schema.ParserSetup) {
	cfg, ok := p.(parserSetupConfigurer)
	if !ok {
		return
	}
	family := resolveParserFamily(fileType)
	setup, ok := setups[family]
	if !ok {
		return
	}
	cfg.ConfigureFromSetup(map[string]any(setup))
}

// dispatchParse configures the selected parser and invokes its structured
// ParseWithResult contract using the effective file type.
//
// The function NEVER returns a partial result. On error the result
// is the zero value (Err != nil, no JSON and no File). Callers detect the
// success/failure boundary with ParseResult.Produced().
//
// fileType may be utility.FileTypeOTHER when the upstream did not
// supply a filename; the dispatch then takes text-page mode
// without consulting parser.GetParser.
//
// `parse_method` is captured from setups so callers can tell the
// difference between "explicit OCR" and "default DeepDOC" without
// re-reading setups. lib_type is no longer threaded through: the
// dispatcher picks a single backend per family and the Go
// constructors mirror that.
func dispatchParse(ctx context.Context, p parser.ParseResultProducer, fileType utility.FileType, filename string, data []byte, setups map[string]schema.ParserSetup, window progress.Window) parser.ParseResult {
	return dispatchParseWithPageObserver(ctx, p, fileType, filename, data, setups, window, nil)
}

// dispatchParseWithPageObserver is dispatchParse plus an observer for the
// number of pages whose DeepDOC parse completed. The observer runs alongside
// any in-flight progress reporting and is used to meter interrupted parses by
// the pages that actually finished.
func dispatchParseWithPageObserver(ctx context.Context, p parser.ParseResultProducer, fileType utility.FileType, filename string, data []byte, setups map[string]schema.ParserSetup, window progress.Window, observePages func(done int)) parser.ParseResult {
	if fileType == utility.FileTypeOTHER {
		// Unknown / unset family. The component treats the bytes
		// as text pages; splitIntoPages handles it. We return no
		// result here so the caller routes to that path.
		return parser.ParseResult{}
	}

	parseMethod := configuredParserMethod(setups, fileType)

	configureParserFromSetups(p, fileType, setups)
	finishPageProgress := attachPDFPageProgress(ctx, p, window)
	if observePages != nil {
		if pdfParser, ok := p.(*parser.PDFParser); ok {
			previous := pdfParser.OnPageDone
			pdfParser.OnPageDone = func(done, total int) {
				if done > 0 {
					observePages(done)
				}
				if previous != nil {
					previous(done, total)
				}
			}
			defer func() { pdfParser.OnPageDone = previous }()
		}
	}
	var finishParserIO func()
	if method := strings.ToLower(strings.TrimSpace(parseMethod)); method != "" && method != "deepdoc" && method != "plain_text" && !parser.HasParseMethod(fileType, method) {
		finishParserIO = agentruntime.TrackIO(ctx, "Parser", "remote parser", "backend="+method)
	} else {
		finishParserIO = func() {}
	}
	defer finishParserIO()

	res := p.ParseWithResult(ctx, filename, data)
	if res.Err != nil {
		return parser.ParseResult{Err: fmt.Errorf("parser: %q: %w", fileType, res.Err)}
	}
	finishPageProgress()
	// Carry the configured parse_method on the file metadata so
	// downstream consumers can read which provider ran.
	if parseMethod != "" {
		if res.File == nil {
			res.File = map[string]any{}
		}
		res.File["parse_method"] = parseMethod
	}
	return res
}

// pdfPageProgressSupported reports whether the configured parser setup produces
// in-flight page progress events (via DeepDOC OnPageDone). The in-process
// "deepdoc"/default method and externally registered DeepDoc analyzer backends
// all run the per-page worker loop and fire the callback; whole-document engines
// (MinerU, PaddleOCR, Docling, ...) and non-PDF families do not. The decision is
// delegated to the parser package so the set of page-reporting backends has a
// single source of truth and this shared file never hard-codes method names.
func pdfPageProgressSupported(fileType utility.FileType, setups map[string]schema.ParserSetup) bool {
	if fileType != utility.FileTypePDF {
		return false
	}
	var method string
	if setup, ok := setups[resolveParserFamily(fileType)]; ok {
		if s, ok := setup["parse_method"].(string); ok {
			method = s
		}
	}
	return parser.ReportsPageProgress(method)
}

// attachPDFPageProgress wires the DeepDOC page callback so a long PDF
// parse reports in-flight completion instead of staying silent until
// the component exits. Only the local DeepDOC backend fires it; remote
// engines (MinerU, PaddleOCR, Docling, …) never call the callback and
// the fraction stays at zero.
func attachPDFPageProgress(ctx context.Context, p parser.ParseResultProducer, window progress.Window) func() {
	pdfParser, ok := p.(*parser.PDFParser)
	if !ok {
		return func() {}
	}
	pdfParser.OnModelCall = func(callCtx context.Context, operation string) func() {
		return agentruntime.TrackIO(callCtx, "DeepDOC", operation, "file_type=pdf")
	}
	if window.Span <= 0 {
		return func() {}
	}
	// The total arrives with the first page callback, so the counter starts
	// without one and establishes N/N on the first report. The returned hook
	// pins the terminal position even when the backend skips its last callback.
	var counter *progress.Counter
	pdfParser.OnPageDone = func(done, total int) {
		if total <= 0 {
			return
		}
		if counter == nil {
			counter = progress.NewCounter(ctx, progress.UnitPageParse, 0, window)
		}
		counter.Report(uint32(done), uint32(total))
	}
	return func() {
		if counter != nil {
			counter.Finish()
		}
	}
}

// fileTypeFromInputs derives the parser-library extension form
// (utility.FileType) from the upstream inputs. The result is the
// value passed to parser.GetParser, whose switch arms are keyed
// off the utility constants.
//
// Resolution order:
//
//  1. inputs["file_type"] — explicit family hint from the upstream
//     File component. We accept either the extension ("md", "docx")
//
// or the family name ("markdown"); both are normalized
//
//	   to the extension form via utility.GetFileType / familyToExt
//	   lookup tables below.
//	2. inputs["name"] — the resolved source filename.
//	3. inputs["file"].name — fallback for callers that only supply a
//	   file descriptor.
//	4. utility.FileTypeOTHER — text-page mode.
//
// The function never errors; unknown / absent filenames degrade to
// FileTypeOTHER so the component's raw-text branch picks them up.
func fileTypeFromInputs(inputs map[string]any) utility.FileType {
	if inputs == nil {
		return utility.FileTypeOTHER
	}
	if raw, ok := inputs["file_type"].(string); ok && raw != "" {
		lower := strings.ToLower(raw)
		// csv is a spreadsheet-family member but uses its own
		// dedicated parser rather than the xlsx/xls path.
		if lower == "csv" {
			return utility.FileTypeCSV
		}
		// Direct extension match first — handles exact hints like
		// "xls", "ppt", "doc", "docx", etc. This must run before
		// the family look-up so that legacy binary extensions
		// aren't collapsed to OOXML types (e.g. "xls" → XLSX).
		if ft := utility.GetFileType("x." + lower); ft != utility.FileTypeOTHER {
			return ft
		}
		// Family-name lookup catches family identifiers
		// ("slides", "spreadsheet", "text&code") that aren't valid
		// file extensions.
		if ft := familyToExt(lower); ft != utility.FileTypeOTHER {
			return ft
		}
	}
	if name, ok := inputs["name"].(string); ok && name != "" {
		return utility.GetFileType(name)
	}
	if m, ok := inputs["file"].(map[string]any); ok {
		if name, ok := m["name"].(string); ok && name != "" {
			return utility.GetFileType(name)
		}
	}
	return utility.FileTypeOTHER
}

// familyFileTypes maps a setup family hint to its parser type.
var familyFileTypes = map[string]utility.FileType{
	"pdf":         utility.FileTypePDF,
	"doc":         utility.FileTypeDOC,
	"docx":        utility.FileTypeDOCX,
	"slides":      utility.FileTypePPTX,
	"pages":       utility.FileTypePPTX,
	"spreadsheet": utility.FileTypeXLSX,
	"csv":         utility.FileTypeCSV,
	"html":        utility.FileTypeHTML,
	"markdown":    utility.FileTypeMarkdown,
	"text&code":   utility.FileTypeTXT,
	"epub":        utility.FileTypeEPUB,
	"json":        utility.FileTypeJSON,
	"xml":         utility.FileTypeXML,
	"video":       utility.FileTypeVIDEO,
	"email":       utility.FileTypeEMAIL,
	"audio":       utility.FileTypeAURAL,
	"aural":       utility.FileTypeAURAL,
	"picture":     utility.FileTypeVISUAL,
	"image":       utility.FileTypeVISUAL,
	"visual":      utility.FileTypeVISUAL,
}

// familyToExt maps a setup family hint to its parser type. Unknown hints
// return FileTypeOTHER.
func familyToExt(family string) utility.FileType {
	if ft, ok := familyFileTypes[family]; ok {
		return ft
	}
	return utility.FileTypeOTHER
}

// ParserFileFamily normalises a free-form file-type/extension hint to the
// family identifier used as the key into a Parser component's
// setups (e.g. "pdf", "docx", "slides", "text&code"). It is the exported
// entry point for callers outside this package (e.g. the ingestion task
// executor that injects the debug page cap into override_params) that need
// to build the canonical ParserConfig[cpnID][family]["pages"] shape.
func ParserFileFamily(ext string) string {
	fileType := utility.GetFileType("file." + ext)
	if fileType == utility.FileTypeOTHER {
		fileType = familyToExt(ext)
	}
	if fileType == utility.FileTypeOTHER {
		return ""
	}
	return resolveParserFamily(fileType)
}

// buildParserOutputs assembles the runtime output map from the
// dispatch result (when the dispatch succeeded) or raw binary fallback.
// The output shape:
//
//   - name           string        — from the upstream file/document name
//     (or doc_id when no filename is available)
//   - json           []map[string]any — normalized parser items
//   - file           map[string]any — the parser-enriched file
//     metadata, when present
func buildParserOutputs(ctx context.Context, dispatched parser.ParseResult, name string, rawBinary []byte, lang string) map[string]any {
	out := map[string]any{
		"name": name,
	}
	if lang != "" {
		out["lang"] = lang
	}
	if dispatched.Produced() {
		// Emit the parser's typed []DocItem directly. The chunker consumes
		// it via schema.ChunkDocsFromDocItem (no ToMap round-trip); other
		// consumers that still need the map form convert at their own
		// boundary via parser.ItemsToMaps.
		out["json"] = normalizeParserJSON(ctx, name, dispatched)
		if dispatched.File != nil {
			out["file"] = dispatched.File
		}
		return out
	}
	// Raw-text fallback path: emit one JSON item per page.
	rawPages := splitIntoPages(rawBinary)
	if len(rawPages) == 0 {
		rawPages = [][]byte{nil}
	}
	fallbackItems := make([]parser.DocItem, 0, len(rawPages))
	for _, pageBytes := range rawPages {
		txt := string(pageBytes)
		fallbackItems = append(fallbackItems, parser.NewTextJSONItem(txt))
	}
	out["json"] = fallbackItems
	return out
}

// normalizeParserJSON returns the parser output as the typed []DocItem. It no
// longer round-trips through map[string]any (the historical ItemsToMaps call),
// so the downstream chunker receives structured items and converts them via
// schema.ChunkDocsFromDocItem, which projects each item through its canonical
// DocItem.ToMap wire shape before decoding it into a ChunkDoc.
func normalizeParserJSON(ctx context.Context, filename string, dispatched parser.ParseResult) []parser.DocItem {
	if len(dispatched.JSON) > 0 {
		return dispatched.JSON
	}
	return []parser.DocItem{}
}

func parserInputName(inputs map[string]any, docID string) string {
	if inputs != nil {
		if name, ok := inputs["name"].(string); ok && name != "" {
			return name
		}
		if m, ok := inputs["file"].(map[string]any); ok {
			if name, ok := m["name"].(string); ok && name != "" {
				return name
			}
		}
	}
	return docID
}

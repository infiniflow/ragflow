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

// EPUBParser extracts text content from EPUB files. EPUB is a ZIP
// container with XHTML spine items. The parser:
//
//  1. Opens the EPUB as a ZIP archive.
//  2. Reads META-INF/container.xml to locate the OPF manifest.
//  3. Walks the OPF spine to collect content documents in order.
//  4. Emits text, tables and image references from each chapter in document order.
//
// Chapter images are read from their ZIP entries and written to the run media
// cache; the result carries only a MediaRef. Inline data URIs take the same
// ref-only path as the HTML parser.
//
// The output format is "json", matching the epub default in
// ParserParam.Defaults().

package parser

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"ragflow/internal/entity"
	"ragflow/internal/parser/charset"
	"ragflow/internal/parser/media"
)

// EPUBParser extracts text from EPUB archives.
type EPUBParser struct {
	// RemoveTOC drops the navigation table of contents declared by the package
	// metadata. Hand-written TOC pages without nav, guide, or landmarks markup
	// stay in the output.
	RemoveTOC bool
	textOnly  bool
}

func NewEPUBParser() *EPUBParser {
	return &EPUBParser{}
}

// NewEPUBTextParser extracts EPUB text without reading or caching images.
// Callers without a run media cache use it to keep the previous text-only
// behavior.
func NewEPUBTextParser() *EPUBParser {
	return &EPUBParser{textOnly: true}
}

func (p *EPUBParser) String() string {
	return "EPUBParser"
}

// ConfigureFromSetup reads the EPUB family setup map.
func (p *EPUBParser) ConfigureFromSetup(setup map[string]any) {
	if p == nil || setup == nil {
		return
	}
	if v, ok := setup["remove_toc"].(bool); ok {
		p.RemoveTOC = v
	}
}

// ParseWithResult implements ParseResultProducer. It extracts XHTML
// content from the EPUB spine using the shared HTML structure walker.
func (p *EPUBParser) ParseWithResult(ctx context.Context, filename string, data []byte) ParseResult {
	if len(data) == 0 {
		return ParseResult{
			File: map[string]any{
				"name":     filename,
				"size":     0,
				"encoding": "utf-8",
			},
			JSON: []DocItem{NewTextJSONItem("")},
		}
	}

	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ParseResult{Err: fmt.Errorf("epub: open zip: %w", err)}
	}

	opfPath, err := readContainerXML(reader)
	if err != nil {
		return ParseResult{Err: fmt.Errorf("epub: container.xml: %w", err)}
	}

	opf, err := readOPFManifest(reader, opfPath)
	if err != nil {
		return ParseResult{Err: fmt.Errorf("epub: opf: %w", err)}
	}

	items, detectedEnc, warnings, err := extractEPUBTextItems(ctx, reader, opf, p.textOnly, p.RemoveTOC)
	if err != nil {
		return ParseResult{Err: fmt.Errorf("epub: %w", err)}
	}
	if items == nil {
		items = []map[string]any{{"text": "", "doc_type_kwd": "text"}}
	}
	return ParseResult{
		File: map[string]any{
			"name":     filename,
			"size":     len(data),
			"encoding": detectedEnc,
		},
		JSON:     MapsToItems(items),
		Warnings: warnings,
	}
}

// --- container.xml parsing ---

type containerXML struct {
	RootFiles []struct {
		FullPath string `xml:"full-path,attr"`
	} `xml:"rootfiles>rootfile"`
}

func readContainerXML(r *zip.Reader) (string, error) {
	f, err := r.Open("META-INF/container.xml")
	if err != nil {
		return "", fmt.Errorf("open container.xml: %w", err)
	}
	defer f.Close()

	raw, err := io.ReadAll(f)
	if err != nil {
		return "", fmt.Errorf("read container.xml: %w", err)
	}
	var c containerXML
	if err := xml.Unmarshal(raw, &c); err != nil {
		return "", fmt.Errorf("parse container.xml: %w", err)
	}
	if len(c.RootFiles) == 0 {
		return "", fmt.Errorf("no rootfile in container.xml")
	}
	return c.RootFiles[0].FullPath, nil
}

// --- OPF parsing ---

type opfManifestItem struct {
	ID         string `xml:"id,attr"`
	Href       string `xml:"href,attr"`
	Type       string `xml:"media-type,attr"`
	Fallback   string `xml:"fallback,attr"`
	Properties string `xml:"properties,attr"`
}

type opfPackage struct {
	Manifest struct {
		Items []opfManifestItem `xml:"item"`
	} `xml:"manifest"`
	Spine struct {
		TOCID    string `xml:"toc,attr"`
		ItemRefs []struct {
			IDRef string `xml:"idref,attr"`
		} `xml:"itemref"`
	} `xml:"spine"`
	Guide struct {
		References []struct {
			Type string `xml:"type,attr"`
			Href string `xml:"href,attr"`
		} `xml:"reference"`
	} `xml:"guide"`
}

// opfManifest is the parsed OPF package document.
type opfManifest struct {
	// Dir is the ZIP directory that contains the package document. Spine and
	// manifest hrefs resolve against it.
	Dir string
	// Spine lists candidate documents for each spine position in reading order.
	Spine [][]opfManifestItem
	// Images maps a resolved ZIP entry path to the media type the package
	// declares for it.
	Images map[string]string
	// NavHref is the manifest href of the EPUB3 navigation document, the item
	// whose properties list includes "nav".
	NavHref string
	// GuideTOCHref is the EPUB2 guide reference whose type is "toc".
	GuideTOCHref string
	// NCXHref is the manifest href of the NCX the spine toc attribute names.
	// An NCX is a machine-readable TOC: it confirms the package declares one
	// but locates no visible page to remove.
	NCXHref string
}

func readOPFManifest(r *zip.Reader, opfPath string) (*opfManifest, error) {
	raw, dir, err := readOPFBytes(r, opfPath)
	if err != nil {
		return nil, err
	}
	var pkg opfPackage
	if err := xml.Unmarshal(raw, &pkg); err != nil {
		return nil, fmt.Errorf("parse opf: %w", err)
	}

	byID := make(map[string]opfManifestItem, len(pkg.Manifest.Items))
	images := make(map[string]string)
	navHref := ""
	for _, it := range pkg.Manifest.Items {
		it.Type = strings.ToLower(strings.TrimSpace(it.Type))
		byID[it.ID] = it
		if navHref == "" && hasPropertyToken(it.Properties, "nav") {
			navHref = it.Href
		}
		if !strings.HasPrefix(it.Type, "image/") {
			continue
		}
		if entry, ok := resolveEPUBEntry(dir, it.Href); ok {
			images[entry] = it.Type
		}
	}

	guideTOCHref := ""
	for _, ref := range pkg.Guide.References {
		if strings.EqualFold(strings.TrimSpace(ref.Type), "toc") {
			guideTOCHref = ref.Href
			break
		}
	}

	var spine [][]opfManifestItem
	for _, ref := range pkg.Spine.ItemRefs {
		if item, ok := byID[ref.IDRef]; ok {
			spine = append(spine, epubSpineCandidates(item, byID))
		}
	}
	return &opfManifest{
		Dir: dir, Spine: spine, Images: images,
		NavHref: navHref, GuideTOCHref: guideTOCHref, NCXHref: byID[pkg.Spine.TOCID].Href,
	}, nil
}

// An SVG can contain text or only drawing commands. Keep looking past SVGs
// so the walker can try the next document if a drawing produces no items.
func epubSpineCandidates(item opfManifestItem, byID map[string]opfManifestItem) []opfManifestItem {
	if item.Fallback == "" {
		return []opfManifestItem{item}
	}
	var candidates []opfManifestItem
	seen := make(map[string]bool)
	for id := item.ID; id != "" && !seen[id]; {
		candidate, ok := byID[id]
		if !ok {
			break
		}
		switch candidate.Type {
		case "application/xhtml+xml", "text/html", "image/svg+xml":
			candidates = append(candidates, candidate)
		}
		seen[id] = true
		id = candidate.Fallback
	}
	// Without a usable alternative, try the original item as usual.
	if len(candidates) == 0 || candidates[0].ID != item.ID {
		candidates = append(candidates, item)
	}
	return candidates
}

// readOPFBytes reads the package document and returns its ZIP directory. Some
// EPUBs declare the OPF path with a leading slash, so the trimmed name is
// tried as well.
func readOPFBytes(r *zip.Reader, opfPath string) ([]byte, string, error) {
	names := []string{strings.TrimSpace(opfPath)}
	if trimmed := strings.TrimPrefix(names[0], "/"); trimmed != names[0] {
		names = append(names, trimmed)
	}
	var lastErr error
	for _, name := range names {
		f, err := r.Open(name)
		if err != nil {
			lastErr = err
			continue
		}
		raw, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			return nil, "", fmt.Errorf("read opf: %w", err)
		}
		return raw, path.Dir(name), nil
	}
	return nil, "", fmt.Errorf("open opf %q: %w", opfPath, lastErr)
}

// resolveEPUBEntry resolves an EPUB href or image source to a ZIP entry path.
// baseDir is the ZIP directory of the document that references it. Remote
// URLs, absolute paths, and references that escape the archive root are
// rejected.
func resolveEPUBEntry(baseDir, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", false
	}
	if i := strings.IndexByte(ref, '#'); i >= 0 {
		ref = ref[:i]
	}
	unescaped, err := url.PathUnescape(ref)
	if err != nil {
		return "", false
	}
	ref = unescaped
	if ref == "" || strings.HasPrefix(ref, "/") {
		return "", false
	}
	if u, err := url.Parse(ref); err == nil && u.Scheme != "" {
		return "", false
	}
	resolved := path.Join(baseDir, ref)
	if resolved == "" || resolved == "." || resolved == ".." || strings.HasPrefix(resolved, "../") {
		return "", false
	}
	return resolved, true
}

// --- text extraction ---

var epubSpaceEntity = regexp.MustCompile(`&(?:nbsp|#0*160|#[xX]0*[aA]0);`)

var epubTextQuotes = strings.NewReplacer("&lsquo;", "'", "&rsquo;", "'", "&ldquo;", "\"", "&rdquo;", "\"")

// HTML treats <script src="x"/> as an open script and swallows the rest
// of the chapter. Expand these tags and normalize named quotes only in text,
// where a literal quote cannot terminate an attribute.
func normalizeEPUBMarkup(source string) string {
	if !strings.Contains(source, "/>") && !strings.Contains(source, "quo;") {
		return source
	}
	z := html.NewTokenizer(strings.NewReader(source))
	z.AllowCDATA(true)
	var out strings.Builder
	start, offset, svgDepth := 0, 0, 0
	for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
		pos := offset
		offset += len(z.Raw())
		raw := source[pos:offset]
		if kind == html.TextToken {
			if strings.Contains(raw, "quo;") {
				out.WriteString(source[start:pos])
				out.WriteString(epubTextQuotes.Replace(raw))
				start = offset
			}
			continue
		}
		name, _ := z.TagName()
		switch string(name) {
		case "svg":
			if kind == html.StartTagToken {
				svgDepth++
			} else if kind == html.EndTagToken && svgDepth > 0 {
				svgDepth--
			}
		case "script", "style", "title", "textarea":
			if kind == html.SelfClosingTagToken {
				z.NextIsNotRawText()
				out.WriteString(source[start:pos])
				out.WriteString(strings.TrimSuffix(raw, "/>"))
				out.WriteString("></" + string(name) + ">")
				start = offset
			} else if svgDepth > 0 && string(name) == "title" {
				// Like html.Parse, read markup inside an SVG title.
				z.NextIsNotRawText()
			}
		}
	}
	if start == 0 {
		return source
	}
	out.WriteString(source[start:])
	return out.String()
}

// extractEPUBTextItems reads chapters in spine order and preserves their blocks.
// An item that cannot be read is skipped; when items were
// skipped, it warns on partial results and returns an error when no item
// could be read. An item that holds no text (an image-only chapter) still
// counts as read, and an empty item counts as neither.
//
// With removeTOC the TOC locations the package metadata declares are dropped:
// a separate TOC page leaves the spine, and a navigation document keeps only
// the content outside its toc nav. A package that declares no TOC location is
// left unchanged and warned about; text matching is never used as a fallback.
func extractEPUBTextItems(ctx context.Context, r *zip.Reader, opf *opfManifest, textOnly bool, removeTOC bool) ([]map[string]any, string, []string, error) {
	var items []map[string]any
	var failures []string
	var extraWarnings []string
	read := 0
	state := &htmlWalkState{
		refOnly:     true,
		ctx:         ctx,
		mediaCache:  media.CacheFromContext(ctx),
		budget:      media.NewBudget(),
		mediaFormat: "epub",
		skipImages:  textOnly,
	}
	if textOnly {
		// Preserve alt text without resolving or caching image bytes, matching
		// NewHTMLTextParser.
		state.resolveImage = func(string) (string, bool) { return "", false }
	}
	entries := make(map[string]*zip.File, len(r.File))
	for _, f := range r.File {
		// Match zip.Reader.Open, which resolves duplicate names to the first
		// entry.
		if _, ok := entries[f.Name]; !ok {
			entries[f.Name] = f
		}
	}
	toc := epubTOCPlan{}
	if removeTOC {
		toc = readEPUBTOCPlan(r, opf)
		switch {
		case len(toc.fragments) > 0:
			extraWarnings = append(extraWarnings, fmt.Sprintf("epub remove_toc: the TOC reference %s points at a section inside a chapter, not at a whole document; that section was left in place", strings.Join(toc.fragments, ", ")))
		case !toc.declared() && opf.NCXHref != "":
			extraWarnings = append(extraWarnings, "epub remove_toc: the package declares only an NCX table of contents, which locates no visible page; the output is unchanged")
		case !toc.declared():
			extraWarnings = append(extraWarnings, "epub remove_toc: the package declares no navigation document or TOC reference; the table of contents was left in place")
		}
	}
	detectedEncoding := "utf-8"
	for _, candidates := range opf.Spine {
		if state.err != nil {
			break
		}
		var lastFailure string
		var readChapter bool
		for i, candidate := range candidates {
			doc, chapterEntry, enc, err := readEPUBChapter(r, opf.Dir, candidate.Href)
			if err != nil {
				lastFailure = fmt.Sprintf("%s: %v", candidate.Href, err)
				continue
			}
			if doc == nil {
				continue
			}
			if removeTOC && chapterEntry != toc.navEntry && toc.pages[chapterEntry] {
				// Dropping the TOC consumes this spine position, including its fallbacks.
				lastFailure = ""
				break
			}
			if removeTOC && chapterEntry == toc.navEntry {
				stripEPUBNavTOC(doc)
			}
			readChapter = true
			if candidate.Type == "image/svg+xml" && i+1 < len(candidates) && !epubSVGHasChapterText(doc, chapterEntry) {
				continue
			}
			// Image sources are relative to the chapter, not to the OPF.
			state.resolveMedia = epubMediaResolver(entries, state, chapterEntry, opf.Images)
			before := len(items)
			items = appendEPUBChapter(items, doc, state)
			if candidate.Type != "image/svg+xml" || len(items) != before || i == len(candidates)-1 || state.err != nil {
				if detectedEncoding == "utf-8" && enc != "" && enc != "utf-8" {
					detectedEncoding = enc
				}
				break
			}
		}
		if readChapter {
			read++
		} else if lastFailure != "" {
			failures = append(failures, lastFailure)
		}
	}
	warnings := append(state.warnings(), extraWarnings...)
	if state.err != nil {
		return nil, detectedEncoding, warnings, state.err
	}
	if len(failures) > 0 {
		detail := fmt.Sprintf("%d of %d content items could not be read (%s)", len(failures), len(opf.Spine), failures[0])
		if read == 0 {
			return nil, detectedEncoding, warnings, fmt.Errorf("no readable content: %s", detail)
		}
		warnings = append(warnings, "epub: "+detail)
	}
	return items, detectedEncoding, warnings, nil
}

// epubTOCPlan is where the package metadata declares the table of contents.
// The EPUB3 navigation document contributes both the nav subtree to strip in
// place and the landmarks link that may name a separate TOC page. The EPUB2
// guide contributes only that page. A reference that carries a fragment names
// a section inside a chapter and is recorded in fragments instead. An empty
// plan means the package declares no visible TOC location, so the output stays
// unchanged.
type epubTOCPlan struct {
	navEntry string
	pages    map[string]bool
	// fragments lists TOC references that carry a fragment. They name a
	// section inside a chapter, not a whole document, and stay in place.
	fragments []string
}

func (p epubTOCPlan) declared() bool {
	return p.navEntry != "" || len(p.pages) > 0
}

// readEPUBTOCPlan resolves the declared TOC locations. The navigation document
// is read only to find its landmarks link; an unreadable nav document still has
// its TOC subtree stripped when it appears in the spine.
func readEPUBTOCPlan(r *zip.Reader, opf *opfManifest) epubTOCPlan {
	plan := epubTOCPlan{pages: map[string]bool{}}
	// A reference that carries a fragment points at a section inside a
	// chapter, not at a whole TOC document. Dropping the entry would remove
	// the rest of that chapter, so only whole-document references leave the
	// spine; a fragment reference is recorded so the parser can report that the
	// section stays.
	if opf.GuideTOCHref != "" {
		if strings.Contains(opf.GuideTOCHref, "#") {
			plan.fragments = append(plan.fragments, opf.GuideTOCHref)
		} else if entry, ok := resolveEPUBEntry(opf.Dir, opf.GuideTOCHref); ok {
			plan.pages[entry] = true
		}
	}
	navEntry, ok := resolveEPUBEntry(opf.Dir, opf.NavHref)
	if !ok {
		return plan
	}
	plan.navEntry = navEntry
	raw, opened, err := readEPUBContentFile(r, opf.Dir, opf.NavHref)
	if err != nil || len(raw) == 0 {
		return plan
	}
	// readEPUBContentFile falls back to the raw href when the OPF-relative
	// name is absent; the spine loop opens that same name.
	if opened != "" {
		plan.navEntry = opened
	}
	decoded, _ := charset.DecodeToUTF8(raw, "application/xhtml+xml")
	doc, err := html.Parse(strings.NewReader(normalizeEPUBMarkup(string(decoded))))
	if err != nil {
		return plan
	}
	for _, href := range epubLandmarkTOCHrefs(doc) {
		if strings.Contains(href, "#") {
			if !slices.Contains(plan.fragments, href) {
				plan.fragments = append(plan.fragments, href)
			}
			continue
		}
		if entry, ok := resolveEPUBEntry(path.Dir(plan.navEntry), href); ok && entry != plan.navEntry {
			plan.pages[entry] = true
		}
	}
	return plan
}

// epubOPSNamespace is the EPUB structural vocabulary namespace. A document may
// bind it to any prefix, so attributes are matched through the prefixes the
// document declares instead of the conventional `epub`.
const epubOPSNamespace = "http://www.idpf.org/2007/ops"

// epubOPSBoundAt reports whether prefix is bound to the EPUB structural
// namespace at n. The binding in scope is the innermost xmlns:prefix
// declaration on n or an ancestor: a document may rebind a prefix for a
// subtree, and an attribute only means what the nearest declaration says. A
// prefix the document binds nowhere still accepts the conventional `epub`
// spelling, which documents commonly omit.
func epubOPSBoundAt(n *html.Node, prefix string) bool {
	for cur := n; cur != nil; cur = cur.Parent {
		for _, a := range cur.Attr {
			if !strings.EqualFold(a.Key, "xmlns:"+prefix) {
				continue
			}
			return strings.EqualFold(strings.TrimSpace(a.Val), epubOPSNamespace)
		}
	}
	return prefix == "epub"
}

// epubHasTypeToken reports whether n carries an EPUB structural `type`
// attribute that lists token, resolving the prefix at n.
func epubHasTypeToken(n *html.Node, token string) bool {
	for _, a := range n.Attr {
		prefix, name, ok := strings.Cut(strings.ToLower(a.Key), ":")
		if !ok || name != "type" || !epubOPSBoundAt(n, prefix) {
			continue
		}
		for _, t := range strings.Fields(a.Val) {
			if strings.EqualFold(t, token) {
				return true
			}
		}
	}
	return false
}

// epubLandmarkTOCHrefs returns the hrefs a navigation document's landmarks
// point at for the toc relationship. The link names a separate visible TOC
// page; a toc nav in the document itself is stripped in place instead.
func epubLandmarkTOCHrefs(doc *html.Node) []string {
	var hrefs []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "nav" && epubHasTypeToken(n, "landmarks") {
			collectEPUBAnchorHrefs(n, "toc", &hrefs)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return hrefs
}

// collectEPUBAnchorHrefs appends the href of every anchor under n whose
// EPUB structural type lists token.
func collectEPUBAnchorHrefs(n *html.Node, token string, hrefs *[]string) {
	if n.Type == html.ElementNode && n.Data == "a" && epubHasTypeToken(n, token) {
		if href, ok := epubAttr(n, "href"); ok && href != "" {
			*hrefs = append(*hrefs, href)
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectEPUBAnchorHrefs(c, token, hrefs)
	}
}

// stripEPUBNavTOC removes every table-of-contents nav subtree from a navigation
// document so the rest of the document still reaches the text extractor.
// It also drops the document <head>: appendEPUBChapter extracts <head><title>
// as text, so a nav titled "Table of Contents" would otherwise survive the
// strip as a TOC line.
func stripEPUBNavTOC(doc *html.Node) {
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == html.ElementNode && c.Data == "head" {
				n.RemoveChild(c)
			} else if c.Type == html.ElementNode && c.Data == "nav" &&
				(epubHasTypeToken(c, "toc") || epubAttrHasToken(c, "role", "doc-toc")) {
				n.RemoveChild(c)
			} else {
				walk(c)
			}
			c = next
		}
	}
	walk(doc)
}

// epubAttr returns the first value of the attribute whose name matches key
// case-insensitively.
func epubAttr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

// epubAttrHasToken reports whether any attribute named key lists token among
// its space-separated values.
func epubAttrHasToken(n *html.Node, key, token string) bool {
	for _, a := range n.Attr {
		if !strings.EqualFold(a.Key, key) {
			continue
		}
		for _, t := range strings.Fields(a.Val) {
			if strings.EqualFold(t, token) {
				return true
			}
		}
	}
	return false
}

// hasPropertyToken reports whether an OPF properties attribute lists token.
func hasPropertyToken(properties, token string) bool {
	for _, t := range strings.Fields(properties) {
		if strings.EqualFold(t, token) {
			return true
		}
	}
	return false
}

func readEPUBChapter(r *zip.Reader, dir, href string) (*html.Node, string, string, error) {
	raw, entry, err := readEPUBContentFile(r, dir, href)
	if err != nil || len(raw) == 0 {
		return nil, entry, "", err
	}
	decoded, enc := charset.DecodeToUTF8(raw, "application/xhtml+xml")
	source := epubSpaceEntity.ReplaceAllString(string(decoded), " ")
	source = normalizeEPUBMarkup(source)
	doc, err := html.Parse(strings.NewReader(source))
	return doc, entry, enc, err
}

// epubMediaResolver returns the image resolver for one chapter. src is an image
// reference relative to the chapter's ZIP entry. The entry bytes are stored in
// the run media cache and the caller receives only the reference.
//
// A source that cannot be mapped to a readable manifest image is skipped and
// counted in the shared warning. Cache failures fail the task; a run media
// limit skips the image with a warning instead.
func epubMediaResolver(entries map[string]*zip.File, state *htmlWalkState, chapterEntry string, images map[string]string) func(string) (*entity.MediaRef, bool) {
	chapterDir := path.Dir(chapterEntry)
	return func(src string) (*entity.MediaRef, bool) {
		if state.err != nil {
			return nil, false
		}
		// Inline data URIs keep the shared data-URI path.
		if media.IsDataImageSource(src) {
			return nil, false
		}
		if state.mediaCache == nil {
			state.err = fmt.Errorf("%s media cache is not configured", state.cacheFormat())
			return nil, false
		}
		name, ok := resolveEPUBEntry(chapterDir, src)
		if !ok {
			state.unresolvedImages++
			return nil, false
		}
		// The memo is shared by every chapter: one ZIP entry is read, hashed,
		// and cached once per parse, even when different chapters reference it.
		// A nil value records a source that was already rejected, so repeated
		// references do not re-read it or inflate the warning counters.
		if ref, seen := state.mediaOutput().Lookup("entry:" + name); seen {
			if ref == nil {
				return nil, false
			}
			return ref, true
		}
		mime, ok := images[name]
		if !ok {
			state.unresolvedImages++
			state.mediaOutput().Skip("entry:" + name)
			return nil, false
		}
		entry, ok := entries[name]
		if !ok {
			state.unresolvedImages++
			state.mediaOutput().Skip("entry:" + name)
			return nil, false
		}
		return state.loadEPUBMedia(name, mime, entry)
	}
}

// loadEPUBMedia applies size admission, reads one ZIP entry, and writes it to
// the run media cache. It memoizes both success and failure so a source shared
// by multiple chapters performs the work and records warnings once.
func (s *htmlWalkState) loadEPUBMedia(name, mime string, entry *zip.File) (*entity.MediaRef, bool) {
	maxBytes := media.ImageMaxBytes()
	declared := media.Size(maxBytes + 1)
	if entry.UncompressedSize64 <= uint64(maxBytes) {
		declared = media.Size(entry.UncompressedSize64)
	}
	ref, err := s.mediaOutput().Resolve("entry:"+name, declared, func() (string, []byte, bool) {
		f, err := entry.Open()
		if err != nil {
			s.unresolvedImages++
			return "", nil, false
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
		if err != nil || len(data) == 0 {
			s.unresolvedImages++
			return "", nil, false
		}
		return mime, data, true
	})
	s.err = err
	return ref, ref != nil
}

// A title or description can label a drawing without supplying chapter text.
// Prefer a fallback unless the SVG itself has a text run or foreignObject prose.
func epubSVGHasChapterText(doc *html.Node, chapterEntry string) bool {
	type visit struct {
		node     *html.Node
		inText   bool
		instance bool // a symbol is rendered only when instantiated by use
	}
	pending := []visit{{node: doc}}
	seen := make(map[visit]bool)
	var targets map[string]*html.Node
	for len(pending) > 0 {
		v := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[v] {
			continue
		}
		seen[v] = true
		n := v.node
		switch n.Type {
		case html.TextNode:
			if v.inText && strings.TrimSpace(n.Data) != "" {
				return true
			}
		case html.ElementNode:
			switch n.Data {
			case "title", "desc", "metadata", "defs", "script", "style", "noscript", "template":
				continue
			case "symbol":
				if !v.instance {
					continue
				}
			case "text", "foreignObject":
				v.inText = true
			case "use":
				id := epubSVGUseID(n, chapterEntry)
				if id == "" {
					continue
				}
				if targets == nil {
					targets = epubSVGTargets(doc)
				}
				if target := targets[id]; target != nil {
					pending = append(pending, visit{node: target, inText: v.inText, instance: true})
				}
				continue
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			pending = append(pending, visit{node: child, inText: v.inText})
		}
	}
	return false
}

// SVG 2 href takes precedence over the older xlink:href, even if it is empty.
// A fragment in another ZIP entry belongs to a different SVG document.
func epubSVGUseID(n *html.Node, chapterEntry string) string {
	var href string
	for _, a := range n.Attr {
		if a.Key != "href" {
			continue
		}
		if a.Namespace == "" {
			href = a.Val
			break
		}
		if a.Namespace == "xlink" {
			href = a.Val
		}
	}
	ref, fragment, ok := strings.Cut(strings.TrimSpace(href), "#")
	if !ok || fragment == "" {
		return ""
	}
	if ref != "" {
		if entry, ok := resolveEPUBEntry(path.Dir(chapterEntry), ref); !ok || entry != chapterEntry {
			return ""
		}
	}
	id, err := url.PathUnescape(fragment)
	if err != nil {
		return ""
	}
	return id
}

func epubSVGTargets(doc *html.Node) map[string]*html.Node {
	targets := make(map[string]*html.Node)
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && n.Namespace == "svg" {
			if id, ok := epubAttr(n, "id"); ok && id != "" && targets[id] == nil {
				targets[id] = n
			}
		}
	}
	return targets
}

// appendEPUBChapter keeps continuous chapter prose together, splitting only
// at tables and images. The shared leaf walker preserves their source order.
func appendEPUBChapter(items []map[string]any, doc *html.Node, state *htmlWalkState) []map[string]any {
	var chapter []map[string]any
	for root := doc.FirstChild; root != nil; root = root.NextSibling {
		if root.Type != html.ElementNode {
			continue
		}
		for part := root.FirstChild; part != nil; part = part.NextSibling {
			htmlLeafTextWithState(part, &chapter, "text", true, state)
		}
	}
	start := len(items)
	for _, item := range chapter {
		if item["doc_type_kwd"] != "text" {
			items = append(items, item)
			continue
		}
		text := strings.Join(strings.FieldsFunc(stringValue(item["text"]), isCollapsibleWS), " ")
		if text == "" {
			continue
		}
		if len(items) > start && items[len(items)-1]["doc_type_kwd"] == "text" {
			items[len(items)-1]["text"] = stringValue(items[len(items)-1]["text"]) + " " + text
		} else {
			items = append(items, map[string]any{"text": text, "doc_type_kwd": "text"})
		}
	}
	return items
}

// readEPUBContentFile resolves a spine href (relative to the OPF directory)
// inside the ZIP and returns the item's raw bytes together with the entry name
// it actually opened.
func readEPUBContentFile(r *zip.Reader, opfDir, href string) ([]byte, string, error) {
	// Manifest hrefs are URLs: drop the fragment and decode %-escapes to get
	// the ZIP entry name.
	if i := strings.IndexByte(href, '#'); i >= 0 {
		href = href[:i]
	}
	if unescaped, err := url.PathUnescape(href); err == nil {
		href = unescaped
	}
	// Resolve href relative to the directory containing the OPF.
	// Use path.Join/Dir (slash separator) because ZIP entry paths are always POSIX.
	resolved := path.Join(opfDir, href)

	var lastErr error
	// Try the resolved path first, then raw href.
	for _, name := range []string{resolved, href} {
		if strings.TrimSpace(name) == "" {
			continue
		}
		f, err := r.Open(name)
		if err != nil {
			lastErr = err
			continue
		}
		raw, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			return nil, "", err
		}
		return raw, name, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("empty href")
	}
	return nil, "", lastErr
}

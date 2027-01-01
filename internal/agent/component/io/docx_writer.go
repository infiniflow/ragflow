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

// Package io — DOCX writer (self-implemented OOXML).
//
// All candidate Go DOCX libraries are either AGPL-3 (unipdf,
// unioffice, fumiama-go-docx, baliance-gooxml) or unmaintained
// (tealeg, lytdev). RAGFlow is Apache-2.0, so AGPL-3 is a hard
// "no". We therefore build the DOCX writer from stdlib only:
//
//   - archive/zip    — the DOCX container
//   - text/template  — the dynamic XML parts (document, header, footer)
//   - //go:embed     — the static XML parts (Content_Types, _rels, styles)
//
// The output is a Word-compatible .docx. The XML is intentionally
// minimal: a single font, heading styles, paragraphs, and native tables.
package io

import (
	"archive/zip"
	"bytes"
	"embed"
	"fmt"
	"html"
	"strings"
	"text/template"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	tableast "github.com/yuin/goldmark/extension/ast"
	gmtext "github.com/yuin/goldmark/text"
)

//go:embed templates/content_types.xml
var contentTypesXML []byte

//go:embed templates/rels.xml
var relsXML []byte

//go:embed templates/document_rels.xml.tmpl
//go:embed templates/styles.xml.tmpl
//go:embed templates/document.xml.tmpl
//go:embed templates/numbering.xml.tmpl
//go:embed templates/header.xml.tmpl
//go:embed templates/footer.xml.tmpl
var tmplFS embed.FS

// DOCXOptions is the public contract for the DOCX writer.
type DOCXOptions struct {
	HeaderText     string
	FooterText     string
	WatermarkText  string
	AddPageNumbers bool
	AddTimestamp   bool
	CJKFontFamily  string
	FontSize       int
}

// docModel is the internal render input. It's a small struct so the
// templates can refer to a stable set of fields. The exported
// DOCXOptions and Document flatten into this when the writer is
// invoked.
type docModel struct {
	Lists          []*docxList
	Blocks         []docxBlock
	HeaderText     string
	FooterText     string
	WatermarkText  string
	AddPageNumbers bool
	AddTimestamp   bool
	HasWatermark   bool
	HasHeader      bool
	HasFooter      bool
	FontSize       int
	FontFamily     string
	Timestamp      string
}

type docxBlock struct {
	Lines        []string // Lines in this paragraph, separated by Word line breaks.
	Rows         [][]string
	HeadingLevel int
	List         *docxList
	Indent       int
}

type docxList struct {
	ID      int
	Ordered bool
	Start   int
	Indent  int
}

// tmplFuncs registers the {{xml}} helper used to escape user content
// before it lands in the document body. text/template doesn't have a
// template.HTML type, so we return a string and rely on the template
// engine's {{ }} interpolation (which auto-escapes by default for
// strings — except we're explicitly using a non-default func that
// returns a pre-escaped string).
var tmplFuncs = template.FuncMap{
	"xml": func(s string) string { return html.EscapeString(s) },
	"pt":  func(i int) string { return fmt.Sprintf("%d", i*2) }, // OOXML uses half-points for w:sz
}

// WriteDOCX renders the supplied content to a DOCX byte stream.
//
// Layout strategy (P4):
//
//   - Paragraphs and Markdown tables retain their source order.
//   - The header carries a centered title and (optionally) a VML
//     watermark shape.
//   - The footer carries the footer text and (optionally) a page-number
//     field and a generation timestamp.
//   - Font size / family are applied globally; the per-paragraph
//     elements inherit from styles.xml.
func WriteDOCX(content string, opts DOCXOptions) ([]byte, error) {
	if opts.FontSize <= 0 {
		opts.FontSize = 12
	}
	if opts.CJKFontFamily == "" {
		opts.CJKFontFamily = "Noto Sans CJK SC"
	}

	model := docModel{
		Blocks:         markdownDOCXBlocks(content),
		HeaderText:     opts.HeaderText,
		FooterText:     opts.FooterText,
		WatermarkText:  opts.WatermarkText,
		AddPageNumbers: opts.AddPageNumbers,
		AddTimestamp:   opts.AddTimestamp,
		HasWatermark:   opts.WatermarkText != "",
		HasHeader:      opts.HeaderText != "" || opts.WatermarkText != "",
		HasFooter:      opts.FooterText != "" || opts.AddPageNumbers || opts.AddTimestamp,
		FontSize:       opts.FontSize,
		FontFamily:     opts.CJKFontFamily,
		Timestamp:      nowUTC(),
	}

	for _, block := range model.Blocks {
		if block.List != nil && block.List.ID == 0 {
			block.List.ID = len(model.Lists) + 1
			model.Lists = append(model.Lists, block.List)
		}
	}

	// Pre-parse templates once; FuncMaps are shared.
	docTmpl, err := template.New("document.xml.tmpl").Funcs(tmplFuncs).ParseFS(tmplFS, "templates/document.xml.tmpl")
	if err != nil {
		return nil, fmt.Errorf("DOCX: parse document template: %w", err)
	}
	headerTmpl, err := template.New("header.xml.tmpl").Funcs(tmplFuncs).ParseFS(tmplFS, "templates/header.xml.tmpl")
	if err != nil {
		return nil, fmt.Errorf("DOCX: parse header template: %w", err)
	}
	footerTmpl, err := template.New("footer.xml.tmpl").Funcs(tmplFuncs).ParseFS(tmplFS, "templates/footer.xml.tmpl")
	if err != nil {
		return nil, fmt.Errorf("DOCX: parse footer template: %w", err)
	}
	stylesTmpl, err := template.New("styles.xml.tmpl").Funcs(tmplFuncs).ParseFS(tmplFS, "templates/styles.xml.tmpl")
	if err != nil {
		return nil, fmt.Errorf("DOCX: parse styles template: %w", err)
	}
	docRelsTmpl, err := template.New("document_rels.xml.tmpl").Funcs(tmplFuncs).ParseFS(tmplFS, "templates/document_rels.xml.tmpl")
	if err != nil {
		return nil, fmt.Errorf("DOCX: parse document_rels template: %w", err)
	}

	numberingTmpl, err := template.New("numbering.xml.tmpl").ParseFS(tmplFS, "templates/numbering.xml.tmpl")
	if err != nil {
		return nil, fmt.Errorf("DOCX: parse numbering template: %w", err)
	}

	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)

	// [Content_Types].xml
	if err := writeZipFile(zw, "[Content_Types].xml", contentTypesXML); err != nil {
		return nil, err
	}
	// _rels/.rels
	if err := writeZipFile(zw, "_rels/.rels", relsXML); err != nil {
		return nil, err
	}

	// word/document.xml.rels — relationships for header / footer / styles.
	if err := writeZipTmpl(zw, "word/_rels/document.xml.rels", docRelsTmpl, model); err != nil {
		return nil, err
	}
	if err := writeZipTmpl(zw, "word/numbering.xml", numberingTmpl, model); err != nil {
		return nil, err
	}
	// word/styles.xml
	if err := writeZipTmpl(zw, "word/styles.xml", stylesTmpl, model); err != nil {
		return nil, err
	}
	// word/document.xml
	if err := writeZipTmpl(zw, "word/document.xml", docTmpl, model); err != nil {
		return nil, err
	}
	// word/header1.xml (omitted when no header / watermark requested)
	if model.HasHeader {
		if err := writeZipTmpl(zw, "word/header1.xml", headerTmpl, model); err != nil {
			return nil, err
		}
	}
	// word/footer1.xml (omitted when no footer requested)
	if model.HasFooter {
		if err := writeZipTmpl(zw, "word/footer1.xml", footerTmpl, model); err != nil {
			return nil, err
		}
	}

	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("DOCX: close zip: %w", err)
	}
	return buf.Bytes(), nil
}

func markdownDOCXBlocks(content string) []docxBlock {
	content = normalizeMarkdownTableSeparators(content)
	source := []byte(content)
	document := goldmark.New(goldmark.WithExtensions(extension.Table)).Parser().Parse(gmtext.NewReader(source))
	blocks := docxChildBlocks(document, source)
	if len(blocks) == 0 {
		return []docxBlock{{Lines: []string{""}}}
	}
	return blocks
}

func docxChildBlocks(parent ast.Node, source []byte) []docxBlock {
	var blocks []docxBlock
	for node := parent.FirstChild(); node != nil; node = node.NextSibling() {
		switch n := node.(type) {
		case *ast.Heading:
			blocks = append(blocks, docxBlock{Lines: []string{inlinePDFText(n, source)}, HeadingLevel: n.Level})
		case *ast.List:
			blocks = append(blocks, docxListBlocks(n, source)...)
		case *ast.ListItem, *ast.Blockquote:
			blocks = append(blocks, docxChildBlocks(n, source)...)
		case *ast.CodeBlock:
			blocks = append(blocks, docxBlock{Lines: docxCodeLines(n, source)})
		case *ast.FencedCodeBlock:
			blocks = append(blocks, docxFencedBlocks(n, source)...)
		case *tableast.Table:
			rows := make([][]string, 0, n.ChildCount())
			for row := n.FirstChild(); row != nil; row = row.NextSibling() {
				cells := make([]string, 0, row.ChildCount())
				for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
					cells = append(cells, inlinePDFText(cell, source))
				}
				rows = append(rows, cells)
			}
			blocks = append(blocks, docxBlock{Rows: rows})
		default:
			if text := rawPDFBlockText(n, source); text != "" || node == parent.FirstChild() {
				blocks = append(blocks, docxBlock{Lines: []string{text}})
			}
		}
	}
	return blocks
}

func docxListBlocks(n *ast.List, source []byte) []docxBlock {
	var blocks []docxBlock
	depth := 1
	for ancestor := n.Parent(); ancestor != nil; ancestor = ancestor.Parent() {
		if _, ok := ancestor.(*ast.List); ok {
			depth++
		}
	}
	list := &docxList{Ordered: n.IsOrdered(), Start: max(1, n.Start), Indent: depth * 720}
	for item := n.FirstChild(); item != nil; item = item.NextSibling() {
		children := docxChildBlocks(item, source)
		for i := range children {
			if children[i].Indent == 0 && children[i].Rows == nil {
				children[i].Indent = list.Indent
				if i == 0 {
					children[i].List = list
				}
			}
		}
		blocks = append(blocks, children...)
	}
	return blocks
}

func docxFencedBlocks(n *ast.FencedCodeBlock, source []byte) []docxBlock {
	language := string(n.Language(source))
	if strings.EqualFold(language, "markdown") || strings.EqualFold(language, "md") {
		return markdownDOCXBlocks(rawPDFBlockText(n, source))
	}
	info := ""
	if n.Info != nil {
		info = string(n.Info.Text(source))
	}
	lines := append([]string{"```" + info}, docxCodeLines(n, source)...)
	return []docxBlock{{Lines: append(lines, "```")}}
}

func docxCodeLines(node ast.Node, source []byte) []string {
	segments := node.Lines()
	lines := make([]string, 0, segments.Len())
	for i := 0; i < segments.Len(); i++ {
		segment := segments.At(i)
		lines = append(lines, strings.TrimRight(string(segment.Value(source)), "\r\n"))
	}
	return lines
}

// writeZipFile writes a static []byte payload as a file inside the zip.
func writeZipFile(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return fmt.Errorf("DOCX: create %s: %w", name, err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("DOCX: write %s: %w", name, err)
	}
	return nil
}

// writeZipTmpl executes a template against the model and writes the
// output as a file inside the zip.
func writeZipTmpl(zw *zip.Writer, name string, tmpl *template.Template, model any) error {
	w, err := zw.Create(name)
	if err != nil {
		return fmt.Errorf("DOCX: create %s: %w", name, err)
	}
	if err := tmpl.Execute(w, model); err != nil {
		return fmt.Errorf("DOCX: execute %s: %w", name, err)
	}
	return nil
}

// nowUTC returns a stable timestamp string for footer / watermark
// metadata. Format: "2026-06-03T14:45:06Z" (RFC3339 in UTC).
// The var is package-scoped so tests can override it.
var nowUTC = func() string { return "2026-06-03T00:00:00Z" }

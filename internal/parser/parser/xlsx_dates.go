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

package parser

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xuri/excelize/v2"
)

type xlsxDateFormat struct {
	date  func(time.Time) string
	clock string
}

type xlsxDateFormats struct {
	byStyle  map[int]xlsxDateFormat
	sheets   map[string]string
	archive  func() (*zip.Reader, error)
	date1904 bool
}

func xlsxDateLayout(layout string) xlsxDateFormat {
	return xlsxDateFormat{date: func(dt time.Time) string { return dt.Format(layout) }}
}

const xlsxClockMinutes = "15:04"

// The document language is optional and independent of the server's locale.
func regionalDateFormat(id int, language string) xlsxDateFormat {
	switch id {
	case 32:
		return xlsxDateFormat{clock: xlsxClockMinutes}
	case 33:
		return xlsxDateFormat{clock: time.TimeOnly}
	}
	lang, tag, _ := strings.Cut(language, "-")
	switch lang {
	case "ja":
		return japaneseDateFormat(id)
	case "ko":
		switch id {
		case 28, 29, 51, 54, 58:
			return xlsxDateLayout("01-02")
		}
		return xlsxDateLayout(time.DateOnly)
	case "zh":
		region, _, _ := strings.Cut(tag, "-")
		return chineseDateFormat(id, region)
	}
	return defaultXLSXDateFormat(id)
}

// A zero format means that the ID alone cannot distinguish date from time.
func defaultXLSXDateFormat(id int) xlsxDateFormat {
	switch id {
	case 34, 35, 52, 53, 55, 56:
		return xlsxDateFormat{}
	}
	return xlsxDateLayout(time.DateOnly)
}

func japaneseDateFormat(id int) xlsxDateFormat {
	switch id {
	case 27, 36, 50, 57:
		return xlsxDateFormat{date: japaneseEraDate(false)}
	case 28, 29, 51, 54, 58:
		return xlsxDateFormat{date: japaneseEraDate(true)}
	case 34, 52, 55:
		return xlsxDateLayout("2006年1月")
	case 35, 53, 56:
		return xlsxDateLayout("1月2日")
	}
	return xlsxDateLayout(time.DateOnly)
}

func chineseDateFormat(id int, region string) xlsxDateFormat {
	switch id {
	case 34, 55:
		return xlsxDateFormat{clock: xlsxClockMinutes}
	case 35, 56:
		return xlsxDateFormat{clock: time.TimeOnly}
	}
	switch region {
	case "hant", "tw":
		switch id {
		case 27, 36, 50, 57:
			return xlsxDateFormat{date: rocDate(false)}
		case 28, 29, 51, 54, 58:
			return xlsxDateFormat{date: rocDate(true)}
		case 52:
			return xlsxDateFormat{clock: xlsxClockMinutes}
		case 53:
			return xlsxDateFormat{clock: time.TimeOnly}
		}
	case "hans", "cn":
		switch id {
		case 27, 36, 50, 52, 57:
			return xlsxDateLayout("2006年1月")
		case 28, 29, 51, 53, 54, 58:
			return xlsxDateLayout("1月2日")
		}
	}
	return defaultXLSXDateFormat(id)
}

// Japanese era changes can fall in the middle of a year. These are the
// eras in the Excel date range, newest first.
func japaneseEraDate(long bool) func(time.Time) string {
	return func(dt time.Time) string {
		y, m, d := dt.Date()
		date := y*10000 + int(m)*100 + d
		for _, era := range [...]struct {
			start       int
			short, name string
		}{
			{20190501, "R", "令和"},
			{19890108, "H", "平成"},
			{19261225, "S", "昭和"},
			{19120730, "T", "大正"},
			{18680908, "M", "明治"},
		} {
			if date >= era.start {
				year := y - era.start/10000 + 1
				if long {
					return fmt.Sprintf("%s%d年%d月%d日", era.name, year, m, d)
				}
				return fmt.Sprintf("%s%d.%d.%d", era.short, year, m, d)
			}
		}
		return dt.Format(time.DateOnly)
	}
}

func rocDate(long bool) func(time.Time) string {
	return func(dt time.Time) string {
		y, m, d := dt.Date()
		if y < 1912 {
			return dt.Format(time.DateOnly)
		}
		if long {
			return fmt.Sprintf("%d年%d月%d日", y-1911, m, d)
		}
		return fmt.Sprintf("%d/%d/%d", y-1911, m, d)
	}
}

func collectXLSXCustomFormats(f *excelize.File) map[int]bool {
	if f.Styles.NumFmts == nil {
		return nil
	}
	custom := make(map[int]bool)
	for _, format := range f.Styles.NumFmts.NumFmt {
		if format != nil {
			custom[format.NumFmtID] = true
		}
	}
	return custom
}

func readXLSXLanguage(f *excelize.File) string {
	props, err := f.GetDocProps()
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(props.Language)), "_", "-")
}

// Excelize leaves regional built-ins as serials when no locale is forced.
// Leave explicit format codes to Excelize, even if they reuse a built-in ID.
func collectXLSXDateFormats(f *excelize.File) map[int]xlsxDateFormat {
	if f.Styles == nil || f.Styles.CellXfs == nil {
		return nil
	}
	custom := collectXLSXCustomFormats(f)
	var language string
	var formats map[int]xlsxDateFormat
	for i, style := range f.Styles.CellXfs.Xf {
		if style.NumFmtID == nil || custom[*style.NumFmtID] {
			continue
		}
		id := *style.NumFmtID
		if (27 <= id && id <= 36) || (50 <= id && id <= 58) {
			if formats == nil {
				formats = make(map[int]xlsxDateFormat)
				language = readXLSXLanguage(f)
			}
			formats[i] = regionalDateFormat(id, language)
		}
	}
	return formats
}

func prepareXLSXDates(f *excelize.File, data []byte) (xlsxDateFormats, []string, error) {
	dates := xlsxDateFormats{byStyle: collectXLSXDateFormats(f)}
	if len(dates.byStyle) == 0 {
		return dates, nil, nil
	}
	warnings, err := disambiguateXLSXSheets(f)
	if err != nil {
		return dates, nil, err
	}
	dates.sheets, err = xlsxSheetPaths(f)
	if err != nil {
		return xlsxDateFormats{}, append(warnings, fmt.Sprintf("read XLSX date relationships: %v", err)), nil
	}
	dates.archive = sync.OnceValues(func() (*zip.Reader, error) {
		return zip.NewReader(bytes.NewReader(data), int64(len(data)))
	})
	if props, err := f.GetWorkbookProps(); err == nil && props.Date1904 != nil {
		dates.date1904 = *props.Date1904
	}
	return dates, warnings, nil
}

// Excelize reads rows with EqualFold but SetSheetName uses exact names.
// Rename case variants in memory, reserving names of later sheets too.
func disambiguateXLSXSheets(f *excelize.File) ([]string, error) {
	names := f.GetSheetList()
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		// Identical names share a single Excelize lookup key. Only the existing
		// workbook normalization retry can recover both relationship IDs.
		if seen[name] {
			return nil, fmt.Errorf("duplicate XLSX sheet name %q", name)
		}
		seen[name] = true
	}
	var warnings []string
	for i, name := range names {
		if !containsEqualFold(names[:i], name) {
			continue
		}
		unique := normalizedXLSXSheetName(name, names)
		if err := f.SetSheetName(name, unique); err != nil {
			return nil, err
		}
		names[i] = unique
		warnings = append(warnings, fmt.Sprintf("XLSX normalized sheet name %q to %q", name, unique))
	}
	return warnings, nil
}

type xlsxRelationship struct {
	ID     string `xml:"Id,attr"`
	Type   string `xml:"Type,attr"`
	Target string `xml:"Target,attr"`
}

func xlsxRelationships(dec *xml.Decoder) ([]xlsxRelationship, error) {
	var rels struct {
		Items []xlsxRelationship `xml:"Relationship"`
	}
	if err := dec.Decode(&rels); err != nil {
		return nil, err
	}
	return rels.Items, nil
}

func xlsxWorkbookPart(dec *xml.Decoder) (string, error) {
	rels, err := xlsxRelationships(dec)
	if err != nil {
		return "", err
	}
	for _, rel := range rels {
		if rel.Type == excelize.SourceRelationshipOfficeDocument || rel.Type == excelize.StrictSourceRelationshipOfficeDocument {
			return strings.TrimPrefix(rel.Target, "/"), nil
		}
	}
	return "", fmt.Errorf("missing XLSX workbook relationship")
}

// Resolve worksheet parts by relationship ID, independent of sheet order.
func xlsxSheetPaths(f *excelize.File) (map[string]string, error) {
	decoder := func(name string) *xml.Decoder {
		raw, _ := f.Pkg.Load(name)
		data, _ := raw.([]byte)
		dec := xml.NewDecoder(bytes.NewReader(data))
		dec.CharsetReader = f.CharsetReader
		return dec
	}
	book, err := xlsxWorkbookPart(decoder("_rels/.rels"))
	if err != nil {
		return nil, err
	}
	dir, file := path.Split(book)
	rels, err := xlsxRelationships(decoder(path.Join(dir, "_rels", file+".rels")))
	if err != nil {
		return nil, err
	}
	parts := make(map[string]string)
	for _, part := range rels {
		target := strings.ReplaceAll(part.Target, "\\", "/")
		if !path.IsAbs(target) {
			target = path.Join(dir, target)
		}
		parts[part.ID] = strings.TrimPrefix(path.Clean(target), "/")
	}
	sheets := make(map[string]string)
	for _, sheet := range f.WorkBook.Sheets.Sheet {
		sheets[sheet.Name] = parts[sheet.ID]
	}
	return sheets, nil
}

// Excelize can spill large worksheets to disk. Stream the original ZIP entry
// on a cache miss, regardless of whether merge metadata has been read yet.
func (d xlsxDateFormats) openWorksheet(f *excelize.File, sheet string) (io.ReadCloser, error) {
	name := d.sheets[sheet]
	if name == "" {
		return nil, fmt.Errorf("missing worksheet relationship for %q", sheet)
	}
	if raw, ok := f.Pkg.Load(name); ok {
		if data, ok := raw.([]byte); ok {
			return io.NopCloser(bytes.NewReader(data)), nil
		}
	}
	src, err := d.archive()
	if err != nil {
		return nil, err
	}
	return src.Open(name)
}

func xlsxAttr(el xml.StartElement, name string) string {
	for _, attr := range el.Attr {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

type xlsxColumnStyle struct {
	style  int
	offset int64
}

func parseXLSXColumnStyle(el xml.StartElement) (start, end, style int, ok bool) {
	start, startErr := strconv.Atoi(xlsxAttr(el, "min"))
	end, endErr := strconv.Atoi(xlsxAttr(el, "max"))
	style, styleErr := strconv.Atoi(xlsxAttr(el, "style"))
	ok = startErr == nil && endErr == nil && styleErr == nil &&
		start >= 1 && start <= end && end <= excelize.MaxColumns
	return start, end, style, ok
}

// A segment tree records each range in O(log width) nodes, even when many
// definitions overlap the entire sheet. Its leaves are the used columns.
type xlsxColumnStyleTree []xlsxColumnStyle

func (tree xlsxColumnStyleTree) setRange(start, end int, value xlsxColumnStyle) {
	width := len(tree) / 2
	// Convert the inclusive 1-based range to a half-open range of leaf indices.
	left, right := width+start-1, width+min(end, width)
	for left < right {
		if left%2 == 1 {
			tree[left] = value
			left++
		}
		if right%2 == 1 {
			right--
			tree[right] = value
		}
		left, right = left/2, right/2
	}
}

// Propagate the last XML definition, including an explicit General style.
func (tree xlsxColumnStyleTree) resolve() []xlsxColumnStyle {
	for i := 2; i < len(tree); i++ {
		if tree[i/2].offset > tree[i].offset {
			tree[i] = tree[i/2]
		}
	}
	return tree[len(tree)/2:]
}

// Read column defaults up to sheetData, leaving the decoder ready for rows.
func xlsxColumnStyles(dec *xml.Decoder, rows [][]string) ([]xlsxColumnStyle, error) {
	var tree xlsxColumnStyleTree
	width := -1
	for {
		token, err := dec.RawToken()
		if err != nil {
			return nil, err
		}
		el, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if el.Name.Local == "sheetData" {
			return tree.resolve(), nil
		}
		if el.Name.Local != "col" {
			continue
		}
		start, end, style, ok := parseXLSXColumnStyle(el)
		if !ok {
			continue
		}
		if width < 0 {
			width = 0
			for _, row := range rows {
				width = max(width, len(row))
			}
			width = min(width, excelize.MaxColumns)
		}
		if start > width {
			continue
		}
		if tree == nil {
			tree = make(xlsxColumnStyleTree, 2*width)
		}
		tree.setRange(start, end, xlsxColumnStyle{style: style, offset: dec.InputOffset()})
	}
}

type xlsxDateRow struct {
	index, col int
	cells      []string
	custom     bool
	style      int
}

func (r *xlsxDateRow) begin(el xml.StartElement, rows [][]string) {
	*r = xlsxDateRow{index: r.index + 1}
	if ref := xlsxAttr(el, "r"); ref != "" {
		r.index, _ = strconv.Atoi(ref)
	}
	if r.index > 0 && r.index <= len(rows) {
		r.cells = rows[r.index-1]
	}
	custom := xlsxAttr(el, "customFormat")
	r.custom = custom == "1" || custom == "true"
	if r.custom {
		r.style, _ = strconv.Atoi(xlsxAttr(el, "s"))
	}
}

// An explicit General style (s="0") on a cell or formatted row overrides
// the column default just like any other style.
func (r *xlsxDateRow) cellStyle(el xml.StartElement, columns []xlsxColumnStyle) int {
	if raw := xlsxAttr(el, "s"); raw != "" {
		style, _ := strconv.Atoi(raw)
		return style
	}
	if r.custom {
		return r.style
	}
	if r.col <= len(columns) {
		return columns[r.col-1].style
	}
	return 0
}

func (r *xlsxDateRow) formatCell(el xml.StartElement, dates xlsxDateFormats, columns []xlsxColumnStyle) {
	r.col++
	if ref := xlsxAttr(el, "r"); ref != "" {
		r.col, _, _ = excelize.CellNameToCoordinates(ref)
	}
	if r.col < 1 || r.col > len(r.cells) || r.cells[r.col-1] == "" {
		return
	}
	if kind := xlsxAttr(el, "t"); kind != "" && kind != "n" {
		return
	}
	if format, ok := dates.byStyle[r.cellStyle(el, columns)]; ok {
		r.cells[r.col-1] = dates.formatSerial(r.cells[r.col-1], format)
	}
}

// GetRows drops cell types. Scan the worksheet once, since calling
// GetCellType for each candidate scans the row repeatedly on wide sheets.
func (d xlsxDateFormats) apply(f *excelize.File, sheet string, rows [][]string) error {
	if len(d.byStyle) == 0 {
		return nil
	}
	part, err := d.openWorksheet(f, sheet)
	if err != nil {
		return err
	}
	defer part.Close()
	dec := xml.NewDecoder(part)
	dec.CharsetReader = f.CharsetReader
	columnStyles, err := xlsxColumnStyles(dec, rows)
	if err != nil {
		return err
	}
	var row xlsxDateRow
	for {
		token, err := dec.RawToken()
		if err != nil {
			return err
		}
		switch el := token.(type) {
		case xml.EndElement:
			if el.Name.Local == "sheetData" {
				return nil
			}
		case xml.StartElement:
			switch el.Name.Local {
			case "row":
				row.begin(el, rows)
			case "c":
				row.formatCell(el, d, columnStyles)
			}
		}
	}
}

func (d xlsxDateFormats) formatSerial(value string, format xlsxDateFormat) string {
	// Use the first day outside Excel's range to include the entire last day.
	limit := 2958466.0
	if d.date1904 {
		limit -= 1462
	}
	serial, err := strconv.ParseFloat(value, 64)
	if err != nil || !(serial >= 0 && serial < limit) {
		return value
	}
	// Excelize can round a fractional second into the next calendar day.
	if format.date != nil {
		serial = math.Trunc(serial)
	}
	dt, err := excelize.ExcelDateToTime(serial, d.date1904)
	if err != nil {
		return value
	}
	if format.date != nil {
		return format.date(dt)
	}
	dt = dt.Round(time.Second)
	if dt.Year() > 9999 {
		// Excelize can round an in-range fraction up to the next midnight.
		dt = time.Date(9999, time.December, 31, 23, 59, 59, 0, time.UTC)
	}
	if format.clock != "" {
		return dt.Format(format.clock)
	}
	switch {
	case serial < 1:
		return dt.Format(time.TimeOnly)
	case serial == float64(int(serial)):
		return dt.Format(time.DateOnly)
	default:
		return dt.Format(time.DateTime)
	}
}

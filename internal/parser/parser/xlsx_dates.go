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
	"bytes"
	"encoding/xml"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

type xlsxDateFormat func(time.Time) string

type xlsxDateFormats struct {
	byStyle  map[int]xlsxDateFormat
	sheets   map[string]string
	date1904 bool
}

func xlsxDateLayout(layout string) xlsxDateFormat {
	return func(dt time.Time) string { return dt.Format(layout) }
}

// The document language is optional and independent of the server's locale.
// A nil formatter means that the ID alone cannot distinguish date from time.
func regionalDateFormat(id int, language string) xlsxDateFormat {
	const minutes = "15:04"
	switch id {
	case 32:
		return xlsxDateLayout(minutes)
	case 33:
		return xlsxDateLayout(time.TimeOnly)
	}
	lang, tag, _ := strings.Cut(language, "-")
	region, _, _ := strings.Cut(tag, "-")
	switch lang {
	case "ja":
		switch id {
		case 27, 36, 50, 57:
			return japaneseEraDate(false)
		case 28, 29, 51, 54, 58:
			return japaneseEraDate(true)
		case 34, 52, 55:
			return xlsxDateLayout("2006年1月")
		case 35, 53, 56:
			return xlsxDateLayout("1月2日")
		}
		return xlsxDateLayout(time.DateOnly)
	case "ko":
		switch id {
		case 28, 29, 51, 54, 58:
			return xlsxDateLayout("01-02")
		}
		return xlsxDateLayout(time.DateOnly)
	case "zh":
		switch id {
		case 34, 55:
			return xlsxDateLayout(minutes)
		case 35, 56:
			return xlsxDateLayout(time.TimeOnly)
		}
		switch region {
		case "hant", "tw":
			switch id {
			case 27, 36, 50, 57:
				return rocDate(false)
			case 28, 29, 51, 54, 58:
				return rocDate(true)
			case 52:
				return xlsxDateLayout(minutes)
			case 53:
				return xlsxDateLayout(time.TimeOnly)
			}
		case "hans", "cn":
			switch id {
			case 27, 36, 50, 52, 57:
				return xlsxDateLayout("2006年1月")
			case 28, 29, 51, 53, 54, 58:
				return xlsxDateLayout("1月2日")
			}
		}
	}
	switch id {
	case 34, 35, 52, 53, 55, 56:
		return nil
	}
	return xlsxDateLayout(time.DateOnly)
}

// Japanese era changes can fall in the middle of a year. These are the
// eras in the Excel date range, newest first.
func japaneseEraDate(long bool) xlsxDateFormat {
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

func rocDate(long bool) xlsxDateFormat {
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

// Excelize leaves regional built-ins as serials when no locale is forced.
// Only handle those styles, leaving explicit format codes to Excelize.
func readXLSXDateFormats(f *excelize.File) xlsxDateFormats {
	var dates xlsxDateFormats
	if f.Styles == nil || f.Styles.CellXfs == nil {
		return dates
	}
	custom := make(map[int]bool)
	if f.Styles.NumFmts != nil {
		for _, format := range f.Styles.NumFmts.NumFmt {
			if format != nil {
				custom[format.NumFmtID] = true
			}
		}
	}
	var language string
	dates.byStyle = make(map[int]xlsxDateFormat)
	for i, style := range f.Styles.CellXfs.Xf {
		if style.NumFmtID == nil || custom[*style.NumFmtID] {
			continue
		}
		id := *style.NumFmtID
		if (27 <= id && id <= 36) || (50 <= id && id <= 58) {
			if len(dates.byStyle) == 0 {
				if props, err := f.GetDocProps(); err == nil {
					language = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(props.Language)), "_", "-")
				}
			}
			dates.byStyle[i] = regionalDateFormat(id, language)
		}
	}
	if len(dates.byStyle) == 0 {
		return dates
	}
	dates.sheets = xlsxSheetPaths(f)
	if props, err := f.GetWorkbookProps(); err == nil && props.Date1904 != nil {
		dates.date1904 = *props.Date1904
	}
	return dates
}

// Resolve sheet names through the workbook relationships. Sheet IDs and
// worksheet part numbers need not match after sheets have been moved or deleted.
func xlsxSheetPaths(f *excelize.File) map[string]string {
	type relationship struct {
		ID     string `xml:"Id,attr"`
		Type   string `xml:"Type,attr"`
		Target string `xml:"Target,attr"`
	}
	readRels := func(name string) []relationship {
		var rels struct {
			Items []relationship `xml:"Relationship"`
		}
		if xlsxPartDecoder(f, name).Decode(&rels) != nil {
			return nil
		}
		return rels.Items
	}
	for _, rel := range readRels("_rels/.rels") {
		if rel.Type != excelize.SourceRelationshipOfficeDocument && rel.Type != excelize.StrictSourceRelationshipOfficeDocument {
			continue
		}
		dir, file := path.Split(strings.TrimPrefix(rel.Target, "/"))
		parts := make(map[string]string)
		for _, part := range readRels(path.Join(dir, "_rels", file+".rels")) {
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
		return sheets
	}
	return nil
}

func xlsxPartDecoder(f *excelize.File, name string) *xml.Decoder {
	raw, _ := f.Pkg.Load(name)
	data, _ := raw.([]byte)
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = f.CharsetReader
	return dec
}

func xlsxAttr(el xml.StartElement, name string) string {
	for _, attr := range el.Attr {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

// GetRows drops cell types. Scan the cached worksheet once, since calling
// GetCellType for each candidate scans the row repeatedly on wide sheets.
func (d xlsxDateFormats) apply(f *excelize.File, sheet string, rows [][]string) error {
	if len(d.byStyle) == 0 {
		return nil
	}
	dec := xlsxPartDecoder(f, d.sheets[sheet])
	var row, col, rowStyle int
	var cells []string
	for {
		token, err := dec.RawToken()
		if err != nil {
			return err
		}
		if end, ok := token.(xml.EndElement); ok && end.Name.Local == "sheetData" {
			return nil
		}
		el, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch el.Name.Local {
		case "row":
			row++
			col = 0
			if ref := xlsxAttr(el, "r"); ref != "" {
				row, _ = strconv.Atoi(ref)
			}
			rowStyle = 0
			if custom := xlsxAttr(el, "customFormat"); custom == "1" || custom == "true" {
				rowStyle, _ = strconv.Atoi(xlsxAttr(el, "s"))
			}
			cells = nil
			if row > 0 && row <= len(rows) {
				cells = rows[row-1]
			}
		case "c":
			col++
			if ref := xlsxAttr(el, "r"); ref != "" {
				col, _, _ = excelize.CellNameToCoordinates(ref)
			}
			if col < 1 || col > len(cells) || cells[col-1] == "" {
				continue
			}
			if kind := xlsxAttr(el, "t"); kind != "" && kind != "n" {
				continue
			}
			// A column default applies to unallocated cells. An existing cell can
			// override its row format with an explicit style, including style 0.
			style := rowStyle
			if raw := xlsxAttr(el, "s"); raw != "" {
				style, _ = strconv.Atoi(raw)
			}
			if format, ok := d.byStyle[style]; ok {
				cells[col-1] = d.formatSerial(cells[col-1], format)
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
	dt, err := excelize.ExcelDateToTime(serial, d.date1904)
	if err != nil {
		return value
	}
	dt = dt.Round(time.Second)
	if dt.Year() > 9999 {
		// Excelize can round an in-range fraction up to the next midnight.
		dt = time.Date(9999, time.December, 31, 23, 59, 59, 0, time.UTC)
	}
	if format != nil {
		return format(dt)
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

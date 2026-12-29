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
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"unicode/utf16"

	"github.com/richardlehane/mscfb"
)

const (
	biff8MaxWorkbookBytes  = 256 << 20
	biff8MaxMergesPerSheet = 65536
)

var errBIFF8InvalidSheetStream = errors.New("invalid worksheet substream offset")

type biff8MergeRange struct {
	Row1, Row2, Col1, Col2 int
}

type biff8WorksheetMeta struct {
	name   string
	index  int // 1-based worksheet tab order
	offset int64
}

func biff8WorkbookStream(data []byte) (*mscfb.File, error) {
	r, err := mscfb.New(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("xls: open compound file: %w", err)
	}
	var workbook *mscfb.File
	// Match the cell reader: prefer root streams, then the Workbook name.
findWorkbook:
	for _, rootOnly := range []bool{true, false} {
		for _, name := range []string{"Workbook", "Book"} {
			for _, f := range r.File {
				if f.Name == name && (!rootOnly || len(f.Path) == 0) && !f.FileInfo().IsDir() {
					workbook = f
					break findWorkbook
				}
			}
		}
	}
	if workbook == nil {
		return nil, fmt.Errorf("xls: compound file has no Workbook stream")
	}
	if workbook.Size <= 0 || workbook.Size > biff8MaxWorkbookBytes {
		return nil, fmt.Errorf("xls: Workbook stream size %d is out of range", workbook.Size)
	}
	return workbook, nil
}

type biff8Cursor struct {
	reader  *bufio.Reader
	payload []byte
	offset  int64
}

func newBIFF8Cursor(reader io.Reader) *biff8Cursor {
	return &biff8Cursor{reader: bufio.NewReaderSize(reader, 32<<10)}
}

func (c *biff8Cursor) next() (uint16, []byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(c.reader, header[:]); err != nil {
		return 0, nil, err
	}
	size := int(binary.LittleEndian.Uint16(header[2:]))
	if cap(c.payload) < size {
		c.payload = make([]byte, size)
	}
	c.payload = c.payload[:size]
	if _, err := io.ReadFull(c.reader, c.payload); err != nil {
		return 0, nil, err
	}
	c.offset += int64(len(header) + size)
	return binary.LittleEndian.Uint16(header[:]), c.payload, nil
}

func biff8ParseMerges(data []byte) []biff8MergeRange {
	if len(data) < 2 {
		return nil
	}
	n := int(binary.LittleEndian.Uint16(data[0:2]))
	if n <= 0 || n > 4096 {
		return nil
	}
	out := make([]biff8MergeRange, 0, n)
	for i := 0; i < n; i++ {
		off := 2 + i*8
		if off+8 > len(data) {
			break
		}
		out = append(out, biff8MergeRange{
			Row1: int(binary.LittleEndian.Uint16(data[off : off+2])),
			Row2: int(binary.LittleEndian.Uint16(data[off+2 : off+4])),
			Col1: int(binary.LittleEndian.Uint16(data[off+4 : off+6])),
			Col2: int(binary.LittleEndian.Uint16(data[off+6 : off+8])),
		})
	}
	return out
}

func biff8ParseSheetName(data []byte) string {
	if len(data) < 8 {
		return ""
	}
	cch := int(data[6])
	flags := data[7]
	if cch <= 0 {
		return ""
	}
	nameLen := cch
	if flags&1 != 0 {
		nameLen = cch * 2
	}
	if 8+nameLen > len(data) {
		return ""
	}
	raw := data[8 : 8+nameLen]
	if flags&1 != 0 {
		chars := make([]uint16, len(raw)/2)
		for i := range chars {
			chars[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
		}
		return string(utf16.Decode(chars))
	}
	chars := make([]uint16, len(raw))
	for i, char := range raw {
		chars[i] = uint16(char)
	}
	return string(utf16.Decode(chars))
}

// biff8ForEachWorksheet scans the BIFF8 workbook globals substream for
// worksheet BOUNDSHEET (0x0085) entries and visits each worksheet substream in
// stream order (avoiding backward CFB sector seeks). When a worksheet's
// substream offset is invalid or cannot be sought, visit receives cursor == nil
// and a non-nil streamErr.
func biff8ForEachWorksheet(
	ctx context.Context,
	workbook *mscfb.File,
	visit func(sheet biff8WorksheetMeta, total int, cursor *biff8Cursor, streamErr error),
) error {
	var sheets []biff8WorksheetMeta
	var substreams []int64
	globals := newBIFF8Cursor(workbook)
	for ctx.Err() == nil {
		typ, payload, err := globals.next()
		if err != nil {
			return err
		}
		if typ == 0x000a { // EOF ends the globals substream.
			break
		}
		if typ == 0x0085 && len(payload) >= 8 { // BOUNDSHEET
			offset := int64(binary.LittleEndian.Uint32(payload[:4]))
			substreams = append(substreams, offset)
			if payload[5] == 0 { // Worksheets only, in tab order.
				sheets = append(sheets, biff8WorksheetMeta{
					name:   biff8ParseSheetName(payload),
					index:  len(sheets) + 1,
					offset: offset,
				})
			}
		}
	}
	if len(sheets) == 0 || ctx.Err() != nil {
		return nil
	}
	slices.Sort(substreams)
	substreams = slices.Compact(substreams)
	// Compound-file seeks follow the sector chain. Read sheets in stream order;
	// callers restore tab order via sheet.index.
	slices.SortStableFunc(sheets, func(a, b biff8WorksheetMeta) int { return cmp.Compare(a.offset, b.offset) })
	seenOffsets := make(map[int64]bool, len(sheets))
	for _, sheet := range sheets {
		if ctx.Err() != nil {
			break
		}
		if sheet.offset < globals.offset || sheet.offset >= workbook.Size || seenOffsets[sheet.offset] {
			visit(sheet, len(sheets), nil, errBIFF8InvalidSheetStream)
			continue
		}
		seenOffsets[sheet.offset] = true
		end := workbook.Size
		start, _ := slices.BinarySearch(substreams, sheet.offset)
		if start+1 < len(substreams) {
			end = min(end, substreams[start+1])
		}
		if _, err := workbook.Seek(sheet.offset, io.SeekStart); err != nil {
			visit(sheet, len(sheets), nil, err)
			continue
		}
		cursor := newBIFF8Cursor(io.LimitReader(workbook, end-sheet.offset))
		visit(sheet, len(sheets), cursor, nil)
	}
	return nil
}

// biff8ReadWorksheetMerges scans a BIFF8 workbook's worksheet substreams for
// MERGEDCELLS (0x00E5) records and returns 1-based mergeRange slices indexed
// by worksheet tab order (matching go-excel-reader's NextSheet order).
// Best-effort: returns nil on unreadable or non-BIFF8 streams.
func biff8ReadWorksheetMerges(ctx context.Context, data []byte) [][]mergeRange {
	workbook, err := biff8WorkbookStream(data)
	if err != nil {
		return nil
	}
	var mergesBySheet [][]mergeRange
	if err := biff8ForEachWorksheet(ctx, workbook, func(sheet biff8WorksheetMeta, total int, cursor *biff8Cursor, streamErr error) {
		if mergesBySheet == nil {
			mergesBySheet = make([][]mergeRange, total)
		}
		if streamErr != nil || cursor == nil {
			return
		}
		mergesBySheet[sheet.index-1] = biff8ReadSubstreamMerges(ctx, cursor)
	}); err != nil {
		return nil
	}
	return mergesBySheet
}

func biff8ReadSubstreamMerges(ctx context.Context, cursor *biff8Cursor) []mergeRange {
	typ, payload, err := cursor.next()
	if err != nil || typ != 0x0809 || len(payload) < 4 || binary.LittleEndian.Uint16(payload[2:4]) != 0x0010 {
		return nil
	}
	var ranges []mergeRange
	depth := 1
	for ctx.Err() == nil {
		typ, payload, err := cursor.next()
		if err != nil {
			break
		}
		if typ == 0x0809 { // BOF
			depth++
			continue
		}
		if typ == 0x000a { // EOF
			depth--
			if depth <= 0 {
				break
			}
			continue
		}
		if depth != 1 || typ != 0x00e5 { // MERGEDCELLS
			continue
		}
		for _, m := range biff8ParseMerges(payload) {
			if m.Row1 > m.Row2 || m.Col1 > m.Col2 || (m.Row1 == m.Row2 && m.Col1 == m.Col2) {
				continue
			}
			if len(ranges) >= biff8MaxMergesPerSheet {
				return ranges
			}
			ranges = append(ranges, mergeRange{
				sr: m.Row1 + 1,
				sc: m.Col1 + 1,
				er: m.Row2 + 1,
				ec: m.Col2 + 1,
			})
		}
	}
	return ranges
}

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
	"encoding/binary"
	"strings"
	"unicode/utf16"

	"github.com/richardlehane/mscfb"
)

// cfbDirEntrySize is the size of a compound file directory entry. Sectors are
// at least 512 bytes, so entries are always aligned to it.
const cfbDirEntrySize = 128

// NormalizeXLSStreamNames returns a compound file whose workbook stream is
// spelled "Workbook" or "Book". Compound file names are case-insensitive
// (MS-CFB 2.6.4) and some report generators write "WORKBOOK" or "BOOK", but
// go-excel-reader compares them exactly and reports that there is no workbook.
//
// The input is never modified. It is returned as is unless its root storage
// has a workbook stream in another case only, and is copied otherwise.
func NormalizeXLSStreamNames(data []byte) []byte {
	r, err := mscfb.New(bytes.NewReader(data))
	if err != nil {
		return data
	}
	found := false
	for _, f := range r.File {
		if len(f.Path) != 0 || f.FileInfo().IsDir() {
			continue
		}
		name, ok := xlsStreamName(f.Name)
		if ok && name == f.Name {
			return data
		}
		found = found || ok
	}
	if !found {
		return data
	}

	normalized := bytes.Clone(data)
	for off := cfbDirEntrySize; off+cfbDirEntrySize <= len(normalized); off += cfbDirEntrySize {
		renameXLSStreamEntry(normalized[off : off+cfbDirEntrySize])
	}
	return normalized
}

// xlsStreamName returns the usual spelling of a workbook stream name.
func xlsStreamName(name string) (string, bool) {
	for _, want := range []string{"Workbook", "Book"} {
		if strings.EqualFold(name, want) {
			return want, true
		}
	}
	return "", false
}

// renameXLSStreamEntry rewrites the name of a directory entry that describes a
// workbook stream. Only the case changes, so the entry keeps its length and
// its place in the directory tree.
func renameXLSStreamEntry(entry []byte) {
	const nameLengthOffset, typeOffset, streamType = 64, 66, 2
	size := int(binary.LittleEndian.Uint16(entry[nameLengthOffset:])) - 2 // without the terminator
	if entry[typeOffset] != streamType || size <= 0 || size > nameLengthOffset-2 || size%2 != 0 {
		return
	}
	units := make([]uint16, size/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(entry[2*i:])
	}
	name, ok := xlsStreamName(string(utf16.Decode(units)))
	if !ok {
		return
	}
	for i, unit := range utf16.Encode([]rune(name)) {
		binary.LittleEndian.PutUint16(entry[2*i:], unit)
	}
}

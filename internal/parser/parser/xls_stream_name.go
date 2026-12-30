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
	"slices"
	"strings"
	"unicode/utf16"
)

// Layout of a compound file (MS-CFB 2.2, 2.6.1).
const (
	cfbHeaderSize        = 512
	cfbHeaderFATSectors  = 109 // FAT sector numbers held by the header itself
	cfbDirEntrySize      = 128
	cfbDirNameLength     = 64
	cfbDirObjectType     = 66
	cfbDirLeftSibling    = 68
	cfbDirRightSibling   = 72
	cfbDirChild          = 76
	cfbObjectTypeStream  = 2
	cfbHeaderSectorShift = 30
	cfbHeaderDirectory   = 48
	cfbHeaderDIFAT       = 68
	cfbHeaderFATList     = 76
)

// xlsStreamNames are the usual names of a workbook stream, in the order in
// which readers look for them.
var xlsStreamNames = []string{"Workbook", "Book"}

// isXLSStreamName reports whether name is a workbook stream name in any case.
func isXLSStreamName(name string) bool {
	return slices.ContainsFunc(xlsStreamNames, func(want string) bool {
		return strings.EqualFold(name, want)
	})
}

// NormalizeXLSStreamNames returns a compound file whose workbook stream is
// spelled "Workbook" or "Book". Compound file names are case-insensitive
// (MS-CFB 2.6.4) and some report generators write "WORKBOOK" or "BOOK", but
// go-excel-reader compares them exactly and reports that there is no workbook.
//
// The input is never modified. It is returned as is unless the workbook stream
// of its root storage is spelled in another case. Otherwise a copy is returned
// that differs only in the name of that one directory entry.
func NormalizeXLSStreamNames(data []byte) []byte {
	entries := cfbRootEntries(data)
	for _, want := range xlsStreamNames {
		found := -1
		for _, off := range entries {
			name := cfbStreamName(data[off : off+cfbDirEntrySize])
			if name == want {
				return data
			}
			if strings.EqualFold(name, want) {
				found = off
			}
		}
		if found >= 0 {
			normalized := bytes.Clone(data)
			for i, unit := range utf16.Encode([]rune(want)) {
				binary.LittleEndian.PutUint16(normalized[found+2*i:], unit)
			}
			return normalized
		}
	}
	return data
}

// cfbStreamName returns the name in a directory entry, or "" if the entry does
// not describe a stream.
func cfbStreamName(entry []byte) string {
	size := int(binary.LittleEndian.Uint16(entry[cfbDirNameLength:])) - 2 // without the terminator
	if entry[cfbDirObjectType] != cfbObjectTypeStream || size <= 0 || size > cfbDirNameLength-2 {
		return ""
	}
	units := make([]uint16, size/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(entry[2*i:])
	}
	return string(utf16.Decode(units))
}

// cfbRootEntries returns the offsets of the directory entries directly inside
// the root storage. mscfb and go-excel-reader walk the same tree, but neither
// tells where in the file an entry is stored.
func cfbRootEntries(data []byte) []int {
	entries := cfbDirectoryEntries(data)
	if len(entries) == 0 {
		return nil
	}
	link := func(off, field int) uint32 {
		return binary.LittleEndian.Uint32(data[off+field:])
	}
	var root []int
	seen := make(map[uint32]bool)
	pending := []uint32{link(entries[0], cfbDirChild)}
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if uint64(id) >= uint64(len(entries)) || seen[id] {
			continue // no sibling, or a damaged tree
		}
		seen[id] = true
		off := entries[id]
		root = append(root, off)
		pending = append(pending, link(off, cfbDirLeftSibling), link(off, cfbDirRightSibling))
	}
	return root
}

// cfbDirectoryEntries returns the offset of every directory entry, indexed by
// stream ID, by following the directory's sector chain.
func cfbDirectoryEntries(data []byte) []int {
	if len(data) < cfbHeaderSize {
		return nil
	}
	shift := binary.LittleEndian.Uint16(data[cfbHeaderSectorShift:])
	if shift != 9 && shift != 12 {
		return nil
	}
	c := cfbSectors{data: data, size: 1 << shift}

	var entries []int
	sector := binary.LittleEndian.Uint32(data[cfbHeaderDirectory:])
	// A damaged chain can loop, but never holds more sectors than the file.
	for range len(data) / c.size {
		start, ok := c.offset(sector)
		if !ok {
			break
		}
		for off := start; off < start+c.size; off += cfbDirEntrySize {
			entries = append(entries, off)
		}
		if sector, ok = c.next(sector); !ok {
			break
		}
	}
	return entries
}

// cfbSectors gives access to the sectors of a compound file.
type cfbSectors struct {
	data []byte
	size int
}

// offset returns where a sector starts. It reports false for the markers that
// end a chain and for sectors outside the file.
func (c cfbSectors) offset(sector uint32) (int, bool) {
	off := (int64(sector) + 1) * int64(c.size)
	return int(off), off+int64(c.size) <= int64(len(c.data))
}

// value returns the 32-bit number at the given index of a sector.
func (c cfbSectors) value(sector uint32, index int) (uint32, bool) {
	off, ok := c.offset(sector)
	if !ok {
		return 0, false
	}
	return binary.LittleEndian.Uint32(c.data[off+4*index:]), true
}

// next returns the sector that follows the given one in its chain.
func (c cfbSectors) next(sector uint32) (uint32, bool) {
	perSector := c.size / 4
	fatSector, ok := c.fatSector(int(sector) / perSector)
	if !ok {
		return 0, false
	}
	return c.value(fatSector, int(sector)%perSector)
}

// fatSector returns the sector that holds the given part of the FAT. The header
// lists the first ones and a chain of DIFAT sectors lists the rest, with the
// last number in each DIFAT sector pointing to the next one.
func (c cfbSectors) fatSector(index int) (uint32, bool) {
	if index < cfbHeaderFATSectors {
		return binary.LittleEndian.Uint32(c.data[cfbHeaderFATList+4*index:]), true
	}
	index -= cfbHeaderFATSectors
	last := c.size/4 - 1
	difat, ok := binary.LittleEndian.Uint32(c.data[cfbHeaderDIFAT:]), true
	for ; ok && index >= last; index -= last {
		difat, ok = c.value(difat, last)
	}
	if !ok {
		return 0, false
	}
	return c.value(difat, index)
}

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

package io

import (
	"bytes"
	"strconv"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestWriteXLSX_LongIntegerPrecision(t *testing.T) {
	content := "| Order | Amount |\n| --- | --- |\n" +
		"| 9007199254740992 | 123456789012345 |\n" +
		"| 9007199254740993 | 1000000000000000 |\n" +
		"| -9,007,199,254,740,993 | 125 |\n" +
		"| 9223372036854770000 | 250 |\n"
	data, err := WriteXLSX(content, XLSXOptions{})
	if err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()

	for _, tc := range []struct {
		cell, value string
		text        bool
	}{
		{"A2", "9007199254740992", true},
		{"A3", "9007199254740993", true},
		{"A4", "-9,007,199,254,740,993", true},
		{"A5", "9223372036854770000", true},
		{"B2", "123456789012345", strconv.IntSize == 32},
		{"B3", "1000000000000000", strconv.IntSize == 32},
		{"B4", "125", false},
	} {
		value, err := book.GetCellValue("Table_1", tc.cell, excelize.Options{RawCellValue: true})
		if err != nil || value != tc.value {
			t.Errorf("%s value = %q, %v; want %q", tc.cell, value, err, tc.value)
		}
		kind, err := book.GetCellType("Table_1", tc.cell)
		isText := kind == excelize.CellTypeSharedString || kind == excelize.CellTypeInlineString
		if err != nil || isText != tc.text {
			t.Errorf("%s type = %v, %v; want text=%t", tc.cell, kind, err, tc.text)
		}
	}
}

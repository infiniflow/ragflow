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
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"ragflow/internal/common"
)

func TestXLSXParser_ParseWithResult_InvalidXLSXHandled(t *testing.T) {
	res := (&XLSXParser{}).ParseWithResult(t.Context(), "sample.xlsx", []byte("not a valid xlsx"))
	if res.Err == nil {
		t.Fatal("expected error for invalid xlsx, got nil")
	}
}

func TestXLSParser_ParseWithResult_InvalidXLSHandled(t *testing.T) {
	res := (&XLSParser{}).ParseWithResult(t.Context(), "sample.xls", []byte("not a valid xls"))
	if res.Err == nil {
		t.Fatal("expected error for invalid xls, got nil")
	}
}

func TestCSVParser_ParseWithResult_DefaultCSVBehavior(t *testing.T) {
	res := (&CSVParser{}).ParseWithResult(t.Context(), "sample.csv", []byte("a,b\n1,2"))
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if got, want := res.Produced(), true; got != want {
		t.Fatalf("produced = %t, want %t", got, want)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON items = %d, want one HTML table item", len(res.JSON))
	}
	if res.JSON[0].ToMap()["doc_type_kwd"] != "table" {
		t.Fatalf("JSON item = %#v; want a table item", res.JSON[0])
	}
}

func TestSpreadsheetParserWarnsForDeprecatedChunkRows(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	originalLogger := common.Logger
	common.Logger = zap.New(core)
	t.Cleanup(func() { common.Logger = originalLogger })

	p := NewCSVParser()
	p.ConfigureFromSetup(map[string]any{"chunk_rows": 32})
	if logs.FilterMessage("spreadsheet parser ignored deprecated chunk_rows; configure row merging on the chunker").Len() != 1 {
		t.Fatalf("logs = %v, want deprecated chunk_rows warning", logs.All())
	}
}

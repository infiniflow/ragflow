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

//go:build cgo

package infnative

import (
	"context"
	"image"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// injectedTableBuilder is a sentinel builder used to verify that
// NativeAnalyzer.Table() returns the builder injected at construction rather
// than a hard-coded 6-class builder. It is observable via BuildTable's
// returned Caption.
type injectedTableBuilder struct{}

func (injectedTableBuilder) BuildTable(_ context.Context, _ float64, _ image.Image, _ doctype.TableMatch, _ []doctype.TextBox) doctype.TableItem {
	return doctype.TableItem{Caption: "injected"}
}

// TestTableReturnsInjectedBuilder is the RED test for the builder-injection
// contract (decision 2, approach B): a NativeAnalyzer holds its TableBuilder
// and Table() returns that exact builder. Today Table() hard-codes
// NewDeepDocTableBuilder(a), so an injected builder is impossible and this
// test cannot even compile (no `table` field). This is the normal RED shape
// for adding a struct field + changing a constructor contract.
func TestTableReturnsInjectedBuilder(t *testing.T) {
	a := &NativeAnalyzer{table: injectedTableBuilder{}}

	got := a.Table()
	item := got.BuildTable(context.Background(), 1,
		image.NewRGBA(image.Rect(0, 0, 10, 10)),
		doctype.TableMatch{Region: pdf.DLARegion{X0: 0, Y0: 0, X1: 10, Y1: 10}}, nil)

	if item.Caption != "injected" {
		t.Fatalf("Table() returned %T, not the injected builder (Caption=%q)", got, item.Caption)
	}
}

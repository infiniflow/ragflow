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

package pdfium

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
)

func TestPageSizesKeepsValidRequestedPages(t *testing.T) {
	data, err := os.ReadFile("testdata/page_sizes.pdf")
	if err != nil {
		t.Fatal(err)
	}
	sizes, count, err := PageSizes(t.Context(), data, []int{2, 99, 0, 2})
	if err == nil {
		t.Fatal("expected invalid page error")
	}
	want := map[int][2]float64{0: {595.5, 842}, 2: {300, 400}}
	if count != 3 || !reflect.DeepEqual(sizes, want) {
		t.Fatalf("count=%d sizes=%v", count, sizes)
	}
}

func TestPageSizesHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := PageSizes(ctx, []byte("%PDF-1.4"), []int{0})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
}

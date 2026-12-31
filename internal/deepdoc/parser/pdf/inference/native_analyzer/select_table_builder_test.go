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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ragflow/internal/deepdoc/native"
)

func TestSelectTableBuilder(t *testing.T) {
	t.Cleanup(func() { tableBuilder = TableBuilderDeepDoc })
	dir := t.TempDir()
	for _, name := range []string{"", TableBuilderDeepDoc, "vendor_d"} {
		tableBuilder = TableBuilderLynxTSR
		if err := SelectTableBuilder(name, dir); err != nil || tableBuilder != TableBuilderDeepDoc {
			t.Errorf("%q: %v, chose %q", name, err, tableBuilder)
		}
	}
	if err := SelectTableBuilder(TableBuilderLynxTSR, dir); err == nil || !strings.Contains(err.Error(), "--lynxtsr") || tableBuilder != TableBuilderDeepDoc {
		t.Errorf("LynxTSR without its model files: %v, chose %q", err, tableBuilder)
	}
	folders := t.TempDir()
	for _, file := range []string{native.LynxTSRSplitterFile, native.LynxTSRMergerFile} {
		if err := os.Mkdir(filepath.Join(folders, file), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := SelectTableBuilder(TableBuilderLynxTSR, folders); err == nil || tableBuilder != TableBuilderDeepDoc {
		t.Errorf("folders in place of the model files: %v, chose %q", err, tableBuilder)
	}
	for _, file := range []string{native.LynxTSRSplitterFile, native.LynxTSRMergerFile} {
		if err := os.WriteFile(filepath.Join(dir, file), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := SelectTableBuilder(TableBuilderLynxTSR, dir); err != nil || tableBuilder != TableBuilderLynxTSR {
		t.Errorf("LynxTSR with its model files: %v, chose %q", err, tableBuilder)
	}
}

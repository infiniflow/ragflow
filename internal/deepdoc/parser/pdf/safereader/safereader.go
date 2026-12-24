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

// Package safereader opens PDFs with the pure-Go reader while containing the
// panics that reader raises on malformed input.
package safereader

import (
	"bytes"
	"fmt"

	pdfreader "github.com/ledongthuc/pdf"

	"ragflow/internal/common"
)

// New opens data with the pure-Go PDF reader. The underlying parser panics
// (rather than returning an error) for several malformed inputs — for example
// an xref stream whose FlateDecode data is not a valid zlib stream. Convert
// such a panic into an error so one corrupt document cannot take down an
// ingestion worker. A caller that only needs a page count can keep its
// existing "unreadable" fallback on a non-nil error.
func New(data []byte) (reader *pdfreader.Reader, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("pdfreader: open panicked: %v", r)
			common.Error("pdfreader: open panicked", err)
			reader = nil
		}
	}()
	return pdfreader.NewReader(bytes.NewReader(data), int64(len(data)))
}

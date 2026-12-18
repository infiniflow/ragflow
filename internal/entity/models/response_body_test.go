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

package models

import (
	"strings"
	"testing"
)

func TestReadModelResponseBodyLimited(t *testing.T) {
	body, err := readModelResponseBodyLimited(strings.NewReader("abcd"), 4)
	if err != nil {
		t.Fatalf("readModelResponseBodyLimited: %v", err)
	}
	if string(body) != "abcd" {
		t.Fatalf("body=%q, want abcd", string(body))
	}
}

func TestReadModelResponseBodyLimitedRejectsOversizedBody(t *testing.T) {
	_, err := readModelResponseBodyLimited(strings.NewReader("abcde"), 4)
	if err == nil || !strings.Contains(err.Error(), "response body exceeds 4 bytes") {
		t.Fatalf("err=%v, want response body exceeds 4 bytes", err)
	}
}

func TestReadModelResponseBodyLimitedRejectsInvalidLimit(t *testing.T) {
	_, err := readModelResponseBodyLimited(strings.NewReader("abcd"), 0)
	if err == nil || !strings.Contains(err.Error(), "response body limit must be positive") {
		t.Fatalf("err=%v, want positive limit error", err)
	}
}

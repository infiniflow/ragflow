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

package common

import (
	"os"
	"strings"
	"testing"
)

// TestNoHandWrittenTruncateInJSONChat guards the removal of the unused local
// truncate helper in jsonchat.go. It was dead code (no production or test
// caller); the shared utility.TruncateRunes is the single truncation path.
func TestNoHandWrittenTruncateInJSONChat(t *testing.T) {
	src, err := os.ReadFile("jsonchat.go")
	if err != nil {
		t.Fatalf("read jsonchat.go: %v", err)
	}
	if strings.Contains(string(src), "func truncate(") {
		t.Fatal("dead hand-written truncate still present in jsonchat.go")
	}
}

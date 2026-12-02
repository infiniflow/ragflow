//go:build manual

// Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package nlp

import (
	"strings"
	"testing"
	"time"

	"ragflow/internal/tokenizer"
)

// TestQueryBuilder_Question_StopWordBoundary regression: a Chinese
// "entity + stop word + predicate" question must not collapse into a phrase
// term spanning the removed stop words. The index keeps those tokens, so such
// a phrase can never match and the whole question recalls nothing.
func TestQueryBuilder_Question_StopWordBoundary(t *testing.T) {
	if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 1, IdleTimeout: 5 * time.Second, AcquireTimeout: 5 * time.Second}); err != nil {
		t.Fatalf("Failed to initialize pool: %v", err)
	}
	defer tokenizer.Close()

	qb := NewQueryBuilder()

	expr, _ := qb.Question("谢国良是干什么的", "test", 0.6, "")
	if expr == nil {
		t.Fatal("Question returned nil expr")
	}
	if strings.Contains(expr.MatchingText, `"谢 国 良 干"`) {
		t.Errorf("query built a phrase spanning removed stop words: %q", expr.MatchingText)
	}
	if !strings.Contains(expr.MatchingText, `"谢 国 良"`) {
		t.Errorf("query lost the entity phrase: %q", expr.MatchingText)
	}

	// Guard: the entity-only query keeps its phrase.
	exprEntity, _ := qb.Question("谢国良", "test", 0.6, "")
	if exprEntity == nil || !strings.Contains(exprEntity.MatchingText, `"谢 国 良"`) {
		t.Errorf("entity-only query regressed: %+v", exprEntity)
	}
}

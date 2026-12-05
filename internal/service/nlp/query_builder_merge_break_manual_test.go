// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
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

//go:build manual

package nlp

import (
	"strings"
	"testing"
	"time"

	"ragflow/internal/tokenizer"
)

// End-to-end regression for issue #23055 (PR #23086), requested in review: run a
// Chinese "entity + stop word + predicate" question through the real jieba
// tokenizer and the full Question assembly — Pretoken -> TokenMerge -> query
// string — and pin that the entity survives as an independent term instead of
// being glued to the predicate into a phrase that can never match the indexed
// token stream.
//
// Manual tier: the analyzer dictionaries must be loaded (same setup as
// query_builder_language_test.go); the default unit tier runs without them.
func TestQueryBuilder_Question_StopWordBoundary(t *testing.T) {
	if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 1, IdleTimeout: 5 * time.Second, AcquireTimeout: 5 * time.Second}); err != nil {
		t.Fatalf("Failed to initialize pool: %v", err)
	}
	defer tokenizer.Close()

	qb := NewQueryBuilder()

	t.Run("entity-stopword-predicate", func(t *testing.T) {
		// "谢国良是干什么的": RmWWW drops the interrogative 什么, leaving
		// 谢国良是干的; Pretoken drops the stop words 是/的 and marks their
		// positions; TokenMerge must not bridge them.
		expr, _ := qb.Question("谢国良是干什么的", "test", 0.5, "")
		if expr == nil {
			t.Fatal("Question returned nil expr")
		}
		mt := expr.MatchingText
		t.Logf("query: %q", mt)

		// The entity must be emitted as its own quoted term with a weight
		// boost — the shape TokenMerge produces when boundaries hold.
		if !strings.Contains(mt, `("谢 国 良")^`) {
			t.Errorf("entity not an independent term in query: %q", mt)
		}
		// Regression pin: the pre-fix query contained the glued pseudo
		// phrase "谢 国 良 干", which matches no indexed document.
		if strings.Contains(mt, "谢 国 良 干") {
			t.Errorf("pseudo phrase glued across a dropped stop word survived: %q", mt)
		}
	})

	// Companion control: the entity alone must tokenize to the same independent
	// term, so a boundary fix cannot silence the entity-only path.
	t.Run("entity-only", func(t *testing.T) {
		expr, _ := qb.Question("谢国良", "test", 0.5, "")
		if expr == nil {
			t.Fatal("Question returned nil expr")
		}
		mt := expr.MatchingText
		t.Logf("query: %q", mt)

		if !strings.Contains(mt, `("谢 国 良")^`) {
			t.Errorf("entity-only query missing independent entity term: %q", mt)
		}
	})
}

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

package chunk

import (
	"testing"
	"unicode/utf8"
)

func TestRun_SentenceSplitHandlesASCIIBoundaries(t *testing.T) {
	ctx, err := Run("One. Two! Three? Four;", ChunkOptions{SplitStrategy: "sentence"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(ctx.ResultChunks) != 4 {
		t.Fatalf("got %d chunks, want 4", len(ctx.ResultChunks))
	}
	want := []string{"One", "Two", "Three", "Four"}
	for i, chunk := range ctx.ResultChunks {
		if chunk.Content != want[i] {
			t.Errorf("chunk[%d] = %q, want %q", i, chunk.Content, want[i])
		}
	}
}

func TestRun_PostprocessHonorsTypedNumericOptions(t *testing.T) {
	ctx, err := Run("a\nbb\nccc", ChunkOptions{
		SplitStrategy:    "paragraph",
		MergeTargetSize:  100,
		FilterMinLength:  2,
		RemoveEmptyLines: true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(ctx.ResultChunks) != 1 {
		t.Fatalf("got %d chunks, want 1", len(ctx.ResultChunks))
	}
	if ctx.ResultChunks[0].Content != "a bb ccc" {
		t.Errorf("merged content = %q, want %q", ctx.ResultChunks[0].Content, "a bb ccc")
	}
}

func TestRun_FilterDroppingAllChunksReturnsEmpty(t *testing.T) {
	ctx, err := Run("ab\ncd", ChunkOptions{
		SplitStrategy:   "paragraph",
		FilterMinLength: 5,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(ctx.SplitChunks) != 2 {
		t.Fatalf("SplitChunks = %d, want 2", len(ctx.SplitChunks))
	}
	if len(ctx.ResultChunks) != 0 {
		t.Fatalf("ResultChunks = %v, want empty when filter drops all chunks", ctx.ResultChunks)
	}
}

func TestRun_ChunkSizeCountsRunesAcrossStrategies(t *testing.T) {
	cases := []struct {
		name string
		text string
		opts ChunkOptions
	}{
		{
			name: "sentence",
			text: "你好世界。再见！",
			opts: ChunkOptions{SplitStrategy: "sentence"},
		},
		{
			name: "paragraph",
			text: "你好世界\n再见",
			opts: ChunkOptions{SplitStrategy: "paragraph"},
		},
		{
			name: "char",
			text: "你好",
			opts: ChunkOptions{SplitStrategy: "char"},
		},
		{
			name: "postprocess-merge-filter",
			text: "你好世界\n再见",
			opts: ChunkOptions{
				SplitStrategy:   "paragraph",
				MergeTargetSize: 10,
				FilterMinLength: 2,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, err := Run(tc.text, tc.opts)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(ctx.ResultChunks) == 0 {
				t.Fatal("expected non-empty ResultChunks")
			}
			for i, c := range ctx.ResultChunks {
				want := utf8.RuneCountInString(c.Content)
				if c.Size != want {
					t.Errorf("chunk[%d] (%q) Size = %d, want %d runes", i, c.Content, c.Size, want)
				}
			}
		})
	}
}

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

//go:build manual

package task

import (
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/ingestion/vectorstage"
)

// Deterministic vectors isolate the cost of the hand-off from model latency.
type stagingProbeModel struct{}

func (stagingProbeModel) BatchSize() int              { return 16 }
func (stagingProbeModel) MaxTokens() int              { return 2048 }
func (stagingProbeModel) Trim(s string) (string, int) { return s, 1 }
func (stagingProbeModel) Encode(_ context.Context, texts []string) ([]component.EmbeddingResult, error) {
	out := make([]component.EmbeddingResult, len(texts))
	for i, text := range texts {
		vec := make([]float64, 1024)
		for j := range vec {
			vec[j] = math.Sin(float64(j + i + len(text)))
		}
		out[i] = component.EmbeddingResult{Vector: vec, TokenCount: 1}
	}
	return out, nil
}

// Run the two subtests in separate processes to compare process high-water marks.
// No chunk IDs: exclude the original optional content cache from both arms.
func TestVectorStagingHeap(t *testing.T) {
	const n = 30000
	for _, mode := range []string{"inline", "staged"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			var stage *vectorstage.Run
			if mode == "staged" {
				addr := os.Getenv("RAGFLOW_TEST_KVROCKS_ADDR")
				if addr == "" {
					t.Skip("set RAGFLOW_TEST_KVROCKS_ADDR")
				}
				client := vectorstage.NewClient(&redis.Options{Addr: addr, Password: os.Getenv("RAGFLOW_TEST_KVROCKS_PASSWORD")})
				defer client.Close()
				stage = vectorstage.New(client)
				defer stage.Cleanup(ctx)
			}
			params := map[string]any{"search_method": []string{"embedding"}}
			tok, err := component.NewTokenizerComponentWithResolver(params, func(context.Context, string, string) (component.Embedder, string, error) {
				return stagingProbeModel{}, "probe", nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if stage != nil {
				tok.(*component.TokenizerComponent).VectorSink = stage
			}
			rows := make([]map[string]any, n)
			for i := range rows {
				rows[i] = map[string]any{"text": fmt.Sprintf("row-%d", i)}
			}
			heap := func() float64 {
				runtime.GC()
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				return float64(m.HeapAlloc) / (1 << 20)
			}
			start := time.Now()
			out, err := tok.Invoke(ctx, nil, map[string]any{"name": "probe.txt", "kb_id": "probe", "chunks": rows})
			if err != nil {
				t.Fatal(err)
			}
			afterTokenizer := heap()
			normalized := indexdoc.NormalizeChunks(out)
			afterNormalize := heap()
			runtime.KeepAlive(out)
			written := 0
			writer := newChunkIndexWriter(func(_ context.Context, batch []map[string]any, _, _ string) ([]string, error) {
				for _, row := range batch {
					if v, ok := row["q_1024_vec"].([]float64); !ok || len(v) != 1024 {
						t.Fatalf("invalid row %d", written)
					}
					written++
				}
				return nil, nil
			}, "probe", "probe", 32)
			if _, err := writer.Write(ctx, normalized, stage); err != nil || written != n {
				t.Fatalf("written=%d err=%v", written, err)
			}
			t.Logf("rows=%d tokenizer_heap=%.1f MiB normalized_heap=%.1f MiB elapsed=%s", written, afterTokenizer, afterNormalize, time.Since(start))
			if status, err := os.ReadFile("/proc/self/status"); err == nil {
				for line := range strings.SplitSeq(string(status), "\n") {
					if strings.HasPrefix(line, "VmHWM:") {
						t.Log(line)
					}
				}
			}
		})
	}
}

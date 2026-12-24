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

package tokenizer

// Benchmarks for the XLM-R Unigram counter. The counter runs on every chunk
// handed to an embedding model, so its throughput is on the ingest hot path; the
// numbers here are what "the trie must stay as fast as the native one" means in
// practice. Run with:
//
//	go test -run XXX -bench BenchmarkSPM ./internal/tokenizer/

import (
	"strings"
	"testing"
)

// spmBenchInputs are the shapes the ingest path actually counts: a short chunk
// (the common case), a table-heavy block, and a whole document-sized span.
func spmBenchInputs() map[string]string {
	return map[string]string{
		"short_500B": strings.Repeat("The quick brown fox jumps over the lazy dog. ", 11),
		"table_4KB":  strings.Repeat("| 1976 | | 383/1 | 383/2 | 383/3 | 383/4 |\n", 90),
		"cjk_8KB":    strings.Repeat("中文分词测试，用于对比 tokenizer 与常见实现的速度差异。", 120),
		"doc_78KB":   strings.Repeat("The quick brown fox jumps over the lazy dog. ", 1750),
	}
}

func benchmarkSPMCount(b *testing.B, text string) {
	counter, ok := CounterByID(CounterXLMRSentence)
	if !ok {
		b.Skip("xlmr-spm asset not present in this environment")
	}
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if counter.Count(text) == 0 {
			b.Fatal("count is zero")
		}
	}
}

func BenchmarkSPMCount(b *testing.B) {
	for _, name := range []string{"short_500B", "table_4KB", "cjk_8KB", "doc_78KB"} {
		input := spmBenchInputs()[name]
		b.Run(name, func(b *testing.B) { benchmarkSPMCount(b, input) })
	}
}

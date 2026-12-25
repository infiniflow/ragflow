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

//go:build cgo && integration

package pdf

import (
	"os"
	"runtime"
	"syscall"
	"testing"

	"ragflow/internal/deepdoc/native"
	infnative "ragflow/internal/deepdoc/parser/pdf/inference/native_analyzer"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func BenchmarkNativePDFParse(b *testing.B) {
	path := os.Getenv("DEEPDOC_BENCH_PDF")
	if path == "" {
		b.Skip("set DEEPDOC_BENCH_PDF")
	}
	modelDir := os.Getenv("DEEPDOC_MODEL_DIR")
	if modelDir == "" {
		b.Skip("set DEEPDOC_MODEL_DIR")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	if err := native.InitORT(); err != nil {
		b.Fatal(err)
	}
	analyzer, err := infnative.NewAnalyzer(modelDir, infnative.DefaultDropScore)
	if err != nil {
		b.Fatal(err)
	}
	parser := NewParser(pdf.DefaultParserConfig())
	pageParser := testLocalParser(analyzer)

	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for range b.N {
		result, err := parser.ParsePageService(b.Context(), data, pageParser)
		if err != nil {
			b.Fatal(err)
		}
		if len(result.Sections) == 0 {
			result.Close()
			b.Fatal("parser returned no sections")
		}
		result.Close()
	}
	b.StopTimer()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		b.Fatal(err)
	}
	maxrss := float64(usage.Maxrss)
	if runtime.GOOS == "darwin" {
		maxrss /= 1024
	}
	b.ReportMetric(maxrss/1024, "peak-RSS-MiB")
}

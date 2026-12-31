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

// Command mdprobe runs the ingest Markdown parser over a corpus file and reports, item by item,
// what the parser produced - the fastest way to tell a parser-side loss from a downstream one.
//
// The coverage sweep flagged documents whose indexed chunks do not contain passages of the source
// file; on this corpus the missing passages are tables. The parser is the first suspect, so this
// probe answers one question: does the table text survive the parser?
//
// Usage:
//
//	go run ./tools/mdprobe <file.md> [needle ...]
//
// With needles it also prints, per needle, which item contains it (or that none does).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"ragflow/internal/parser/parser"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: mdprobe <file.md> [needle ...]")
		os.Exit(2)
	}
	path := os.Args[1]
	needles := os.Args[2:]
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	p, err := parser.NewMarkdownParser(parser.GoMarkdown)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// The pipeline's setups for the markdown family carry no output key:
	// the parser emits JSON unconditionally.
	p.ConfigureFromSetup(map[string]any{})
	res := p.ParseWithResult(context.Background(), filepath.Base(path), data)

	fmt.Printf("file=%s bytes=%d produced=%t items=%d\n", filepath.Base(path), len(data), res.Produced(), len(res.JSON))
	var total int
	for i, item := range res.JSON {
		m := item.ToMap()
		text, _ := m["text"].(string)
		chars := utf8.RuneCountInString(text)
		total += chars
		layout := fmt.Sprint(m["layout"])
		docType := fmt.Sprint(m["doc_type_kwd"])
		fmt.Printf("  [%3d] %-7s %-6s %6d chars  %q\n", i, layout, docType, chars, truncate(text, 90))
	}
	fmt.Printf("parser emitted %d chars total (file %d)\n", total, utf8.RuneCount(data))

	for _, needle := range needles {
		lower := strings.ToLower(needle)
		found := -1
		for i, item := range res.JSON {
			if text, _ := item.ToMap()["text"].(string); strings.Contains(strings.ToLower(text), lower) {
				found = i
				break
			}
		}
		inFile := strings.Contains(strings.ToLower(string(data)), lower)
		fmt.Printf("needle %-28q in file=%v in parser output=%v (item %d)\n", needle, inFile, found >= 0, found)
	}

	if os.Getenv("MDPROBE_JSON") != "" {
		out, _ := json.MarshalIndent(res.JSON, "", " ")
		fmt.Println(string(out))
	}
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", "\\n")
	for i := range s {
		if n == 0 {
			return s[:i] + "…"
		}
		n--
	}
	return s
}

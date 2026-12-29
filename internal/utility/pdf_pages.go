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

package utility

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
)

// MaxPDFPages bounds allocations from untrusted PDF catalog counts.
const MaxPDFPages = 1_000_000

// NormalizePDFPages normalizes a raw "pages" value (list[list[int]], 1-indexed
// inclusive ranges, JSON-decoded as nested []any) into a sorted,
// merged, de-duplicated [][]int.
//
// Semantics (fail-fast):
//   - nil or empty list → (nil, nil): "no value", callers treat as "parse all
//     pages".
//   - Any invalid range → (nil, error): the whole input is rejected; callers
//     should surface the error and abort the request. No partial dropping.
//   - All ranges valid → (normalized, nil).
//
// Validation per range [from, to]:
//   - both values must be integers (int, int64, integral float64 or json.Number);
//   - from >= 1 (1-indexed);
//   - from <= to.
//
// Surviving ranges are sorted by `from` then merged when overlapping or
// adjacent (next.from <= cur.to + 1).
func NormalizePDFPages(raw any) ([][]int, error) {
	return normalizePDFPages(raw, false)
}

// NormalizeLegacyPDFPages applies the page range rules after clamping any
// nonpositive integer start to 1 for stored parser configs.
func NormalizeLegacyPDFPages(raw any) ([][]int, error) {
	return normalizePDFPages(raw, true)
}

func normalizePDFPages(raw any, clampStart bool) ([][]int, error) {
	list, ok := raw.([]any)
	// A request normalized by the pipeline can reach the component before a
	// JSON round trip. Validate that representation by the same rules.
	if normalized, typed := raw.([][]int); typed {
		list = make([]any, len(normalized))
		for i, pair := range normalized {
			if len(pair) != 2 {
				return nil, fmt.Errorf("invalid page range %v: must be a [from,to] pair", pair)
			}
			list[i] = []any{pair[0], pair[1]}
		}
	} else if !ok {
		// nil raw (no key / JSON null) is "no value"; a non-list raw is a type
		// error. raw==nil falls through the !ok branch because nil does not
		// satisfy []any.
		if raw == nil {
			return nil, nil
		}
		return nil, fmt.Errorf("pages must be a list of [from,to] ranges, got %T", raw)
	}
	if len(list) == 0 {
		return nil, nil
	}

	ranges := make([][]int, 0, len(list))
	for _, item := range list {
		var pair []any
		pair, ok = item.([]any)
		if !ok || len(pair) != 2 {
			return nil, fmt.Errorf("invalid page range %v: must be a [from,to] pair", item)
		}

		var from int
		from, ok = pdfPageEndpoint(pair[0])
		if !ok {
			return nil, fmt.Errorf("invalid page range [%v,%v]: from must be an integer", pair[0], pair[1])
		}

		var to int
		to, ok = pdfPageEndpoint(pair[1])
		if !ok {
			return nil, fmt.Errorf("invalid page range [%v,%v]: to must be an integer", pair[0], pair[1])
		}
		if from < 1 {
			if !clampStart {
				return nil, fmt.Errorf("invalid page range [%d,%d]: from must be >= 1", from, to)
			}
			from = 1
		}
		if from > to {
			return nil, fmt.Errorf("invalid page range [%d,%d]: from must be <= to", from, to)
		}
		ranges = append(ranges, []int{from, to})
	}

	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i][0] != ranges[j][0] {
			return ranges[i][0] < ranges[j][0]
		}
		return ranges[i][1] < ranges[j][1]
	})

	merged := ranges[:1]
	for _, r := range ranges[1:] {
		last := merged[len(merged)-1]
		if r[0]-1 <= last[1] { // overlap or adjacent
			if r[1] > last[1] {
				last[1] = r[1]
			}
		} else {
			merged = append(merged, r)
		}
	}
	return merged, nil
}

func pdfPageEndpoint(value any) (int, bool) {
	switch n := value.(type) {
	case int:
		return n, true
	case int64:
		page := int(n)
		return page, int64(page) == n
	case json.Number:
		if page, err := n.Int64(); err == nil {
			return pdfPageEndpoint(page)
		}
		f, err := n.Float64()
		if err != nil {
			return 0, false
		}
		return pdfPageEndpoint(f)
	case float64:
		// The upper bound is exclusive because float64 can round MaxInt up.
		if n >= float64(math.MinInt) && n < -float64(math.MinInt) {
			page := int(n)
			return page, float64(page) == n
		}
	}
	return 0, false
}

// PDFPageInRanges reports whether the 1-indexed page lies inside ranges, as
// returned by NormalizePDFPages. Empty ranges select every page.
func PDFPageInRanges(ranges [][]int, page int) bool {
	if len(ranges) == 0 {
		return true
	}
	for _, r := range ranges {
		if page >= r[0] && page <= r[1] {
			return true
		}
	}
	return false
}

func documentPages(pageCount int) []int {
	pages := make([]int, pageCount)
	for pg := range pages {
		pages[pg] = pg
	}
	return pages
}

// PDFPageIndexes converts the 1-indexed inclusive Config.Pages ranges
// into a sorted, de-duplicated slice of 0-indexed page numbers clamped to
// [0, pageCount-1]. Empty/nil ranges fall back to all pages.
func PDFPageIndexes(ranges [][]int, pageCount int) []int {
	if pageCount <= 0 || pageCount > MaxPDFPages {
		return nil
	}
	if len(ranges) == 0 {
		return documentPages(pageCount)
	}
	seen := make(map[int]struct{})
	out := make([]int, 0)
	for _, r := range ranges {
		if len(r) != 2 {
			continue
		}
		from0 := r[0] - 1
		to0 := r[1] - 1
		if from0 < 0 {
			from0 = 0
		}
		if from0 > pageCount-1 {
			continue
		}
		if to0 > pageCount-1 {
			to0 = pageCount - 1
		}
		if to0 < from0 {
			continue
		}
		for pg := from0; pg <= to0; pg++ {
			if _, dup := seen[pg]; dup {
				continue
			}
			seen[pg] = struct{}{}
			out = append(out, pg)
		}
	}
	sort.Ints(out)
	return out
}

// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package splitter

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"

	doctype "ragflow/internal/deepdoc/parser/type"
)

// GetPDFPageCount returns the total page count of the given PDF data.
// PDFium counts first where the build has cgo, the same library SlicePDF
// cuts chapters with: the pure-Go reader cannot open every PDF that PDFium
// can, such as one encrypted with AES-256 and an empty user password.
// It returns 0 when the data is empty or invalid, or when ctx is cancelled.
func GetPDFPageCount(ctx context.Context, pdfData []byte) int {
	if len(pdfData) == 0 || ctx.Err() != nil {
		return 0
	}
	if n := pdfiumPageCount(ctx, pdfData); n > 0 && n <= 1_000_000 {
		return n
	}
	if ctx.Err() != nil {
		return 0
	}
	r, err := pdf.NewReader(bytes.NewReader(pdfData), int64(len(pdfData)))
	if err != nil {
		return 0
	}
	if n := r.NumPage(); n > 0 && n <= 1_000_000 {
		return n
	}
	return 0
}

var sanitizeTitleRe = regexp.MustCompile(`[\\/*?:"<>|\r\n\t]+`)

func sanitizeTitle(title string) string {
	cleaned := sanitizeTitleRe.ReplaceAllString(title, " ")
	cleaned = strings.TrimSpace(cleaned)
	if len(cleaned) > 40 {
		// Cut on a rune boundary so a multibyte title (e.g. CJK) never
		// ends with a partial UTF-8 sequence.
		cut := 40
		for cut > 0 && !utf8.RuneStart(cleaned[cut]) {
			cut--
		}
		cleaned = strings.TrimSpace(cleaned[:cut])
	}
	return cleaned
}

type rawSection struct {
	start int // 0-indexed inclusive
	end   int // 0-indexed inclusive
	title string
}

// PlanAdaptiveChapters produces an ordered list of non-overlapping, contiguous
// chapter slices covering pages [0, totalPages-1].
//
// Rules:
// 1. If totalPages <= opts.MaxPages or totalPages < opts.ThresholdPages, returns a single chapter covering all pages.
// 2. If outlines exist, uses hierarchical TOC nodes (Level 0 / Level 1) to determine natural chapter boundaries.
// 3. For any section > opts.MaxPages, drills down into sub-headings or windows by opts.MaxPages.
// 4. For small sections, coalesces with adjacent sections up to opts.MaxPages.
// 5. If no outlines exist, falls back to regular windows of opts.MaxPages.
// 6. Guarantees 100% continuous coverage of [0, totalPages-1] with zero gaps and zero duplicates.
func PlanAdaptiveChapters(totalPages int, outlines []doctype.Outline, opts SplitOptions) []ChapterPlan {
	if totalPages <= 0 {
		return nil
	}
	opts = opts.Normalize()

	if totalPages < opts.ThresholdPages || totalPages <= opts.MaxPages {
		return []ChapterPlan{
			{
				Index:     0,
				Title:     "Full Document",
				StartPage: 0,
				EndPage:   totalPages - 1,
				PageCount: totalPages,
			},
		}
	}

	validOutlines := filterAndSortOutlines(outlines, totalPages)
	if len(validOutlines) == 0 {
		return planFixedWindows(totalPages, opts.MaxPages)
	}

	minLevel, topOutlines := findTopLevelOutlines(validOutlines)
	if len(topOutlines) == 0 {
		return planFixedWindows(totalPages, opts.MaxPages)
	}

	rawSections := buildInitialSections(topOutlines, totalPages)
	coalescer := newSectionCoalescer(opts)

	for _, sec := range rawSections {
		if sec.end-sec.start+1 > opts.MaxPages {
			coalescer.flush()
			subSlices := partitionOversizedSection(sec, validOutlines, minLevel+1, opts)
			coalescer.slices = append(coalescer.slices, subSlices...)
		} else {
			coalescer.add(sec.start, sec.end, sec.title)
		}
	}

	slices := coalescer.result()
	if len(slices) == 0 {
		return planFixedWindows(totalPages, opts.MaxPages)
	}
	return buildContinuousPlans(slices, totalPages)
}

func findTopLevelOutlines(validOutlines []doctype.Outline) (int, []doctype.Outline) {
	minLevel := math.MaxInt
	for _, o := range validOutlines {
		if o.Level < minLevel {
			minLevel = o.Level
		}
	}

	var l1 []doctype.Outline
	for _, o := range validOutlines {
		if o.Level == minLevel {
			l1 = append(l1, o)
		}
	}
	if len(l1) == 0 && minLevel+1 < 10 {
		for _, o := range validOutlines {
			if o.Level == minLevel+1 {
				l1 = append(l1, o)
			}
		}
	}
	return minLevel, l1
}

func buildInitialSections(outlines []doctype.Outline, totalPages int) []rawSection {
	var sections []rawSection
	for i, item := range outlines {
		sp := item.PageNumber - 1
		if i == 0 {
			// Include pre-chapter pages (cover, front matter) in the first chapter.
			sp = 0
		}
		ep := totalPages - 1
		if i+1 < len(outlines) {
			nextPage := outlines[i+1].PageNumber - 1
			if nextPage > sp {
				ep = nextPage - 1
			} else {
				ep = sp
			}
		}
		if ep < sp {
			ep = sp
		}
		sections = append(sections, rawSection{
			start: sp,
			end:   ep,
			title: sanitizeTitle(item.Title),
		})
	}
	return sections
}

func partitionOversizedSection(sec rawSection, validOutlines []doctype.Outline, subLevel int, opts SplitOptions) []rawSection {
	sp, ep, title := sec.start, sec.end, sec.title

	var subItems []doctype.Outline
	for _, o := range validOutlines {
		if o.Level == subLevel && (sp+1) <= o.PageNumber && o.PageNumber <= (ep+1) {
			subItems = append(subItems, o)
		}
	}

	if len(subItems) == 0 {
		c := newSectionCoalescer(opts)
		c.addFixedWindows(sp, ep, title)
		return c.result()
	}

	subCoalescer := newSectionCoalescer(opts)
	for sIdx, sItem := range subItems {
		subSp := sItem.PageNumber - 1
		if sIdx == 0 && subSp > sp {
			subSp = sp
		}
		subEp := ep
		if sIdx+1 < len(subItems) {
			nextSub := subItems[sIdx+1].PageNumber - 1
			if nextSub > subSp {
				subEp = nextSub - 1
			} else {
				subEp = subSp
			}
		}
		if subEp < subSp {
			subEp = subSp
		}
		subTitle := sanitizeTitle(sItem.Title)
		if title != "" && !strings.Contains(subTitle, title) {
			subTitle = title + ": " + subTitle
		}

		if subEp-subSp+1 > opts.MaxPages {
			subCoalescer.addFixedWindows(subSp, subEp, subTitle)
		} else {
			subCoalescer.add(subSp, subEp, subTitle)
		}
	}
	return subCoalescer.result()
}

type sectionCoalescer struct {
	opts      SplitOptions
	slices    []rawSection
	curStart  *int
	curEnd    *int
	curTitles []string
}

func newSectionCoalescer(opts SplitOptions) *sectionCoalescer {
	return &sectionCoalescer{opts: opts}
}

func (c *sectionCoalescer) flush() {
	if c.curStart != nil && c.curEnd != nil {
		title := strings.Join(c.curTitles, " + ")
		if title == "" {
			title = fmt.Sprintf("Pages %d-%d", *c.curStart+1, *c.curEnd+1)
		}
		c.slices = append(c.slices, rawSection{
			start: *c.curStart,
			end:   *c.curEnd,
			title: title,
		})
		c.curStart = nil
		c.curEnd = nil
		c.curTitles = nil
	}
}

func (c *sectionCoalescer) add(sp, ep int, title string) {
	cnt := ep - sp + 1
	if c.curStart == nil {
		startVal := sp
		endVal := ep
		c.curStart = &startVal
		c.curEnd = &endVal
		c.curTitles = []string{title}
		return
	}

	curLen := *c.curEnd - *c.curStart + 1
	combinedLen := ep - *c.curStart + 1
	shouldCoalesce := combinedLen <= c.opts.MaxPages &&
		(curLen < c.opts.MinPages || cnt < c.opts.MinPages || combinedLen <= c.opts.MinPages)
	if shouldCoalesce {
		*c.curEnd = ep
		c.curTitles = append(c.curTitles, title)
	} else {
		c.flush()
		startVal := sp
		endVal := ep
		c.curStart = &startVal
		c.curEnd = &endVal
		c.curTitles = []string{title}
	}
}

func (c *sectionCoalescer) addFixedWindows(sp, ep int, baseTitle string) {
	c.flush()
	for w := sp; w <= ep; w += c.opts.MaxPages {
		wEnd := w + c.opts.MaxPages - 1
		if wEnd > ep {
			wEnd = ep
		}
		c.slices = append(c.slices, rawSection{
			start: w,
			end:   wEnd,
			title: fmt.Sprintf("%s (P%d-%d)", baseTitle, w+1, wEnd+1),
		})
	}
}

func (c *sectionCoalescer) result() []rawSection {
	c.flush()
	return c.slices
}

func buildContinuousPlans(slices []rawSection, totalPages int) []ChapterPlan {
	if len(slices) == 0 {
		return nil
	}

	var plans []ChapterPlan
	curr := 0
	for i, s := range slices {
		start := s.start
		end := s.end
		if i == 0 {
			start = 0
		} else if start != curr {
			start = curr
		}
		if end < start {
			end = start
		}
		if i == len(slices)-1 {
			end = totalPages - 1
		}
		title := s.title
		if title == "" {
			title = fmt.Sprintf("Part %02d", i+1)
		}
		plans = append(plans, ChapterPlan{
			Index:     i,
			Title:     title,
			StartPage: start,
			EndPage:   end,
			PageCount: end - start + 1,
		})
		curr = end + 1
	}

	if curr < totalPages && len(plans) > 0 {
		last := &plans[len(plans)-1]
		last.EndPage = totalPages - 1
		last.PageCount = last.EndPage - last.StartPage + 1
	}
	return plans
}

func planFixedWindows(totalPages, windowSize int) []ChapterPlan {
	var plans []ChapterPlan
	idx := 0
	for start := 0; start < totalPages; start += windowSize {
		end := start + windowSize - 1
		if end >= totalPages {
			end = totalPages - 1
		}
		plans = append(plans, ChapterPlan{
			Index:     idx,
			Title:     fmt.Sprintf("Part %02d (Pages %d-%d)", idx+1, start+1, end+1),
			StartPage: start,
			EndPage:   end,
			PageCount: end - start + 1,
		})
		idx++
	}
	return plans
}

func filterAndSortOutlines(outlines []doctype.Outline, totalPages int) []doctype.Outline {
	var valid []doctype.Outline
	for _, o := range outlines {
		if o.PageNumber > 0 && o.PageNumber <= totalPages {
			valid = append(valid, o)
		}
	}
	sort.SliceStable(valid, func(i, j int) bool {
		if valid[i].PageNumber != valid[j].PageNumber {
			return valid[i].PageNumber < valid[j].PageNumber
		}
		return valid[i].Level < valid[j].Level
	})
	return valid
}

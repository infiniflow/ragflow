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

//go:build cgo

package chunker

import (
	"cmp"
	"math"
	"slices"

	"ragflow/internal/deepdoc/parser/pdf/util"
	pdf "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/ingestion/component/schema"
)

type previewBox struct {
	pdf.Position
	owner int
	media bool
}

// The first sibling holds the whole parent's references for upload. Project
// them onto the children for this preview only, using the same Unicode anchors.
func previewSiblings(chunks []schema.ChunkDoc, i int) []schema.ChunkDoc {
	end := i + 1
	if key, ok := chunks[i].StringField(schema.ParentImageIdentityKey); ok && key != "" {
		for end < len(chunks) && chunks[end].Fields[schema.ParentImageIdentityKey] == key {
			end++
		}
	}
	if end == i+1 {
		return chunks[i:end]
	}
	children := slices.Clone(chunks[i:end])
	splitFigures(schema.ChunkDoc{Text: chunks[i].Mom, Figures: chunks[i].Figures}, children)
	return children
}

// Index cached media too. They still bound adjacent previews. Text positions
// are split before checking height because a span ends on its last page.
func indexPreviewPositions(chunks []schema.ChunkDoc) ([][]pdf.Position, map[int][]previewBox) {
	positions := make([][]pdf.Position, len(chunks))
	pages := make(map[int][]previewBox)
	var siblings []schema.ChunkDoc
	for i, ck := range chunks {
		if len(siblings) == 0 {
			siblings = previewSiblings(chunks, i)
		}
		figures := siblings[0].Figures
		siblings = siblings[1:]
		raw := cropPositions(ck)
		body := len(raw)
		if body == 0 {
			continue
		}
		media := isMediaChunk(ck)
		if !media {
			for _, f := range figures {
				if f.Source != nil {
					raw = append(raw, cropPositions(*f.Source)...)
				}
			}
		}
		var boxes []pdf.Position
		// The two text fields can encode the same page as either 1 or [1].
		// Deduplicate after splitting page spans, before building either index.
		seen := make(map[[5]float64]bool)
		for n, p := range raw {
			for j, pn := range p.PageNumbers {
				b := p
				b.PageNumbers = p.PageNumbers[j : j+1]
				if j > 0 {
					b.Top = 0
				}
				if j+1 < len(p.PageNumbers) {
					b.Bottom = math.MaxFloat64
				}
				if !media && n < body {
					key := [5]float64{float64(pn), b.Left, b.Right, b.Top, b.Bottom}
					if seen[key] {
						continue
					}
					seen[key] = true
				}
				pages[pn] = append(pages[pn], previewBox{b, i, media || n >= body})
				if !media {
					boxes = append(boxes, b)
				}
			}
		}
		if media {
			boxes = raw
		} else {
			slices.SortStableFunc(boxes, func(a, b pdf.Position) int {
				return cmp.Or(cmp.Compare(a.PageNumbers[0], b.PageNumbers[0]), cmp.Compare(a.Top, b.Top), cmp.Compare(a.Left, b.Left))
			})
		}
		positions[i] = util.LimitCropPositions(boxes, util.MaxPreviewPages)
	}
	return positions, pages
}

// A continuous block must overlap horizontally. Allow up to an inch of
// vertical space for a heading, a rule or a signature within the same block.
func mergeTextRegion(a, b pdf.Position, page []previewBox, owner int) (pdf.Position, bool) {
	const maxGap = 72
	if a.PageNumbers[0] != b.PageNumbers[0] || a.Right <= b.Left || b.Right <= a.Left || b.Top-a.Bottom > maxGap {
		return a, false
	}
	r := a
	r.Left, r.Right, r.Bottom = min(a.Left, b.Left), max(a.Right, b.Right), max(a.Bottom, b.Bottom)
	for _, other := range page {
		if other.owner == owner {
			continue
		}
		left, right := max(r.Left, other.Left), min(r.Right, other.Right)
		top, bottom := max(r.Top, other.Top), min(r.Bottom, other.Bottom)
		// Shared lines already inside either source are safe to retain.
		if left < right && top < bottom &&
			!(left >= a.Left && right <= a.Right && bottom <= a.Bottom) &&
			!(left >= b.Left && right <= b.Right && top >= b.Top && bottom <= b.Bottom) {
			return a, false
		}
	}
	return r, true
}

func textPreviewRegions(positions []pdf.Position, pages map[int][]previewBox, owner int) []util.TextRegion {
	var regions []pdf.Position
	for _, pos := range positions {
		r, keep := pos, len(regions)
		page := pages[pos.PageNumbers[0]]
		// A wide row can expand the last region over earlier fields. Fold
		// those fields in only if the whole merge preserves reading order
		// and stays clear of other chunks. Otherwise keep the row separate.
		for i := keep - 1; i >= 0; i-- {
			prev := regions[i]
			if prev.PageNumbers[0] != r.PageNumbers[0] {
				break
			}
			if i < len(regions)-1 && (prev.Bottom <= r.Top || prev.Right <= r.Left || prev.Left >= r.Right) {
				continue
			}
			merged, ok := mergeTextRegion(prev, r, page, owner)
			if !ok || i != keep-1 {
				r, keep = pos, len(regions)
				break
			}
			r, keep = merged, i
		}
		regions = append(regions[:keep], r)
	}
	padded := make([]util.TextRegion, len(regions))
	for i, r := range regions {
		p := padTextRegion(r, pages[r.PageNumbers[0]], owner)
		// Split the gap between separate crops of this chunk. Neither
		// padding nor line correction may render the same rows twice.
		for j := i - 1; j >= 0 && regions[j].PageNumbers[0] == r.PageNumbers[0]; j-- {
			prev := &padded[j]
			if regions[j].Bottom > r.Top || prev.Right <= p.Left || prev.Left >= p.Right {
				continue
			}
			mid := (regions[j].Bottom + r.Top) / 2
			prev.Bottom, prev.MaxBottom = min(prev.Bottom, mid), min(prev.MaxBottom, mid)
			p.Top, p.MinTop = max(p.Top, mid), max(p.MinTop, mid)
		}
		padded[i] = p
	}
	return padded
}

// Leave room for rules extending past a heading, without widening a short
// label to the full page. Adjacent text slices may share one rasterized line.
func padTextRegion(r pdf.Position, page []previewBox, owner int) util.TextRegion {
	const margin = 4
	p := util.TextRegion{Position: r, MaxBottom: math.MaxFloat64}
	sideMargin := func(b pdf.Position) float64 { return (b.Right-b.Left)/10 + margin }
	room := sideMargin(r)
	p.Left, p.Right = max(0, r.Left-room), r.Right+room
	for _, b := range page {
		if b.Top >= r.Bottom || b.Bottom <= r.Top {
			continue
		}
		if b.Right <= r.Left && b.Right+sideMargin(b.Position) >= p.Left {
			p.Left = r.Left
		}
		if b.Left >= r.Right && b.Left-sideMargin(b.Position) <= p.Right {
			p.Right = r.Right
		}
	}
	// Only neighbors inside the final width can limit vertical correction.
	p.Top, p.Bottom = max(0, r.Top-margin), r.Bottom+margin
	for _, b := range page {
		if b.owner == owner || b.Right <= p.Left || b.Left >= p.Right {
			continue
		}
		switch {
		case b.Bottom <= r.Top:
			p.Top = max(p.Top, b.Bottom)
			if b.media || b.Bottom < r.Top {
				p.MinTop = max(p.MinTop, b.Bottom)
			}
		case b.Top >= r.Bottom:
			p.Bottom = min(p.Bottom, b.Top)
			if b.media || b.Top > r.Bottom {
				p.MaxBottom = min(p.MaxBottom, b.Top)
			}
		case b.media:
			// Already overlapping media: retain source pixels without growing into it.
			return util.TextRegion{Position: r, MinTop: r.Top, MaxBottom: r.Bottom}
		}
	}
	return p
}

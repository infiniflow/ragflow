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
		boxes := indexPageBoxes(pages, raw, i, body, media)
		positions[i] = util.LimitCropPositions(boxes, util.MaxPreviewPages)
	}
	return positions, pages
}

// Deduplicate text after splitting page spans. The two position fields
// can encode the same page as either 1 or [1].
func indexPageBoxes(pages map[int][]previewBox, raw []pdf.Position, owner, body int, media bool) []pdf.Position {
	var boxes []pdf.Position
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
			isMedia := media || n >= body
			if !isMedia {
				key := [5]float64{float64(pn), b.Left, b.Right, b.Top, b.Bottom}
				if seen[key] {
					continue
				}
				seen[key] = true
			}
			pages[pn] = append(pages[pn], previewBox{b, owner, isMedia})
			if !media {
				boxes = append(boxes, b)
			}
		}
	}
	if media {
		return raw
	}
	slices.SortStableFunc(boxes, func(a, b pdf.Position) int {
		return cmp.Or(cmp.Compare(a.PageNumbers[0], b.PageNumbers[0]), cmp.Compare(a.Top, b.Top), cmp.Compare(a.Left, b.Left))
	})
	return boxes
}

func overlapsX(a, b pdf.Position) bool {
	return a.Left < b.Right && b.Left < a.Right
}

func containsBox(outer, inner pdf.Position) bool {
	return outer.Left <= inner.Left && outer.Right >= inner.Right && outer.Top <= inner.Top && outer.Bottom >= inner.Bottom
}

// A continuous block must overlap horizontally. Allow up to an inch of
// vertical space for a heading, a rule or a signature within the same block.
func mergeTextRegion(a, b pdf.Position, page []previewBox, owner int) (pdf.Position, bool) {
	const maxGap = 72
	if a.PageNumbers[0] != b.PageNumbers[0] || !overlapsX(a, b) || b.Top-a.Bottom > maxGap {
		return a, false
	}
	r := a
	r.Left, r.Right, r.Bottom = min(a.Left, b.Left), max(a.Right, b.Right), max(a.Bottom, b.Bottom)
	for _, other := range page {
		if other.owner == owner {
			continue
		}
		shared := pdf.Position{
			Left: max(r.Left, other.Left), Right: min(r.Right, other.Right),
			Top: max(r.Top, other.Top), Bottom: min(r.Bottom, other.Bottom),
		}
		// Shared lines already inside either source are safe to retain.
		if shared.Left < shared.Right && shared.Top < shared.Bottom && !containsBox(a, shared) && !containsBox(b, shared) {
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
			if i < len(regions)-1 && (prev.Bottom <= r.Top || !overlapsX(prev, r)) {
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
	return padTextRegions(regions, pages, owner)
}

func padTextRegions(regions []pdf.Position, pages map[int][]previewBox, owner int) []util.TextRegion {
	padded := make([]util.TextRegion, len(regions))
	// Link overlapping source boxes to the earliest crop in reading order.
	// Compare the original boxes so a group's empty corners cannot join it to another field.
	parent := make([]int, len(regions))
	root := func(i int) int {
		for parent[i] != i {
			i = parent[i]
		}
		return i
	}
	for i, r := range regions {
		parent[i] = i
		p := padTextRegion(r, pages[r.PageNumbers[0]], owner)
		for j := i - 1; j >= 0 && regions[j].PageNumbers[0] == r.PageNumbers[0]; j-- {
			prev := &padded[j]
			if !overlapsX(prev.Position, p.Position) {
				continue
			}
			if regions[j].Bottom > r.Top {
				a, b := root(j), root(i)
				parent[max(a, b)] = min(a, b)
				continue
			}
			// Neither padding nor line correction may cross the gap's midpoint.
			mid := (regions[j].Bottom + r.Top) / 2
			prev.Bottom, prev.MaxBottom = min(prev.Bottom, mid), min(prev.MaxBottom, mid)
			p.Top, p.MinTop = max(p.Top, mid), max(p.MinTop, mid)
		}
		padded[i] = p
	}
	for i := len(padded) - 1; i > 0; i-- {
		if j := root(i); j != i {
			addOverlappingPart(&padded[j], padded[i])
			padded = slices.Delete(padded, i, i+1)
		}
	}
	return padded
}

// An outside box blocked a rectangular merge. Keep the exact union so
// neither side loses its own pixels on shared rows.
func addOverlappingPart(a *util.TextRegion, b util.TextRegion) {
	if len(a.Parts) == 0 {
		a.Parts = []pdf.Position{a.Position}
	}
	a.Parts = append(a.Parts, b.Position)
	a.Left, a.Right = min(a.Left, b.Left), max(a.Right, b.Right)
	if b.Top < a.Top {
		a.Top, a.MinTop = b.Top, b.MinTop
	} else if b.Top == a.Top {
		a.MinTop = max(a.MinTop, b.MinTop)
	}
	if b.Bottom > a.Bottom {
		a.Bottom, a.MaxBottom = b.Bottom, b.MaxBottom
	} else if b.Bottom == a.Bottom {
		a.MaxBottom = min(a.MaxBottom, b.MaxBottom)
	}
}

const previewMargin = 4

// Leave room for rules extending past a heading, without widening a short
// label to the full page. Adjacent text slices may share one rasterized line.
func padTextSides(r pdf.Position, page []previewBox) pdf.Position {
	p := r
	sideMargin := func(b pdf.Position) float64 { return (b.Right-b.Left)/10 + previewMargin }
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
	return p
}

// Only neighbors inside the final width can limit vertical correction.
func padTextRegion(r pdf.Position, page []previewBox, owner int) util.TextRegion {
	p := util.TextRegion{Position: padTextSides(r, page), MaxBottom: math.MaxFloat64}
	p.Top, p.Bottom = max(0, r.Top-previewMargin), r.Bottom+previewMargin
	for _, b := range page {
		if b.owner == owner || !overlapsX(b.Position, p.Position) {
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

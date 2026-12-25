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

// Package imageparser runs a standalone image through the DeepDoc page
// pipeline. An image is a one-page document with no embedded characters, so
// OCR, layout analysis, table structure recognition, reading order, and table
// construction all reuse the PDF page path.
package imageparser

import (
	"context"
	"errors"
	"image"
	"math"
	"strings"

	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	util "ragflow/internal/deepdoc/parser/pdf/util"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/entity"
	"ragflow/internal/parser/tableutil"
)

// BlockKind identifies one structured block in reading order.
type BlockKind uint8

const (
	BlockText BlockKind = iota
	BlockTable
	BlockImage
)

// Block is one text, table, or image block. Image is the table or figure crop
// for the chunk preview; it is nil for text blocks.
type Block struct {
	Kind  BlockKind
	Text  string
	Table *entity.TableData
	Image image.Image
}

// ParseViaPageService parses an image through the unified page parser. The
// image and an empty text layer are passed as a Go-level PageInput at DLA zoom;
// the returned boxes and tables are converted into reading-order blocks using
// the same table-HTML reconstruction as the PDF path.
func ParseViaPageService(ctx context.Context, img image.Image, pageParser deepdocpdf.PageParser) ([]Block, error) {
	if img == nil {
		return nil, errors.New("image parse: nil image")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pageParser == nil {
		return nil, errors.New("image parse: page parser unavailable")
	}
	// The image is already a page render at DLA scale, so the page service must
	// interpret its boxes in that scale. Passing Zoom=1 makes the service emit
	// pixel-space boxes that cropSection multiplies by DlaScale again, landing
	// tables/figures at 3x their position. DlaScale keeps remote coordinates in
	// the same PDF-point space as the in-process path. Encoding is the remote
	// parser's job; the pipeline hands the image.Image straight through.
	in := deepdoctype.PageInput{
		PageNumber: 0,
		Image:      img,
		Zoom:       deepdoctype.DlaScale,
		Features:   []deepdoctype.PageFeature{deepdoctype.PageFeatureOCR, deepdoctype.PageFeatureLayout},
	}
	res, err := pageParser.ParsePage(ctx, in)
	if err != nil {
		return nil, err
	}
	if res.Err != "" {
		return nil, errors.New(res.Err)
	}
	// Use the full single-page assembly (same chain PDF pages run) so dedup,
	// merge and figure consolidation apply. Passing raw res.Boxes lets the
	// wrapper do the single ExtractTableAndReplace.
	sections, err := deepdocpdf.AssemblePageSections(ctx, res.Boxes, res.Tables,
		res.PageHeight, res.MedianH, res.MedianW, res.IsEnglish,
		deepdoctype.DefaultParserConfig())
	if err != nil {
		return nil, err
	}
	return blocksFromSections(img, sections), nil
}

// blocksFromSections converts the page pipeline's sections into image blocks.
// Table sections carry table HTML, figure sections carry a crop region, and
// text sections keep their OCR text.
func blocksFromSections(img image.Image, sections []deepdoctype.Section) []Block {
	blocks := make([]Block, 0, len(sections))
	for _, section := range sections {
		switch section.LayoutType {
		case deepdoctype.LayoutTypeTable:
			table, err := tableutil.ParseTableHTML(section.Text)
			if err == nil && table != nil && len(table.Grid) > 0 {
				blocks = append(blocks, Block{
					Kind:  BlockTable,
					Table: table,
					Image: cropSection(img, section.Positions),
				})
				continue
			}
			// A DLA table region can keep its plain OCR text when TSR produced
			// no cells: no table HTML replaces the boxes, but they still carry
			// LayoutType=table. Preserve that text instead of dropping it.
			lower := strings.ToLower(section.Text)
			if strings.Contains(lower, "<table") || strings.Contains(lower, "<tr") {
				continue
			}

		case deepdoctype.LayoutTypeFigure:
			if crop := cropSection(img, section.Positions); crop != nil {
				blocks = append(blocks, Block{
					Kind:  BlockImage,
					Text:  strings.TrimSpace(section.Text),
					Image: crop,
				})
				continue
			}
		}

		if text := strings.TrimSpace(section.Text); text != "" {
			blocks = append(blocks, Block{Kind: BlockText, Text: text})
		}
	}
	return blocks
}

// cropSection crops the first position, which is the table region. Caption
// positions appended by MergeCaptions follow it.
func cropSection(img image.Image, positions []deepdoctype.Position) image.Image {
	if img == nil || len(positions) == 0 {
		return nil
	}
	position := positions[0]
	return cropImage(img,
		position.Left*deepdoctype.DlaScale,
		position.Top*deepdoctype.DlaScale,
		position.Right*deepdoctype.DlaScale,
		position.Bottom*deepdoctype.DlaScale)
}

func cropImage(img image.Image, x0, y0, x1, y1 float64) image.Image {
	bounds := img.Bounds()
	left := min(max(int(math.Floor(x0)), bounds.Min.X), bounds.Max.X)
	top := min(max(int(math.Floor(y0)), bounds.Min.Y), bounds.Max.Y)
	right := min(max(int(math.Ceil(x1)), bounds.Min.X), bounds.Max.X)
	bottom := min(max(int(math.Ceil(y1)), bounds.Min.Y), bounds.Max.Y)
	if left >= right || top >= bottom {
		return nil
	}
	return util.FastCrop(img, left, top, right, bottom)
}

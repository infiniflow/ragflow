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

package pdf

import (
	"context"
	"fmt"

	doctype "ragflow/internal/deepdoc/parser/type"
)

// LocalPageParser parses a page in-process by handing the caller's image.Image
// straight to ParsePageFromRender (no JPEG round-trip).
type LocalPageParser struct {
	parser          *Parser
	analyzerFactory func() (doctype.DocAnalyzer, bool)
}

// NewLocalPageParser builds an in-process page parser.
func NewLocalPageParser(p *Parser, factory func() (doctype.DocAnalyzer, bool)) *LocalPageParser {
	return &LocalPageParser{parser: p, analyzerFactory: factory}
}

// ParsePage parses one page locally. The caller's image.Image goes straight
// into ParsePageFromRender — no JPEG encode/decode round-trip. If no in-process
// analyzer is available (e.g. a non-cgo build), it fails loud instead of
// returning an empty page.
func (l *LocalPageParser) ParsePage(ctx context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	if l.analyzerFactory == nil {
		return doctype.PageParseResult{}, fmt.Errorf("deepdoc/pdf: cgo required: no in-process analyzer factory")
	}
	analyzer, ok := l.analyzerFactory()
	if !ok || analyzer == nil {
		return doctype.PageParseResult{}, fmt.Errorf("deepdoc/pdf: cgo required: in-process analyzer unavailable")
	}
	if err := doctype.ValidatePageRequest(in.Features, in.Boxes != nil, in.Region != nil); err != nil {
		return doctype.PageParseResult{}, fmt.Errorf("invalid page request: %w", err)
	}
	res := l.parser.ParsePageFromRender(ctx, in.Image, in.TextLayer, in.PageNumber, in.Zoom, analyzer, in.Features, in.Boxes)
	ApplyRegion(&res, in.Region, in.Zoom)
	return res, nil
}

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

package models

import "context"

// The whole-page prompt from OvisOCR2's reference inference pipeline.
const ovisOCR2PagePrompt = `Extract all readable content from the image in natural human reading order and output the result as a single Markdown document. For charts or images, represent them using an HTML image tag: <img src="images/bbox_{left}_{top}_{right}_{bottom}.jpg" />, where left, top, right, bottom are bounding box coordinates scaled to [0, 1000). Format formulas as LaTeX. Format tables as HTML: <table>...</table>. Transcribe all other text as standard Markdown. Preserve the original text without translation or paraphrasing.`

type ovisOCR2Model struct {
	*pageOCRModel
}

func newOvisOCR2Model(urls map[string]string, suffix URLSuffix) *ovisOCR2Model {
	return &ovisOCR2Model{&pageOCRModel{
		VllmModel:      NewVllmModel(urls, suffix),
		provider:       "OvisOCR2",
		prompt:         ovisOCR2PagePrompt,
		settings:       map[string]any{"temperature": 0, "max_tokens": 16384},
		markdown:       ovisOCR2Markdown,
		collectUsage:   collectModelUsage,
		sameOriginOnly: true,
	}}
}

func (m *ovisOCR2Model) NewInstance(urls map[string]string) ModelDriver {
	return newOvisOCR2Model(urls, m.baseModel.URLSuffix)
}

// OvisOCR2 verifies connectivity through discovery instead of an image probe.
func (m *ovisOCR2Model) VerifyOCRConnection(ctx context.Context, config *APIConfig) error {
	return m.CheckConnection(ctx, config)
}

func ovisOCR2Markdown(text string) string {
	text = normalizeOCRMarkdownWithProse(text, nil, func(s string) string {
		return ovisOCR3Region.ReplaceAllString(s, "")
	})
	text = trimOuterBlankLines(text)
	return collapseOvisRepeatedTail("OvisOCR2", text)
}

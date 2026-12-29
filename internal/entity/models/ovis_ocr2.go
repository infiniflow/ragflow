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

// The whole-page prompt from OvisOCR2's reference inference pipeline.
const ovisOCR2PagePrompt = `Extract all readable content from the image in natural human reading order and output the result as a single Markdown document. For charts or images, represent them using an HTML image tag: <img src="images/bbox_{left}_{top}_{right}_{bottom}.jpg" />, where left, top, right, bottom are bounding box coordinates scaled to [0, 1000). Format formulas as LaTeX. Format tables as HTML: <table>...</table>. Transcribe all other text as standard Markdown. Preserve the original text without translation or paraphrasing.`

var ovisOCR2Spec = wholePageOCRSpec{
	driverName:  "ovisocr2",
	displayName: "OvisOCR2",
	prompt:      ovisOCR2PagePrompt,
	maxEdge:     wholePageOCRDefaultMaxEdge,
	postProcess: ovisOCR2Markdown,
}

func newOvisOCR2Model(baseURL map[string]string, urlSuffix URLSuffix) *wholePageOCRModel {
	return newWholePageOCRModel(baseURL, urlSuffix, ovisOCR2Spec)
}

func ovisOCR2Markdown(text string) string {
	return normalizeOCRMarkdown(text, nil)
}

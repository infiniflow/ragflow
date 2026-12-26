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

// The whole-page prompt from Xiaomi's reference inference pipeline.
const xiaomiPagePrompt = "Extract all information from the main body of the document image and represent it in markdown format, ignoring headers and footers. Tables should be expressed in OTSL format, formulas in the document should be represented using LATEX format, and the parsing should be organized according to the reading order."

type xiaomiOCRModel struct {
	*pageOCRModel
}

func newXiaomiOCRModel(urls map[string]string, suffix URLSuffix) *xiaomiOCRModel {
	return &xiaomiOCRModel{&pageOCRModel{
		VllmModel: NewVllmModel(urls, suffix),
		provider:  "XiaomiOCR",
		prompt:    xiaomiPagePrompt,
		settings: map[string]any{
			"temperature": 0, "top_p": 0.8, "max_tokens": 4096,
			"repetition_penalty": 1.0, "presence_penalty": 0.0,
		},
		markdown:     xiaomiOCRMarkdown,
		collectUsage: collectModelUsage,
	}}
}

func (m *xiaomiOCRModel) NewInstance(urls map[string]string) ModelDriver {
	return newXiaomiOCRModel(urls, m.baseModel.URLSuffix)
}

// XiaomiOCR verifies connectivity through discovery instead of an image probe.
func (m *xiaomiOCRModel) VerifyOCRConnection(ctx context.Context, config *APIConfig) error {
	return m.CheckConnection(ctx, config)
}

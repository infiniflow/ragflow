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

//go:build manual

package models

import "testing"

func newWaferLiveForTest(t *testing.T) (*WaferModel, *APIConfig) {
	t.Helper()
	apiConfig := liveAPIConfig(t, "WAFER_API_KEY")
	return NewWaferModel(
		map[string]string{"default": "https://pass.wafer.ai/v1"},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	), apiConfig
}

func TestWaferLiveChat(t *testing.T) {
	model, apiConfig := newWaferLiveForTest(t)
	requireLiveChat(t, model, apiConfig, "DeepSeek-V4.1-Flash")
}

// Every model the live API lists reports the context length it is served
// with; the listing must carry at least one.
func TestWaferLiveListModels(t *testing.T) {
	model, apiConfig := newWaferLiveForTest(t)

	withLimit := 0
	for _, item := range requireLiveModels(t, model, apiConfig) {
		if item.ContextLength != nil && *item.ContextLength > 0 {
			withLimit++
		}
	}
	if withLimit == 0 {
		t.Fatal("no model carried a context length")
	}
	t.Logf("%d model(s) with a context length", withLimit)
}

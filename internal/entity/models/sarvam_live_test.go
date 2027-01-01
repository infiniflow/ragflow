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

func newSarvamLiveForTest(t *testing.T) (*SarvamModel, *APIConfig) {
	t.Helper()
	apiConfig := liveAPIConfig(t, "SARVAM_API_KEY")
	return NewSarvamModel(
		map[string]string{"default": "https://api.sarvam.ai/v2"},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	), apiConfig
}

func TestSarvamLiveChat(t *testing.T) {
	model, apiConfig := newSarvamLiveForTest(t)
	requireLiveChat(t, model, apiConfig, "sarvam-105b")
}

func TestSarvamLiveListModels(t *testing.T) {
	model, apiConfig := newSarvamLiveForTest(t)
	requireLiveModels(t, model, apiConfig)
}

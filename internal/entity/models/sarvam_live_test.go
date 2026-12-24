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

import (
	"context"
	"os"
	"testing"

	"ragflow/internal/common"
)

func newSarvamLiveForTest(t *testing.T) (*SarvamModel, *APIConfig) {
	t.Helper()
	apiKey := os.Getenv("SARVAM_API_KEY")
	if apiKey == "" {
		t.Skip("SARVAM_API_KEY is not set")
	}
	return NewSarvamModel(
		map[string]string{"default": "https://api.sarvam.ai/v2"},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	), &APIConfig{ApiKey: &apiKey}
}

func TestSarvamLiveChat(t *testing.T) {
	model, apiConfig := newSarvamLiveForTest(t)

	usage := &common.ModelUsage{}
	resp, err := model.ChatWithMessages(
		context.Background(),
		"sarvam-105b",
		[]Message{{Role: "user", Content: "Reply with exactly one word: ok"}},
		apiConfig,
		nil,
		usage,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if resp.Answer == nil || *resp.Answer == "" {
		t.Fatal("empty answer")
	}
	t.Logf("answer=%q usage=%+v", *resp.Answer, usage)
}

func TestSarvamLiveListModels(t *testing.T) {
	model, apiConfig := newSarvamLiveForTest(t)

	list, err := model.ListModels(context.Background(), apiConfig)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("no models returned")
	}
	t.Logf("models=%s", joinModelNames(list, ","))
}

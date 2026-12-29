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

func newWaferLiveForTest(t *testing.T) (*WaferModel, *APIConfig) {
	t.Helper()
	apiKey := os.Getenv("WAFER_API_KEY")
	if apiKey == "" {
		t.Skip("WAFER_API_KEY is not set")
	}
	return NewWaferModel(
		map[string]string{"default": "https://pass.wafer.ai/v1"},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	), &APIConfig{ApiKey: &apiKey}
}

func TestWaferLiveChat(t *testing.T) {
	model, apiConfig := newWaferLiveForTest(t)

	usage := &common.ModelUsage{}
	resp, err := model.ChatWithMessages(
		context.Background(),
		"DeepSeek-V4.1-Flash",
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

func TestWaferLiveListModels(t *testing.T) {
	model, apiConfig := newWaferLiveForTest(t)

	list, err := model.ListModels(context.Background(), apiConfig)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("no models returned")
	}
	withLimit := 0
	for _, item := range list {
		if item.ContextLength != nil && *item.ContextLength > 0 {
			withLimit++
		}
	}
	if withLimit == 0 {
		t.Fatal("no model carried a context length")
	}
	t.Logf("models=%s (%d with a context length)", joinModelNames(list, ","), withLimit)
}

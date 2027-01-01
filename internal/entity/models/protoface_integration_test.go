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

//go:build integration

package models

import (
	"os"
	"testing"

	"ragflow/internal/common"
)

func TestProtofaceLiveChat(t *testing.T) {
	key := os.Getenv("PROTOFACE_API_KEY")
	if key == "" {
		t.Skip("PROTOFACE_API_KEY is required for the live integration test")
	}
	driver := newProtofaceForTest("https://llm.protoface.com/v1")
	apiConfig := &APIConfig{ApiKey: &key}
	assertProtofaceLiveCatalog(t, driver, apiConfig)
	t.Run("nonstreaming", func(t *testing.T) {
		usage := &common.ModelUsage{}
		response, err := driver.ChatWithMessages(t.Context(), protofaceTestModel,
			[]Message{{Role: "user", Content: "Reply with OK."}}, apiConfig,
			&ChatConfig{MaxTokens: new(128), Thinking: new(false)}, usage)
		assertModelChatAnswer(t, response, err, usage)
	})
	t.Run("streaming", func(t *testing.T) {
		usage, stream := &common.ModelUsage{}, &modelChatStream{}
		err := driver.ChatStreamlyWithSender(t.Context(), protofaceTestModel,
			[]Message{{Role: "user", Content: "Reply with OK."}}, apiConfig,
			&ChatConfig{MaxTokens: new(128), Thinking: new(false)}, usage, stream.receive)
		assertModelChatStream(t, stream, err, usage)
	})
}

func assertProtofaceLiveCatalog(t *testing.T, driver *ProtofaceModel, config *APIConfig) {
	t.Helper()
	models, err := driver.ListModels(t.Context(), config)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	for _, model := range models {
		if model.Name == protofaceTestModel {
			return
		}
	}
	t.Fatal("DeepSeek V4.1 Flash missing from the live model list")
}

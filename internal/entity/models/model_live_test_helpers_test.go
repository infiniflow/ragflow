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

// liveAPIConfig returns the API key held in the named environment variable,
// and skips the test when it is not set.
func liveAPIConfig(t *testing.T, envName string) *APIConfig {
	t.Helper()
	apiKey := os.Getenv(envName)
	if apiKey == "" {
		t.Skip(envName + " is not set")
	}
	return &APIConfig{ApiKey: &apiKey}
}

// requireLiveChat sends one short message to modelName through driver and
// fails unless an answer comes back.
func requireLiveChat(t *testing.T, driver ModelDriver, apiConfig *APIConfig, modelName string) {
	t.Helper()
	usage := &common.ModelUsage{}
	messages := []Message{{Role: "user", Content: "Reply with exactly one word: ok"}}
	resp, err := driver.ChatWithMessages(context.Background(), modelName, messages, apiConfig, nil, usage)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if resp.Answer == nil || *resp.Answer == "" {
		t.Fatal("empty answer")
	}
	t.Logf("answer=%q usage=%+v", *resp.Answer, usage)
}

// requireLiveModels lists the models through driver and fails unless at least
// one comes back.
func requireLiveModels(t *testing.T, driver ModelDriver, apiConfig *APIConfig) []ListModelResponse {
	t.Helper()
	list, err := driver.ListModels(context.Background(), apiConfig)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("no models returned")
	}
	t.Logf("models=%s", joinModelNames(list, ","))
	return list
}

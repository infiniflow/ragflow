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

import (
	"fmt"
	"testing"
)

var airubSpec = compatibleProviderSpec{
	name:       "airub",
	configFile: "airub.json",
	chatModel:  "gpt-5.5",
	construct: func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver {
		return NewAirubModel(baseURL, urlSuffix)
	},
}

func TestAirubProvider(t *testing.T) {
	testCompatibleProvider(t, airubSpec)
}

// The output limit goes out as max_completion_tokens for the OpenAI models and
// as max_tokens for the others, never as both, and only when it is configured.
func TestAirubOutputLimitPayload(t *testing.T) {
	limit := 256
	limited := &ChatConfig{MaxTokens: &limit}
	cases := []struct {
		model                       string
		cfg                         *ChatConfig
		maxTokens, completionTokens any
	}{
		{"gpt-5.5", limited, nil, 256.0},
		{"gpt-6.2-astra", limited, nil, 256.0},
		{"claude-haiku-5-5", limited, 256.0, nil},
		{"gpt-5.5", &ChatConfig{}, nil, nil},
		{"gpt-5.5", nil, nil, nil},
	}
	for i, tc := range cases {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d_%s_stream_%t", i, tc.model, stream), func(t *testing.T) {
				gateway := newCompatibleGateway(t)
				body := gateway.sentChatBody(t, airubSpec.driver(gateway.URL), tc.model, tc.cfg, stream)
				if body["max_tokens"] != tc.maxTokens || body["max_completion_tokens"] != tc.completionTokens {
					t.Errorf("max_tokens=%v max_completion_tokens=%v, want %v and %v",
						body["max_tokens"], body["max_completion_tokens"], tc.maxTokens, tc.completionTokens)
				}
				if body["model"] != tc.model || body["stream"] != stream {
					t.Errorf("model=%v stream=%v", body["model"], body["stream"])
				}
			})
		}
	}
}

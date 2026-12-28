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

package cli

import (
	"reflect"
	"testing"
)

func TestParseChatMessageUsesCurrentModel(t *testing.T) {
	p := NewParser("chat message 'hi';")
	cmd, err := p.Parse(APIMode)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if cmd.Type != "api_chat_to_model" {
		t.Fatalf("Command Type = %v, expected api_chat_to_model", cmd.Type)
	}
	if _, ok := cmd.Params["composite_model_name"]; ok {
		t.Fatal("composite_model_name should not be set")
	}
	if _, ok := cmd.Params["model_id"]; ok {
		t.Fatal("model_id should not be set")
	}

	gotMessages, ok := cmd.Params["messages"].([]string)
	if !ok {
		t.Fatalf("messages param has type %T, expected []string", cmd.Params["messages"])
	}
	if !reflect.DeepEqual(gotMessages, []string{"hi"}) {
		t.Fatalf("messages = %v, expected [hi]", gotMessages)
	}
}

func TestParseAddModelWithDimensions(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected *Command
		wantErr  bool
	}{
		{
			name:  "Add model with detailed embedding dimensions",
			input: "add model 'x1 x2 x3 x4 x5' to provider 'vllm' instance 'test' tokens 1024 chat think vision, token 2048 chat, token 1024 think vision, token 0 embedding 2048 64 1024 2048, token 0 embedding 2048;",
			expected: &Command{
				Type: "api_add_custom_model",
				Params: map[string]interface{}{
					"provider_name": "vllm",
					"instance_name": "test",
					"models": []map[string]interface{}{
						{
							"model_name":  "x1",
							"model_types": []string{"chat", "vlm"},
							"max_tokens":  1024,
							"thinking":    true,
						},
						{
							"model_name":  "x2",
							"model_types": []string{"chat"},
							"max_tokens":  2048,
						},
						{
							"model_name":  "x3",
							"model_types": []string{"vlm"},
							"max_tokens":  1024,
							"thinking":    true,
						},
						{
							"model_name":    "x4",
							"model_types":   []string{"embedding"},
							"max_tokens":    0,
							"max_dimension": 2048,
							"dimensions":    []int{64, 1024, 2048},
						},
						{
							"model_name":    "x5",
							"model_types":   []string{"embedding"},
							"max_tokens":    0,
							"max_dimension": 2048,
							"dimensions":    []int{},
						},
					},
				},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(tt.input)
			cmd, err := p.Parse(APIMode)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Parse() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}

			if cmd.Type != tt.expected.Type {
				t.Errorf("Command Type = %v, expected = %v", cmd.Type, tt.expected.Type)
			}

			// Validate provider name
			gotProvider, _ := cmd.Params["provider_name"].(string)
			expectedProvider, _ := tt.expected.Params["provider_name"].(string)
			if gotProvider != expectedProvider {
				t.Errorf("provider_name = %v, expected = %v", gotProvider, expectedProvider)
			}

			// Validate instance name
			gotInstance, _ := cmd.Params["instance_name"].(string)
			expectedInstance, _ := tt.expected.Params["instance_name"].(string)
			if gotInstance != expectedInstance {
				t.Errorf("instance_name = %v, expected = %v", gotInstance, expectedInstance)
			}

			// Validate models
			gotModels, ok1 := cmd.Params["models"].([]map[string]interface{})
			if !ok1 {
				// Try another type just in case type conversion differs
				gotModelsAny, okAny := cmd.Params["models"].([]map[string]any)
				if okAny {
					gotModels = make([]map[string]interface{}, len(gotModelsAny))
					for idx, val := range gotModelsAny {
						gotModels[idx] = val
					}
					ok1 = true
				}
			}
			expectedModels, _ := tt.expected.Params["models"].([]map[string]interface{})

			if !ok1 {
				t.Fatalf("models param not found or has incorrect type: %T", cmd.Params["models"])
			}

			if len(gotModels) != len(expectedModels) {
				t.Fatalf("len(models) = %d, expected = %d", len(gotModels), len(expectedModels))
			}

			for idx := range gotModels {
				gotModel := gotModels[idx]
				expectedModel := expectedModels[idx]

				if gotModel["model_name"] != expectedModel["model_name"] {
					t.Errorf("model[%d].model_name = %v, expected = %v", idx, gotModel["model_name"], expectedModel["model_name"])
				}

				if !reflect.DeepEqual(gotModel["model_types"], expectedModel["model_types"]) {
					t.Errorf("model[%d].model_types = %v, expected = %v", idx, gotModel["model_types"], expectedModel["model_types"])
				}

				if gotModel["max_tokens"] != expectedModel["max_tokens"] {
					t.Errorf("model[%d].max_tokens = %v, expected = %v", idx, gotModel["max_tokens"], expectedModel["max_tokens"])
				}

				if gotModel["thinking"] != expectedModel["thinking"] {
					t.Errorf("model[%d].thinking = %v, expected = %v", idx, gotModel["thinking"], expectedModel["thinking"])
				}

				if gotModel["max_dimension"] != expectedModel["max_dimension"] {
					t.Errorf("model[%d].max_dimension = %v, expected = %v", idx, gotModel["max_dimension"], expectedModel["max_dimension"])
				}

				if expectedModel["dimensions"] != nil {
					if !reflect.DeepEqual(gotModel["dimensions"], expectedModel["dimensions"]) {
						t.Errorf("model[%d].dimensions = %v, expected = %v", idx, gotModel["dimensions"], expectedModel["dimensions"])
					}
				}
			}
		})
	}
}

func TestParseListSyncLogs(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected *Command
		wantErr  bool
	}{
		{
			name:  "LIST SYNC_LOGS",
			input: "LIST SYNC_LOGS;",
			expected: &Command{
				Type:   "api_list_sync_logs",
				Params: map[string]interface{}{},
			},
		},
		{
			name:  "LIST SYNC_LOGS FROM dataset_id",
			input: "LIST SYNC_LOGS FROM 'kb-1';",
			expected: &Command{
				Type: "api_list_sync_logs",
				Params: map[string]interface{}{
					"dataset_id": "kb-1",
				},
			},
		},
		{
			name:  "LIST DATASET name SYNC_LOGS",
			input: "LIST DATASET 'my dataset' SYNC_LOGS;",
			expected: &Command{
				Type: "api_list_sync_logs",
				Params: map[string]interface{}{
					"dataset_name": "my dataset",
				},
			},
		},
		{
			name:  "LIST SYNC_LOGS WITH page and page_size",
			input: "LIST SYNC_LOGS WITH PAGE 2 PAGE_SIZE 50;",
			expected: &Command{
				Type: "api_list_sync_logs",
				Params: map[string]interface{}{
					"page":      2,
					"page_size": 50,
				},
			},
		},
		{
			name:  "LIST SYNC_LOGS FROM dataset_id WITH page",
			input: "LIST SYNC_LOGS FROM 'kb-1' WITH PAGE 3;",
			expected: &Command{
				Type: "api_list_sync_logs",
				Params: map[string]interface{}{
					"dataset_id": "kb-1",
					"page":       3,
				},
			},
		},
		{
			name:  "LIST DATASET name SYNC_LOGS WITH page_size",
			input: "LIST DATASET 'my dataset' SYNC_LOGS WITH PAGE_SIZE 20;",
			expected: &Command{
				Type: "api_list_sync_logs",
				Params: map[string]interface{}{
					"dataset_name": "my dataset",
					"page_size":    20,
				},
			},
		},
		{
			name:    "unknown WITH option",
			input:   "LIST SYNC_LOGS WITH FOO 1;",
			wantErr: true,
		},
		{
			name:    "non-integer WITH option",
			input:   "LIST SYNC_LOGS WITH PAGE 'x';",
			wantErr: true,
		},
		{
			name:    "comma-separated WITH options",
			input:   "LIST SYNC_LOGS WITH PAGE 2, PAGE_SIZE 50;",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(tt.input)
			cmd, err := p.Parse(APIMode)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Parse() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			if cmd.Type != tt.expected.Type {
				t.Errorf("Command Type = %v, expected = %v", cmd.Type, tt.expected.Type)
			}

			gotDatasetID, _ := cmd.Params["dataset_id"].(string)
			expectedDatasetID, _ := tt.expected.Params["dataset_id"].(string)
			if gotDatasetID != expectedDatasetID {
				t.Errorf("dataset_id = %v, expected = %v", gotDatasetID, expectedDatasetID)
			}

			gotDatasetName, _ := cmd.Params["dataset_name"].(string)
			expectedDatasetName, _ := tt.expected.Params["dataset_name"].(string)
			if gotDatasetName != expectedDatasetName {
				t.Errorf("dataset_name = %v, expected = %v", gotDatasetName, expectedDatasetName)
			}

			gotPage, _ := cmd.Params["page"].(int)
			expectedPage, _ := tt.expected.Params["page"].(int)
			if gotPage != expectedPage {
				t.Errorf("page = %v, expected = %v", gotPage, expectedPage)
			}

			gotPageSize, _ := cmd.Params["page_size"].(int)
			expectedPageSize, _ := tt.expected.Params["page_size"].(int)
			if gotPageSize != expectedPageSize {
				t.Errorf("page_size = %v, expected = %v", gotPageSize, expectedPageSize)
			}
		})
	}
}

func TestParseAPIShowModelStats(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		expectedParams map[string]interface{}
		wantErr        bool
	}{
		{
			name:           "default to today",
			input:          "SHOW MODEL STATS;",
			expectedParams: map[string]interface{}{},
		},
		{
			name:           "last 7 days",
			input:          "SHOW MODEL STATS DAYS 7;",
			expectedParams: map[string]interface{}{"days": 7},
		},
		{
			name:           "absolute range",
			input:          "SHOW MODEL STATS FROM '2024-01-01' TO '2024-01-31';",
			expectedParams: map[string]interface{}{"start": "2024-01-01", "end": "2024-01-31"},
		},
		{
			name:           "provider filter",
			input:          "SHOW MODEL STATS DAYS 7 'openai';",
			expectedParams: map[string]interface{}{"days": 7, "provider": "openai"},
		},
		{
			name:           "provider + instance filter",
			input:          "SHOW MODEL STATS DAYS 7 'openai' 'prod';",
			expectedParams: map[string]interface{}{"days": 7, "provider": "openai", "instance": "prod"},
		},
		{
			name:           "provider + instance + model filter",
			input:          "SHOW MODEL STATS DAYS 7 'openai' 'prod' 'gpt-4o';",
			expectedParams: map[string]interface{}{"days": 7, "provider": "openai", "instance": "prod", "model": "gpt-4o"},
		},
		{
			name:           "group by date",
			input:          "SHOW MODEL STATS DAYS 7 BY DATE;",
			expectedParams: map[string]interface{}{"days": 7, "by": "date"},
		},
		{
			name:           "group by model",
			input:          "SHOW MODEL STATS DAYS 7 BY MODEL;",
			expectedParams: map[string]interface{}{"days": 7, "by": "model"},
		},
		{
			name:           "group by instance",
			input:          "SHOW MODEL STATS DAYS 7 BY INSTANCE;",
			expectedParams: map[string]interface{}{"days": 7, "by": "instance"},
		},
		{
			name:           "group by provider",
			input:          "SHOW MODEL STATS DAYS 7 BY PROVIDER;",
			expectedParams: map[string]interface{}{"days": 7, "by": "provider"},
		},
		{
			name:           "provider filter + group by date",
			input:          "SHOW MODEL STATS DAYS 30 'openai' BY DATE;",
			expectedParams: map[string]interface{}{"days": 30, "provider": "openai", "by": "date"},
		},
		{
			name:           "provider + instance filter + group by model",
			input:          "SHOW MODEL STATS DAYS 30 'openai' 'prod' BY MODEL;",
			expectedParams: map[string]interface{}{"days": 30, "provider": "openai", "instance": "prod", "by": "model"},
		},
		{
			name:           "provider + instance + model filter + group by date",
			input:          "SHOW MODEL STATS DAYS 30 'openai' 'prod' 'gpt-4o' BY DATE;",
			expectedParams: map[string]interface{}{"days": 30, "provider": "openai", "instance": "prod", "model": "gpt-4o", "by": "date"},
		},
		{
			name:           "absolute range + provider filter + group by instance",
			input:          "SHOW MODEL STATS FROM '2024-01-01' TO '2024-01-31' 'azure' BY INSTANCE;",
			expectedParams: map[string]interface{}{"start": "2024-01-01", "end": "2024-01-31", "provider": "azure", "by": "instance"},
		},
		{
			name:           "absolute range + group by provider",
			input:          "SHOW MODEL STATS FROM '2024-01-01' TO '2024-01-31' BY PROVIDER;",
			expectedParams: map[string]interface{}{"start": "2024-01-01", "end": "2024-01-31", "by": "provider"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(tt.input)
			cmd, err := p.Parse(APIMode)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Parse() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			if cmd.Type != "api_show_model_stats" {
				t.Fatalf("Command Type = %v, expected api_show_model_stats", cmd.Type)
			}

			if !reflect.DeepEqual(cmd.Params, tt.expectedParams) {
				t.Errorf("Params = %#v, expected %#v", cmd.Params, tt.expectedParams)
			}
		})
	}
}

func TestParseAPIShowGroupStats(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		expectedParams map[string]interface{}
		wantErr        bool
	}{
		{
			name:           "default to today, all groups total",
			input:          "SHOW GROUP STATS;",
			expectedParams: map[string]interface{}{},
		},
		{
			name:           "last 7 days, all groups total",
			input:          "SHOW GROUP STATS DAYS 7;",
			expectedParams: map[string]interface{}{"days": 7},
		},
		{
			name:           "absolute range, all groups total",
			input:          "SHOW GROUP STATS FROM '2024-01-01' TO '2024-01-31';",
			expectedParams: map[string]interface{}{"start": "2024-01-01", "end": "2024-01-31"},
		},
		{
			name:           "specific group, last 7 days total",
			input:          "SHOW GROUP STATS DAYS 7 'rag-default';",
			expectedParams: map[string]interface{}{"days": 7, "group": "rag-default"},
		},
		{
			name:           "specific group, by date",
			input:          "SHOW GROUP STATS DAYS 30 'rag-default' BY DATE;",
			expectedParams: map[string]interface{}{"days": 30, "group": "rag-default", "by": "date"},
		},
		{
			name:           "specific group, by model",
			input:          "SHOW GROUP STATS DAYS 30 'rag-default' BY MODEL;",
			expectedParams: map[string]interface{}{"days": 30, "group": "rag-default", "by": "model"},
		},
		{
			name:           "all groups, by date",
			input:          "SHOW GROUP STATS DAYS 30 BY DATE;",
			expectedParams: map[string]interface{}{"days": 30, "by": "date"},
		},
		{
			name:           "all groups, by group",
			input:          "SHOW GROUP STATS DAYS 30 BY GROUP;",
			expectedParams: map[string]interface{}{"days": 30, "by": "group"},
		},
		{
			name:           "all groups, by model",
			input:          "SHOW GROUP STATS DAYS 30 BY MODEL;",
			expectedParams: map[string]interface{}{"days": 30, "by": "model"},
		},
		{
			name:           "whole month, by group",
			input:          "SHOW GROUP STATS FROM '2024-01-01' TO '2024-01-31' BY GROUP;",
			expectedParams: map[string]interface{}{"start": "2024-01-01", "end": "2024-01-31", "by": "group"},
		},
		{
			name:           "whole month, specific group by date",
			input:          "SHOW GROUP STATS FROM '2024-01-01' TO '2024-01-31' 'rag-default' BY DATE;",
			expectedParams: map[string]interface{}{"start": "2024-01-01", "end": "2024-01-31", "group": "rag-default", "by": "date"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(tt.input)
			cmd, err := p.Parse(APIMode)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Parse() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			if cmd.Type != "api_show_group_stats" {
				t.Fatalf("Command Type = %v, expected api_show_group_stats", cmd.Type)
			}

			if !reflect.DeepEqual(cmd.Params, tt.expectedParams) {
				t.Errorf("Params = %#v, expected %#v", cmd.Params, tt.expectedParams)
			}
		})
	}
}

func TestParseAPIShowGroup(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		expectedParams map[string]interface{}
	}{
		{
			name:           "show a specific group",
			input:          "SHOW GROUP 'rag-default';",
			expectedParams: map[string]interface{}{"group_id": "rag-default"},
		},
		{
			name:           "show a specific group without trailing semicolon",
			input:          "SHOW GROUP 'rag-default'",
			expectedParams: map[string]interface{}{"group_id": "rag-default"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(tt.input)
			cmd, err := p.Parse(APIMode)
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			if cmd.Type != "api_show_model_group" {
				t.Fatalf("Command Type = %v, expected api_show_model_group", cmd.Type)
			}

			if !reflect.DeepEqual(cmd.Params, tt.expectedParams) {
				t.Errorf("Params = %#v, expected %#v", cmd.Params, tt.expectedParams)
			}
		})
	}
}

func TestParseAPIDeleteGroup(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		expectedParams map[string]interface{}
	}{
		{
			name:           "delete a specific group",
			input:          "DELETE GROUP 'rag-default';",
			expectedParams: map[string]interface{}{"group_id": "rag-default"},
		},
		{
			name:           "delete a specific group without trailing semicolon",
			input:          "DELETE GROUP 'rag-default'",
			expectedParams: map[string]interface{}{"group_id": "rag-default"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(tt.input)
			cmd, err := p.Parse(APIMode)
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			if cmd.Type != "api_delete_model_group" {
				t.Fatalf("Command Type = %v, expected api_delete_model_group", cmd.Type)
			}

			if !reflect.DeepEqual(cmd.Params, tt.expectedParams) {
				t.Errorf("Params = %#v, expected %#v", cmd.Params, tt.expectedParams)
			}
		})
	}
}

func TestParseAPIListGroups(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		expectedParams map[string]interface{}
	}{
		{
			name:           "list all groups",
			input:          "LIST GROUPS;",
			expectedParams: map[string]interface{}{},
		},
		{
			name:           "list all groups without trailing semicolon",
			input:          "LIST GROUPS",
			expectedParams: map[string]interface{}{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(tt.input)
			cmd, err := p.Parse(APIMode)
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			if cmd.Type != "api_list_model_groups" {
				t.Fatalf("Command Type = %v, expected api_list_model_groups", cmd.Type)
			}

			if !reflect.DeepEqual(cmd.Params, tt.expectedParams) {
				t.Errorf("Params = %#v, expected %#v", cmd.Params, tt.expectedParams)
			}
		})
	}
}

func TestParseAPICreateGroup(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		expectedParams map[string]interface{}
	}{
		{
			name:           "create a group",
			input:          "CREATE GROUP 'rag-default';",
			expectedParams: map[string]interface{}{"group_name": "rag-default"},
		},
		{
			name:           "create a group without trailing semicolon",
			input:          "CREATE GROUP 'rag-default'",
			expectedParams: map[string]interface{}{"group_name": "rag-default"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(tt.input)
			cmd, err := p.Parse(APIMode)
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			if cmd.Type != "api_create_model_group" {
				t.Fatalf("Command Type = %v, expected api_create_model_group", cmd.Type)
			}

			if !reflect.DeepEqual(cmd.Params, tt.expectedParams) {
				t.Errorf("Params = %#v, expected %#v", cmd.Params, tt.expectedParams)
			}
		})
	}
}

func TestParseChatEffort(t *testing.T) {
	for _, tc := range []struct {
		input    string
		effort   string
		thinking bool
	}{
		{"chat message 'hi';", "default", false},
		{"chat message 'hi' effort none;", "none", false},
		{"think chat message 'hi';", "default", true},
		{"think chat message 'hi' effort none;", "none", true},
		{"think chat message 'hi' effort xHiGh;", "xhigh", true},
		{"chat message 'hi' effort xhigh;", "xhigh", true},
		{"stream chat message 'hi' effort low;", "low", true},
	} {
		t.Run(tc.input, func(t *testing.T) {
			cmd, err := NewParser(tc.input).Parse(APIMode)
			if err != nil {
				t.Fatal(err)
			}
			if cmd.Params["effort"] != tc.effort || cmd.Params["thinking"] != tc.thinking {
				t.Fatalf("unexpected chat settings: %#v", cmd.Params)
			}
		})
	}
}

func TestParseChatOptionsInAnyOrder(t *testing.T) {
	for _, input := range []string{
		"chat effort high verbosity medium message 'hi';",
		"chat verbosity medium message 'hi' effort high;",
		"chat message 'hi' effort high verbosity medium;",
	} {
		t.Run(input, func(t *testing.T) {
			cmd, err := NewParser(input).Parse(APIMode)
			if err != nil {
				t.Fatal(err)
			}
			if cmd.Params["effort"] != "high" || cmd.Params["verbosity"] != "medium" ||
				!reflect.DeepEqual(cmd.Params["messages"], []string{"hi"}) {
				t.Fatalf("unexpected chat parameters: %#v", cmd.Params)
			}
		})
	}
}

func TestXHighRemainsABareSearchTerm(t *testing.T) {
	lexer := NewLexer("SEARCH xhigh ON DATASETS 'kb';")
	lexer.NextToken() // SEARCH
	if token := lexer.NextToken(); token.Type != TokenIdentifier || token.Value != "xhigh" {
		t.Errorf("unexpected search term: %#v", token)
	}

	cmd, err := NewParser("RETRIEVE xhigh ON DATASETS 'kb';").Parse(APIMode)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Type != "search_on_datasets" || cmd.Params["question"] != "xhigh" || cmd.Params["datasets"] != "kb" {
		t.Fatalf("unexpected search command: %#v", cmd)
	}
}

func TestParseTTSOptionsAfterParam(t *testing.T) {
	const command = `tts with "model@instance@provider" text "hello" param '{"speed":1}' `
	for _, tc := range []struct {
		option string
		key    string
		want   any
	}{
		{"play", "play", true},
		{"format wav", "format", "wav"},
		{"save 'audio'", "save_path", "audio"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			cmd, err := NewParser(command + tc.option + ";").Parse(APIMode)
			if err != nil {
				t.Fatal(err)
			}
			if got := cmd.Params[tc.key]; got != tc.want {
				t.Errorf("%s = %v, want %v", tc.key, got, tc.want)
			}
			if got := cmd.Params["param_str"]; got != `{"speed":1}` {
				t.Errorf("param_str = %v", got)
			}
		})
	}
}

// TestParseResyncDataset pins the statement shape RESYNC DATASET '<name>' so a
// future lexer change cannot silently turn the verb into an identifier.
func TestParseResyncDataset(t *testing.T) {
	for _, input := range []string{"RESYNC DATASET 'my dataset';", "RESYNC DATASET 'my dataset'"} {
		t.Run(input, func(t *testing.T) {
			cmd, err := NewParser(input).Parse(APIMode)
			if err != nil {
				t.Fatalf("Parse(%q): %v", input, err)
			}
			if cmd.Type != "api_resync_dataset" {
				t.Fatalf("Type = %q, want api_resync_dataset", cmd.Type)
			}
			if got := cmd.Params["dataset_name"]; got != "my dataset" {
				t.Fatalf("dataset_name = %#v, want \"my dataset\"", got)
			}
		})
	}

	if _, err := NewParser("RESYNC 'my dataset';").Parse(APIMode); err == nil {
		t.Fatal("expected an error when DATASET is missing")
	}
}

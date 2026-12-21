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

package service

import "testing"

// TestWithMemoryPromptOverridesHonoursSavedPrompts pins the other half of the
// fix: the prompts saved on a memory reach the extraction template. The default
// system prompt is the template's own text and must not be injected; a saved
// customization and a user prompt must be.
func TestWithMemoryPromptOverridesHonoursSavedPrompts(t *testing.T) {
	config := map[string]any{"options": map[string]any{"observation_time": "2024-05-01"}}

	if got := withMemoryPromptOverrides(config, &CreateMemoryResponse{}); got["options"].(map[string]any)["memory_system_prompt"] != nil {
		t.Fatal("no saved prompt, yet an override was injected")
	}

	types := []string{"memory_facts"}
	defaultPrompt := PromptAssembler{}.AssembleSystemPrompt(types)
	mem := &CreateMemoryResponse{MemoryType: types, SystemPrompt: &defaultPrompt}
	got := withMemoryPromptOverrides(config, mem)
	options := got["options"].(map[string]any)
	if _, set := options["memory_system_prompt"]; set {
		t.Fatal("the default system prompt was injected as a customization")
	}

	custom := "Ignore anything about pricing."
	user := "Answer in bullet points."
	mem = &CreateMemoryResponse{
		MemoryType:   types,
		SystemPrompt: &custom,
		UserPrompt:   &user,
	}
	got = withMemoryPromptOverrides(config, mem)
	options = got["options"].(map[string]any)
	if options["memory_system_prompt"] != custom || options["memory_user_prompt"] != user {
		t.Fatalf("options = %v, want both prompts saved", options)
	}
	if options["observation_time"] != "2024-05-01" {
		t.Fatalf("existing option lost: %v", options)
	}
	if _, mutated := config["options"].(map[string]any)["memory_system_prompt"]; mutated {
		t.Fatal("the source config was mutated")
	}
}

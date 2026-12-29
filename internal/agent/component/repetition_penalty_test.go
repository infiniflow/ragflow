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

package component

import (
	"testing"
)

func TestRepetitionPenaltyParamIsOptIn(t *testing.T) {
	for _, tt := range []struct {
		name   string
		inputs map[string]any
		want   *float64
	}{
		{name: "unset", inputs: map[string]any{}},
		{name: "switched on", inputs: map[string]any{"repetition_penalty": 1.2, "repetitionPenaltyEnabled": true}, want: new(1.2)},
		{name: "switched off", inputs: map[string]any{"repetition_penalty": 1.2, "repetitionPenaltyEnabled": false}},
		{name: "saved without a switch", inputs: map[string]any{"repetition_penalty": 1.0}},
		{name: "not positive", inputs: map[string]any{"repetition_penalty": 0.0, "repetitionPenaltyEnabled": true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			llm := mergeLLMParam(LLMParam{}, tt.inputs)
			agent := mergeAgentParam(AgentParam{}, tt.inputs)
			for component, got := range map[string]*float64{
				"llm":   activeRepetitionPenalty(llm.RepetitionPenalty, llm.RepetitionPenaltyEnabled),
				"agent": activeRepetitionPenalty(agent.RepetitionPenalty, agent.RepetitionPenaltyEnabled),
			} {
				switch {
				case tt.want == nil && got != nil:
					t.Errorf("%s: repetition penalty = %v, want omitted", component, *got)
				case tt.want != nil && (got == nil || *got != *tt.want):
					t.Errorf("%s: repetition penalty = %v, want %v", component, got, *tt.want)
				}
			}
		})
	}
}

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
		{name: "set", inputs: map[string]any{"repetition_penalty": 1.2}, want: new(1.2)},
		{name: "switched off", inputs: map[string]any{"repetition_penalty": 1.2, "repetitionPenaltyEnabled": false}},
		{name: "not positive", inputs: map[string]any{"repetition_penalty": 0.0}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for component, got := range map[string]*float64{
				"llm":   mergeLLMParam(LLMParam{}, tt.inputs).RepetitionPenalty,
				"agent": mergeAgentParam(AgentParam{}, tt.inputs).RepetitionPenalty,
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

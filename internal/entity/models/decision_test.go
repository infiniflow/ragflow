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
	"math"
	"reflect"
	"testing"
)

func TestDecisionResponseRejectsInvalidAnswers(t *testing.T) {
	request := &DecideRequest{Questions: map[string]Question{
		"urgent":   Noul{Instructions: "Is this urgent?"},
		"team":     Choice{Instructions: "Which team?", Criteria: map[string]string{"billing": "Payments", "support": "Support"}},
		"severity": Score{Instructions: "How severe?", Criteria: []string{"Low", "High"}},
	}}
	for _, tc := range []struct {
		name, id string
		answer   DecisionAnswer
	}{
		{"missing probability", "urgent", DecisionAnswer{Type: "noul"}},
		{"missing answer type", "urgent", DecisionAnswer{Noul: new(0.1)}},
		{"unknown answer type", "urgent", DecisionAnswer{Type: "unexpected", Noul: new(0.1)}},
		{"negative probability", "urgent", DecisionAnswer{Type: "noul", Noul: new(-0.1)}},
		{"probability above one", "urgent", DecisionAnswer{Type: "noul", Noul: new(1.1)}},
		{"nonfinite probability", "urgent", DecisionAnswer{Type: "noul", Noul: new(math.NaN())}},
		{"wrong answer type", "urgent", DecisionAnswer{Type: "choice", Choice: new("billing")}},
		{"unexpected question", "unknown", DecisionAnswer{Type: "noul", Noul: new(0.5)}},
		{"unknown choice", "team", DecisionAnswer{Type: "choice", Choice: new("admin")}},
		{"invalid confidence", "team", DecisionAnswer{Type: "choice", Choice: new("billing"), Confidence: new(2.0)}},
		{"invalid distribution", "team", DecisionAnswer{Type: "choice", Choice: new("billing"), Probabilities: map[string]float64{"billing": -0.2}}},
		{"unknown distribution choice", "team", DecisionAnswer{Type: "choice", Choice: new("billing"), Probabilities: map[string]float64{"admin": 0.5}}},
		{"score outside rubric", "severity", DecisionAnswer{Type: "score", Score: new(2.0)}},
		{"nonfinite score", "severity", DecisionAnswer{Type: "score", Score: new(math.Inf(1))}},
		{"unknown distribution level", "severity", DecisionAnswer{Type: "score", Score: new(0.5), Probabilities: map[string]float64{"2": 0.5}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := finishDecisionResponse(&DecideResponse{Answers: map[string]DecisionAnswer{tc.id: tc.answer}}, request, nil); err == nil {
				t.Fatal("invalid decision answer accepted")
			}
		})
	}
}

func TestDecisionResponsePreservesUnansweredQuestions(t *testing.T) {
	request := &DecideRequest{Questions: map[string]Question{
		"refused": Noul{Instructions: "Is this safe?"},
		"missing": Noul{Instructions: "Is this relevant?"},
	}}
	response, err := finishDecisionResponse(&DecideResponse{Answers: map[string]DecisionAnswer{"refused": {Type: "refusal"}}}, request, nil)
	if err != nil {
		t.Fatal(err)
	}
	if response.Answers["refused"].Type != "refusal" || response.Answers["refused"].Noul != nil {
		t.Fatalf("refusal became a verdict: %+v", response.Answers)
	}
	if _, exists := response.Answers["missing"]; exists {
		t.Fatal("missing answer was fabricated")
	}
}

func TestDecisionQuestionsRejectInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		name    string
		request *DecideRequest
		limit   int
	}{
		{"nil request", nil, 16},
		{"empty questions", &DecideRequest{}, 16},
		{"nil question", &DecideRequest{Questions: map[string]Question{"q": (*Noul)(nil)}}, 16},
		{"empty instructions", &DecideRequest{Questions: map[string]Question{"q": Noul{Instructions: " "}}}, 16},
		{"empty question ID", &DecideRequest{Questions: map[string]Question{" ": Noul{Instructions: "Check"}}}, 16},
		{"one choice", &DecideRequest{Questions: map[string]Question{"q": Choice{Instructions: "Choose", Criteria: map[string]string{"only": "Only"}}}}, 16},
		{"invalid choice description", &DecideRequest{Questions: map[string]Question{"q": Choice{Instructions: "Choose", Criteria: map[string]any{"a": 1, "b": nil}}}}, 16},
		{"empty score level", &DecideRequest{Questions: map[string]Question{"q": Score{Instructions: "Score", Criteria: []string{"Low", ""}}}}, 16},
		{"too many questions", &DecideRequest{Questions: map[string]Question{"a": Noul{Instructions: "Check"}, "b": Noul{Instructions: "Check"}}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decisionQuestions(new("model"), tc.request, tc.limit); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
}

func TestDecisionCapabilityKeepsChatAndVision(t *testing.T) {
	for _, types := range [][]string{{"chat", "decision"}, {"chat", "vision", "decision"}} {
		got := FillMissingModelTypes([]ListModelResponse{{Name: "gpt-6-luna", ModelTypes: types}})
		if len(got) != 1 || !reflect.DeepEqual(got[0].ModelTypes, types) {
			t.Fatalf("capabilities=%v, want %v", got, types)
		}
	}
}

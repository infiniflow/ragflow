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
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"ragflow/internal/common"
)

// decisionQuestions normalizes value and pointer questions before provider serialization.
func decisionQuestions(modelName *string, request *DecideRequest, limit int) (map[string]map[string]any, error) {
	if modelName == nil || strings.TrimSpace(*modelName) == "" {
		return nil, fmt.Errorf("decision: model name is required")
	}
	if request == nil || len(request.Questions) == 0 {
		return nil, fmt.Errorf("decision: questions are required")
	}
	if limit > 0 && len(request.Questions) > limit {
		return nil, fmt.Errorf("decision: at most %d questions are supported", limit)
	}
	questions := make(map[string]map[string]any, len(request.Questions))
	for id, question := range request.Questions {
		if strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("decision: question id cannot be empty")
		}
		var kind string
		var instructions, criteria any
		switch q := question.(type) {
		case Noul:
			kind, instructions, criteria = "noul", q.Instructions, q.Criteria
		case *Noul:
			if q != nil {
				kind, instructions, criteria = "noul", q.Instructions, q.Criteria
			}
		case Choice:
			kind, instructions, criteria = "choice", q.Instructions, q.Criteria
		case *Choice:
			if q != nil {
				kind, instructions, criteria = "choice", q.Instructions, q.Criteria
			}
		case Score:
			kind, instructions, criteria = "score", q.Instructions, q.Criteria
		case *Score:
			if q != nil {
				kind, instructions, criteria = "score", q.Instructions, q.Criteria
			}
		}
		if kind == "" {
			return nil, fmt.Errorf("decision: unsupported or nil question %q", id)
		}
		if instructions == nil {
			return nil, fmt.Errorf("decision: instructions are required for question %q", id)
		}
		if text, ok := instructions.(string); ok && strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("decision: instructions are required for question %q", id)
		}
		if kind == "choice" || kind == "score" {
			data, err := json.Marshal(criteria)
			if err != nil {
				return nil, fmt.Errorf("decision: encode criteria for question %q: %w", id, err)
			}
			if kind == "choice" {
				var choices map[string]any
				if err := json.Unmarshal(data, &choices); err != nil || len(choices) < 2 {
					return nil, fmt.Errorf("decision: question %q requires at least two named choices", id)
				}
				for value, description := range choices {
					if description != nil {
						if _, ok := description.(string); !ok {
							return nil, fmt.Errorf("decision: invalid choice description for question %q", id)
						}
					}
					if strings.TrimSpace(value) == "" {
						return nil, fmt.Errorf("decision: question %q has an empty choice", id)
					}
				}
				criteria = choices
			} else {
				var levels []string
				if err := json.Unmarshal(data, &levels); err != nil || len(levels) < 2 {
					return nil, fmt.Errorf("decision: question %q requires at least two ordered levels", id)
				}
				for _, description := range levels {
					if strings.TrimSpace(description) == "" {
						return nil, fmt.Errorf("decision: question %q has an empty level", id)
					}
				}
				criteria = levels
			}
		}
		questions[id] = map[string]any{"type": kind, "instructions": instructions}
		if criteria != nil {
			questions[id]["criteria"] = criteria
		}
	}
	return questions, nil
}

func decisionInput(state any) (string, error) {
	if text, ok := state.(string); ok {
		return text, nil
	}
	data, err := json.Marshal(state)
	if err != nil {
		return "", fmt.Errorf("decision: encode input: %w", err)
	}
	return string(data), nil
}

func decisionURL(base *BaseModel, config *APIConfig, fallback string) (string, error) {
	suffix := base.URLSuffix.Decision
	if suffix == "" {
		suffix = fallback
	}
	baseURL, err := base.GetBaseURL(config)
	if err != nil {
		return "", err
	}
	if suffix == "/" {
		return baseURL, nil
	}
	if strings.HasSuffix(strings.TrimRight(baseURL, "/"), "/"+strings.Trim(suffix, "/")) {
		return baseURL, nil
	}
	return url.JoinPath(joinURL(baseURL, suffix))
}

func finishDecisionResponse(response *DecideResponse, request *DecideRequest, usage *common.ModelUsage) (*DecideResponse, error) {
	return finishDecisionResponseWithContext(context.Background(), nil, nil, response, request, usage)
}

func finishDecisionResponseWithContext(ctx context.Context, modelName *string, config *APIConfig, response *DecideResponse, request *DecideRequest, usage *common.ModelUsage) (*DecideResponse, error) {
	if len(response.Answers) == 0 {
		return nil, fmt.Errorf("decision: no answers in response")
	}
	probability := func(value float64) bool {
		return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
	}
	questions, err := decisionQuestions(new("response"), request, 0)
	if err != nil {
		return nil, err
	}
	for id, answer := range response.Answers {
		if answer.Noul != nil && !probability(*answer.Noul) {
			return nil, fmt.Errorf("decision: invalid probability for question %q", id)
		}
		if answer.Confidence != nil && !probability(*answer.Confidence) {
			return nil, fmt.Errorf("decision: invalid confidence for question %q", id)
		}
		for _, value := range answer.Probabilities {
			if !probability(value) {
				return nil, fmt.Errorf("decision: invalid distribution for question %q", id)
			}
		}
		if answer.Score != nil && (math.IsNaN(*answer.Score) || math.IsInf(*answer.Score, 0) || *answer.Score < 0) {
			return nil, fmt.Errorf("decision: invalid score for question %q", id)
		}
		if _, requested := request.Questions[id]; !requested {
			return nil, fmt.Errorf("decision: unexpected answer %q", id)
		}
		if answer.Type != "refusal" && answer.Type != questions[id]["type"] {
			return nil, fmt.Errorf("decision: wrong answer type for question %q", id)
		}
		switch answer.Type {
		case "noul":
			if answer.Noul == nil {
				return nil, fmt.Errorf("decision: missing probability for question %q", id)
			}
		case "choice":
			if answer.Choice == nil {
				return nil, fmt.Errorf("decision: missing choice for question %q", id)
			}
			criteria := questions[id]["criteria"].(map[string]any)
			if _, ok := criteria[*answer.Choice]; !ok {
				return nil, fmt.Errorf("decision: unknown choice for question %q", id)
			}
			for value := range answer.Probabilities {
				if _, ok := criteria[value]; !ok {
					return nil, fmt.Errorf("decision: unknown distribution choice for question %q", id)
				}
			}
		case "score":
			if answer.Score == nil {
				return nil, fmt.Errorf("decision: missing score for question %q", id)
			}
			levels := len(questions[id]["criteria"].([]string))
			if *answer.Score > float64(levels-1) {
				return nil, fmt.Errorf("decision: score exceeds rubric for question %q", id)
			}
			for value := range answer.Probabilities {
				index, err := strconv.Atoi(value)
				if err != nil || index < 0 || index >= levels {
					return nil, fmt.Errorf("decision: unknown distribution level for question %q", id)
				}
			}
		}
	}
	id := response.ID
	if id == "" {
		id = response.RequestID
	}
	info := ModelInfoFromContext(ctx)
	usage = resolveModelUsage(ctx, usage, modelName, config, info, "decision")
	recordResponseUsageWithContext(ctx, usage, id, &TokenUsage{PromptTokens: response.Usage.InputTokens, CompletionTokens: response.Usage.OutputTokens, TotalTokens: response.Usage.InputTokens + response.Usage.OutputTokens}, "decision")
	return response, nil
}

func (b *BaseModel) decideMap(ctx context.Context, modelName *string, request *DecideRequest, config *APIConfig, usage *common.ModelUsage, suffix string, input bool, limit int) (*DecideResponse, error) {
	if err := b.APIConfigCheck(config); err != nil {
		return nil, err
	}
	questions, err := decisionQuestions(modelName, request, limit)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"model": *modelName, "questions": questions}
	if input {
		for _, question := range questions {
			if criteria, ok := question["criteria"].(*NoulCriteria); ok && criteria != nil {
				question["criteria"] = map[string]any{"true_description": criteria.True, "false_description": criteria.False}
			}
		}
		text, err := decisionInput(request.State)
		if err != nil {
			return nil, err
		}
		payload["input"] = text
	} else {
		payload["state"] = request.State
	}
	url, err := decisionURL(b, config, suffix)
	if err != nil {
		return nil, err
	}
	body, err := b.doRequest(ctx, url, config, payload, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}
	var response struct {
		DecideResponse
		Usage struct {
			InputTokens       int `json:"input_tokens"`
			OutputTokens      int `json:"output_tokens"`
			TotalInputTokens  int `json:"total_input_tokens"`
			TotalOutputTokens int `json:"total_output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("decision: decode response: %w", err)
	}
	response.DecideResponse.Usage.InputTokens = response.Usage.InputTokens
	if response.Usage.TotalInputTokens != 0 {
		response.DecideResponse.Usage.InputTokens = response.Usage.TotalInputTokens
	}
	response.DecideResponse.Usage.OutputTokens = response.Usage.OutputTokens
	if response.Usage.TotalOutputTokens != 0 {
		response.DecideResponse.Usage.OutputTokens = response.Usage.TotalOutputTokens
	}
	return finishDecisionResponseWithContext(ctx, modelName, config, &response.DecideResponse, request, usage)
}

func openAIDecisionQuestions(questions map[string]map[string]any) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(questions))
	for _, id := range slices.Sorted(maps.Keys(questions)) {
		q := questions[id]
		question := map[string]any{"name": id, "type": q["type"], "instructions": q["instructions"]}
		switch q["type"] {
		case "noul":
			question["type"] = "predicate"
			if criteria, ok := q["criteria"].(*NoulCriteria); ok && criteria != nil {
				text, err := decisionInput(q["instructions"])
				if err != nil {
					return nil, err
				}
				rubric, err := json.Marshal(criteria)
				if err != nil {
					return nil, fmt.Errorf("decision: encode criteria: %w", err)
				}
				question["instructions"] = text + "\nCriteria: " + string(rubric)
			}
		case "choice":
			data, err := json.Marshal(q["criteria"])
			if err != nil {
				return nil, fmt.Errorf("decision: encode choices: %w", err)
			}
			var criteria map[string]any
			if err := json.Unmarshal(data, &criteria); err != nil || len(criteria) < 2 {
				return nil, fmt.Errorf("decision: question %q requires at least two choices", id)
			}
			choices := make([]map[string]any, 0, len(criteria))
			for _, value := range slices.Sorted(maps.Keys(criteria)) {
				choice := map[string]any{"value": value}
				if criteria[value] != nil && criteria[value] != "" {
					choice["description"] = criteria[value]
				}
				choices = append(choices, choice)
			}
			question["choices"] = choices
		case "score":
			data, err := json.Marshal(q["criteria"])
			if err != nil {
				return nil, fmt.Errorf("decision: encode levels: %w", err)
			}
			var criteria []string
			if err := json.Unmarshal(data, &criteria); err != nil || len(criteria) < 2 {
				return nil, fmt.Errorf("decision: question %q requires at least two ordered levels", id)
			}
			levels := make([]map[string]any, 0, len(criteria))
			for _, description := range criteria {
				levels = append(levels, map[string]any{"label": description})
			}
			question["levels"] = levels
		}
		out = append(out, question)
	}
	return out, nil
}

func (b *BaseModel) decideOpenAI(ctx context.Context, modelName *string, request *DecideRequest, config *APIConfig, usage *common.ModelUsage) (*DecideResponse, error) {
	if err := b.APIConfigCheck(config); err != nil {
		return nil, err
	}
	questions, err := decisionQuestions(modelName, request, 400)
	if err != nil {
		return nil, err
	}
	wireQuestions, err := openAIDecisionQuestions(questions)
	if err != nil {
		return nil, err
	}
	input, err := decisionInput(request.State)
	if err != nil {
		return nil, err
	}
	url, err := decisionURL(b, config, "v1/decisions")
	if err != nil {
		return nil, err
	}
	body, err := b.doRequest(ctx, url, config, map[string]any{"model": *modelName, "input": input, "questions": wireQuestions}, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}
	var wire struct {
		ID      string `json:"id"`
		Answers []struct {
			Name          string   `json:"name"`
			Type          string   `json:"type"`
			Probability   *float64 `json:"probability"`
			Choice        *string  `json:"choice"`
			Score         *float64 `json:"score"`
			Confidence    *float64 `json:"confidence"`
			Probabilities []struct {
				Value       any     `json:"value"`
				Label       string  `json:"label"`
				Probability float64 `json:"probability"`
			} `json:"probabilities"`
		} `json:"answers"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, fmt.Errorf("decision: decode response: %w", err)
	}
	response := &DecideResponse{ID: wire.ID, Answers: make(map[string]DecisionAnswer, len(wire.Answers))}
	response.Usage.InputTokens, response.Usage.OutputTokens = wire.Usage.InputTokens, wire.Usage.OutputTokens
	for _, answer := range wire.Answers {
		if _, duplicate := response.Answers[answer.Name]; duplicate {
			return nil, fmt.Errorf("decision: duplicate answer %q", answer.Name)
		}
		normalized := DecisionAnswer{Type: answer.Type, Choice: answer.Choice, Score: answer.Score, Confidence: answer.Confidence}
		if answer.Type == "predicate" {
			normalized.Type, normalized.Noul = "noul", answer.Probability
		}
		if len(answer.Probabilities) > 0 {
			normalized.Probabilities = make(map[string]float64, len(answer.Probabilities))
			for _, probability := range answer.Probabilities {
				value := fmt.Sprint(probability.Value)
				if _, duplicate := normalized.Probabilities[value]; duplicate {
					return nil, fmt.Errorf("decision: duplicate probability for question %q", answer.Name)
				}
				normalized.Probabilities[value] = probability.Probability
				if probability.Label != "" {
					if normalized.Legend == nil {
						normalized.Legend = make(map[string]string)
					}
					normalized.Legend[value] = probability.Label
				}
			}
		}
		response.Answers[answer.Name] = normalized
	}
	return finishDecisionResponseWithContext(ctx, modelName, config, response, request, usage)
}

func decisionCatalogTypes(providerName string, models []ListModelResponse) []ListModelResponse {
	pm := GetProviderManager()
	if pm == nil {
		return models
	}
	provider := pm.FindProvider(providerName)
	if provider == nil {
		return models
	}
	for i := range models {
		catalog := pm.FindModel(provider, models[i].Name)
		if catalog != nil && slices.Contains(catalog.ModelTypes, "decision") {
			models[i].ModelTypes = slices.Clone(catalog.ModelTypes)
		}
	}
	return models
}

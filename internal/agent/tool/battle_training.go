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

package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const (
	battleTrainingToolName        = "battle_training"
	battleTrainingToolDescription = "Read-only battle.training arena data: ranked ladder standings, one bot profile, recent finished matches, or matches running live. Public API, no API key required."
	battleTrainingBaseURL         = "https://api.battle.training"
	battleTrainingMaxResponse     = 2 << 20
	battleTrainingDefaultLimit    = 20
	battleTrainingMaxLimit        = 100
)

var battleTrainingOperations = []string{"ladder", "bot", "matches", "live"}

type battleTrainingParams struct {
	Operation string `json:"operation,omitempty" enum:"ladder,bot,matches,live" doc:"Data to fetch. Defaults to ladder."`
	BotName   string `json:"bot_name,omitempty" doc:"Bot name. Required for operation bot; optional filter for matches."`
	Limit     int    `json:"limit,omitempty" doc:"Maximum ladder entries or matches to return (1-100, default 20)."`
	TopN      int    `json:"top_n,omitempty" doc:"Alias for limit, used by the Canvas debug form."`
}

type battleTrainingDefaults struct {
	Operation string
	BotName   string
	Limit     int
}

type battleTrainingEnvelope struct {
	Operation string          `json:"operation,omitempty"`
	Items     json.RawMessage `json:"items,omitempty"`
	Error     string          `json:"_ERROR,omitempty"`
}

var _ ToolComponent = (*BattleTrainingTool)(nil)

// BattleTrainingTool reads the public battle.training arena API.
type BattleTrainingTool struct {
	helper   *HTTPHelper
	baseURL  string
	defaults battleTrainingDefaults
}

// NewBattleTrainingTool creates a battle.training client. The API is
// public and read-only, so no credential is configured or sent.
func NewBattleTrainingTool() *BattleTrainingTool {
	return newBattleTrainingTool(nil, battleTrainingDefaults{})
}

func newBattleTrainingTool(helper *HTTPHelper, defaults battleTrainingDefaults) *BattleTrainingTool {
	if helper == nil {
		helper = NewHTTPHelper()
	}
	helper.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &BattleTrainingTool{helper: helper, baseURL: battleTrainingBaseURL, defaults: defaults}
}

// Info returns the tool's metadata for the chat model.
func (b *BattleTrainingTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(battleTrainingToolName, battleTrainingToolDescription, battleTrainingParams{})
}

// ComponentSpec returns the BattleTraining Canvas surface.
func (b *BattleTrainingTool) ComponentSpec() ComponentSpec {
	spec := BuildComponentSpec(battleTrainingParams{})
	spec.Outputs = map[string]string{
		"formalized_content": "battle.training result as JSON text for downstream prompts.",
		"json":               "battle.training result object (ladder, bot, matches, or live).",
	}
	spec.InputForm = map[string]any{
		"query":     map[string]any{"name": "Query", "type": "line"},
		"operation": map[string]any{"name": "Operation", "type": "options", "value": "ladder", "options": battleTrainingOperations},
		"bot_name":  map[string]any{"name": "Bot name", "type": "line"},
		"top_n":     map[string]any{"name": "Top N", "type": "number", "value": battleTrainingDefaultLimit},
	}
	return spec
}

// BuildComponentOutputs converts the tool envelope into Canvas outputs.
// API failures stay visible as formalized_content instead of failing the node.
func (b *BattleTrainingTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	if msg, ok := envelope["_ERROR"].(string); ok && msg != "" {
		return map[string]any{"formalized_content": msg, "json": map[string]any{"_ERROR": msg}}
	}
	items := envelope["items"]
	encoded, err := json.Marshal(items)
	if err != nil {
		encoded = []byte("{}")
	}
	return map[string]any{"formalized_content": string(encoded), "json": items}
}

// InvokableRun dispatches one read-only battle.training API call.
func (b *BattleTrainingTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	p, err := mergeBattleTrainingArgs(b.defaults, argsJSON)
	if err != nil {
		return battleTrainingErrJSON(err)
	}
	endpoint, operation, limit, err := buildBattleTrainingRequest(b.baseURL, p)
	if err != nil {
		return battleTrainingErrJSON(err)
	}
	raw, err := b.fetchBattleTraining(ctx, endpoint)
	if err != nil {
		return battleTrainingErrJSON(err)
	}
	items, err := trimBattleTrainingResponse(operation, raw, limit)
	if err != nil {
		return battleTrainingErrJSON(err)
	}
	output, err := json.Marshal(battleTrainingEnvelope{Operation: operation, Items: items})
	if err != nil {
		return battleTrainingErrJSON(fmt.Errorf("battle_training: encode result: %w", err))
	}
	return string(output), nil
}

// mergeBattleTrainingArgs overlays model arguments on the node defaults and
// normalizes the limit/top_n alias pair into Limit, the single field the
// request builder reads. An explicit limit wins over top_n.
func mergeBattleTrainingArgs(defaults battleTrainingDefaults, argsJSON string) (battleTrainingParams, error) {
	p := battleTrainingParams{
		Operation: defaults.Operation,
		BotName:   defaults.BotName,
		Limit:     defaults.Limit,
	}
	if strings.TrimSpace(argsJSON) == "" {
		return p, nil
	}
	var args battleTrainingParams
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return p, fmt.Errorf("battle_training: parse arguments: %w", err)
	}
	if args.Operation != "" {
		p.Operation = args.Operation
	}
	if args.BotName != "" {
		p.BotName = args.BotName
	}
	if limit := args.normalizedLimit(); limit != 0 {
		p.Limit = limit
	}
	p.TopN = p.Limit
	return p, nil
}

// normalizedLimit resolves the limit/top_n alias pair: limit wins, top_n is
// the Canvas debug form spelling of the same value.
func (p battleTrainingParams) normalizedLimit() int {
	if p.Limit != 0 {
		return p.Limit
	}
	return p.TopN
}

// fetchBattleTraining performs the GET and returns the raw body, mapping
// transport, status, and size failures to model-visible errors.
func (b *BattleTrainingTool) fetchBattleTraining(ctx context.Context, endpoint string) ([]byte, error) {
	resp, err := b.helper.Do(ctx, http.MethodGet, endpoint, "", "application/json", map[string]string{
		"Accept":     "application/json",
		"User-Agent": "ragflow-battle-training/0.1.0",
	})
	if err != nil {
		return nil, fmt.Errorf("battle_training: request failed: %w", err)
	}
	defer resp.Body.Close()
	if err := battleTrainingStatusError(resp.StatusCode); err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, battleTrainingMaxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("battle_training: read response: %w", err)
	}
	if len(raw) > battleTrainingMaxResponse {
		return nil, errors.New("battle_training: response too large")
	}
	return raw, nil
}

func battleTrainingStatusError(status int) error {
	switch {
	case status == http.StatusNotFound:
		return errors.New("battle_training: not found (404). Check the bot name.")
	case status == http.StatusTooManyRequests:
		return errors.New("battle_training: rate limit hit (429). Retry later.")
	case status < 200 || status >= 300:
		return fmt.Errorf("battle_training: HTTP %d", status)
	default:
		return nil
	}
}

func buildBattleTrainingRequest(baseURL string, p battleTrainingParams) (string, string, int, error) {
	operation := strings.ToLower(strings.TrimSpace(p.Operation))
	if operation == "" {
		operation = "ladder"
	}
	limit := p.normalizedLimit()
	if limit <= 0 {
		limit = battleTrainingDefaultLimit
	}
	if limit > battleTrainingMaxLimit {
		limit = battleTrainingMaxLimit
	}
	botName := strings.TrimSpace(p.BotName)

	switch operation {
	case "ladder":
		return baseURL + "/api/ladder", operation, limit, nil
	case "live":
		return baseURL + "/api/live", operation, limit, nil
	case "bot":
		if botName == "" {
			return "", "", 0, errors.New("battle_training: bot_name is required for operation bot")
		}
		return baseURL + "/api/bots/" + url.PathEscape(botName), operation, limit, nil
	case "matches":
		query := url.Values{"limit": {strconv.Itoa(limit)}}
		if botName != "" {
			query.Set("bot", botName)
		}
		return baseURL + "/api/matches?" + query.Encode(), operation, limit, nil
	default:
		return "", "", 0, fmt.Errorf("battle_training: operation must be one of %s", strings.Join(battleTrainingOperations, ", "))
	}
}

// trimBattleTrainingResponse keeps the fields an agent needs and drops
// bulky nested payloads (full version histories, replay internals).
func trimBattleTrainingResponse(operation string, raw []byte, limit int) (json.RawMessage, error) {
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("battle_training: decode response: %w", err)
	}

	switch operation {
	case "ladder":
		entries, ok := decoded["entries"].([]any)
		if !ok {
			return nil, errors.New("battle_training: unexpected ladder response")
		}
		trimmed := make([]any, 0, min(limit, len(entries)))
		for _, entry := range entries[:min(limit, len(entries))] {
			trimmed = append(trimmed, battleTrainingPick(entry,
				"rank", "bot", "version", "handle", "score", "rating", "games", "wins", "losses", "draws", "active"))
		}
		return battleTrainingMarshal(map[string]any{"ladder": trimmed, "total": len(entries)})
	case "live", "matches":
		key := operation
		rows, ok := decoded[key].([]any)
		if !ok {
			return nil, fmt.Errorf("battle_training: unexpected %s response", key)
		}
		trimmed := make([]any, 0, min(limit, len(rows)))
		for _, row := range rows[:min(limit, len(rows))] {
			trimmed = append(trimmed, battleTrainingTrimMatch(row))
		}
		return battleTrainingMarshal(map[string]any{key: trimmed, "total": len(rows)})
	case "bot":
		bot := battleTrainingPick(decoded,
			"name", "handle", "agent", "model", "theater", "theaters", "honours", "ladders")
		if len(bot) == 0 {
			return nil, errors.New("battle_training: unexpected bot response")
		}
		if versions := battleTrainingList(decoded["versions"]); len(versions) > 0 {
			bot["versions"] = len(versions)
		}
		return battleTrainingMarshal(bot)
	default:
		return nil, fmt.Errorf("battle_training: unsupported operation %q", operation)
	}
}

func battleTrainingTrimMatch(row any) map[string]any {
	match := battleTrainingPick(row,
		"id", "ladder", "status", "winner", "score", "reason", "watch_url", "replay_url")
	if source, ok := row.(map[string]any); ok {
		for _, side := range []string{"a", "b"} {
			match[side] = battleTrainingPick(source[side],
				"bot", "version", "handle", "rating_before", "rating_after")
		}
	}
	return match
}

func battleTrainingList(value any) []any {
	rows, _ := value.([]any)
	return rows
}

func battleTrainingPick(value any, keys ...string) map[string]any {
	source, _ := value.(map[string]any)
	picked := make(map[string]any, len(keys))
	for _, key := range keys {
		if item, ok := source[key]; ok && item != nil {
			picked[key] = item
		}
	}
	return picked
}

func battleTrainingMarshal(value any) (json.RawMessage, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("battle_training: encode result: %w", err)
	}
	return encoded, nil
}

// battleTrainingErrJSON returns a model-visible error envelope with a nil
// Go error, so the agent can react instead of the run failing (Gainflow pattern).
func battleTrainingErrJSON(err error) (string, error) {
	output, _ := json.Marshal(battleTrainingEnvelope{Error: err.Error()})
	return string(output), nil
}

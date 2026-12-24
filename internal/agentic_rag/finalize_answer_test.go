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

package agentic_rag

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/common"
	"ragflow/internal/entity/models"
	"ragflow/internal/tokenizer"
)

type streamSynthTestDriver struct {
	models.ModelDriver
	name   string
	chat   func(context.Context, []models.Message, *models.ChatConfig) (*models.ChatResponse, error)
	stream func(context.Context, []models.Message, *models.ChatConfig, func(*string, *string) error) error
}

func (d *streamSynthTestDriver) Name() string { return d.name }

func (d *streamSynthTestDriver) ChatWithMessages(ctx context.Context, _ string, messages []models.Message, _ *models.APIConfig, config *models.ChatConfig, _ *common.ModelUsage) (*models.ChatResponse, error) {
	if d.chat != nil {
		return d.chat(ctx, messages, config)
	}
	return nil, errors.New("unexpected non-streaming ChatWithMessages call")
}

func (d *streamSynthTestDriver) ChatStreamlyWithSender(ctx context.Context, _ string, messages []models.Message, _ *models.APIConfig, config *models.ChatConfig, _ *common.ModelUsage, sender func(*string, *string) error) error {
	if d.stream != nil {
		return d.stream(ctx, messages, config, sender)
	}
	if d.chat == nil {
		return errors.New("no stream or chat handler configured")
	}
	resp, err := d.chat(ctx, messages, config)
	if err != nil {
		return err
	}
	if resp.Usage != nil && config != nil {
		config.UsageResult = resp.Usage
	}
	if len(resp.ToolCalls) > 0 {
		config.ToolCallsResult = &resp.ToolCalls
		return nil
	}
	return sender(resp.Answer, resp.ReasonContent)
}

func newTestEinoModel(driver models.ModelDriver) *models.EinoChatModel {
	name := driver.Name()
	return models.NewEinoChatModel(models.NewChatModel(driver, &name, &models.APIConfig{}), nil)
}

func withTestFinalizeTimeouts(t *testing.T, idle, total time.Duration) {
	t.Helper()
	origIdle := finalizeTimeout
	origTotal := finalizeMaxTimeout
	finalizeTimeout = idle
	finalizeMaxTimeout = total
	t.Cleanup(func() {
		finalizeTimeout = origIdle
		finalizeMaxTimeout = origTotal
	})
}

func budgetExhaustingExploreDriver() *streamSynthTestDriver {
	var calls atomic.Int32
	return &streamSynthTestDriver{
		name: "explore-budget-test",
		chat: func(ctx context.Context, _ []models.Message, _ *models.ChatConfig) (*models.ChatResponse, error) {
			if calls.Add(1) > 1 {
				// Let consumeAgentEvents run chargeSpent() on the turn-1 usage
				// before turn 2 replies, deterministically triggering ErrTokenBudget.
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(100 * time.Millisecond):
				}
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			narration := `Let me verify the plant-code mapping.`
			return &models.ChatResponse{
				Answer: &narration,
				ToolCalls: []map[string]interface{}{
					{
						"id":   "call_think_1",
						"type": "function",
						"function": map[string]interface{}{
							"name":      "think",
							"arguments": `{"thought":"checking","next_thought_needed":false,"thought_number":1,"total_thoughts":1}`,
						},
					},
				},
				Usage: &models.TokenUsage{PromptTokens: 80, CompletionTokens: 30, TotalTokens: 110},
			}, nil
		},
	}
}

func TestFinalizeAnswer_StreamsThinkingAndSurvivesPastIdleTimeout(t *testing.T) {
	setupTestConfig(t)
	withTestFinalizeTimeouts(t, 500*time.Millisecond, 2*time.Second)

	synthDriver := &streamSynthTestDriver{
		name: "synth-stream-test",
		stream: func(ctx context.Context, _ []models.Message, _ *models.ChatConfig, sender func(*string, *string) error) error {
			for i := 0; i < 4; i++ {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(150 * time.Millisecond):
				}
				step := "thinking step; "
				if err := sender(nil, &step); err != nil {
					return err
				}
			}
			finalAns := "MFA26060020 is a mass-production assembly order at HQ."
			return sender(&finalAns, nil)
		},
	}

	var mu sync.Mutex
	var contentOut, thinkingOut strings.Builder
	ctx := tokenizer.WithRunUsage(common.WithTokenBudget(t.Context(), 100))
	ans, err := Run(ctx, Input{
		Model:         newTestEinoModel(budgetExhaustingExploreDriver()),
		SynthModel:    newTestEinoModel(synthDriver),
		TemplateID:    "smart-reasoning",
		Tools:         []tool.BaseTool{NewThinkTool()},
		Messages:      []*schema.Message{schema.UserMessage("What is MFA26060020?")},
		MaxIterations: 10,
		Stream:        true,
		OnDelta: func(contentDelta, thinkingDelta string) {
			mu.Lock()
			defer mu.Unlock()
			contentOut.WriteString(contentDelta)
			thinkingOut.WriteString(thinkingDelta)
		},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	want := "MFA26060020 is a mass-production assembly order at HQ."
	if ans.Answer != want {
		t.Fatalf("answer = %q, want %q", ans.Answer, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if contentOut.String() != want {
		t.Fatalf("streamed content = %q, want %q", contentOut.String(), want)
	}
	if got := strings.Count(thinkingOut.String(), "thinking step; "); got != 4 {
		t.Fatalf("streamed synthesis thinking count = %d, want 4 (full thinking=%q)", got, thinkingOut.String())
	}
}

func TestFinalizeAnswer_IdleTimeoutAbortsHungStreamAndSuppressesStaleFinal(t *testing.T) {
	setupTestConfig(t)
	withTestFinalizeTimeouts(t, 50*time.Millisecond, 1*time.Second)

	synthDriver := &streamSynthTestDriver{
		name: "synth-hung-test",
		stream: func(ctx context.Context, _ []models.Message, _ *models.ChatConfig, _ func(*string, *string) error) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}

	var mu sync.Mutex
	var contentOut strings.Builder
	ctx := tokenizer.WithRunUsage(common.WithTokenBudget(t.Context(), 100))
	ans, err := Run(ctx, Input{
		Model:         newTestEinoModel(budgetExhaustingExploreDriver()),
		SynthModel:    newTestEinoModel(synthDriver),
		TemplateID:    "smart-reasoning",
		Tools:         []tool.BaseTool{NewThinkTool()},
		Messages:      []*schema.Message{schema.UserMessage("What is MFA26060020?")},
		MaxIterations: 10,
		Stream:        true,
		OnDelta: func(contentDelta, _ string) {
			mu.Lock()
			defer mu.Unlock()
			contentOut.WriteString(contentDelta)
		},
	})
	if err == nil {
		t.Fatal("expected Run to fail when synthesis hangs")
	}
	if !strings.Contains(err.Error(), "final answer synthesis timed out after 50ms") {
		t.Fatalf("error = %q, want idle timeout cause", err.Error())
	}
	if !strings.Contains(err.Error(), common.ErrTokenBudget.Error()) {
		t.Fatalf("error = %q, want %q", err.Error(), common.ErrTokenBudget.Error())
	}
	if ans.Answer != "" {
		t.Fatalf("returned answer = %q, want empty on error", ans.Answer)
	}
	mu.Lock()
	defer mu.Unlock()
	if contentOut.Len() != 0 {
		t.Fatalf("OnDelta received stale content %q on failed run", contentOut.String())
	}
}

func TestFinalizeAnswer_TotalTimeoutCapsEndlessStream(t *testing.T) {
	withTestFinalizeTimeouts(t, 500*time.Millisecond, time.Second)

	synthDriver := &streamSynthTestDriver{
		name: "synth-endless-test",
		stream: func(ctx context.Context, _ []models.Message, _ *models.ChatConfig, sender func(*string, *string) error) error {
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(20 * time.Millisecond):
				}
				step := "still thinking; "
				if err := sender(nil, &step); err != nil {
					return err
				}
			}
		},
	}

	totalTimeout := max(finalizeTimeout, finalizeMaxTimeout)
	synthCtx, cancel := context.WithTimeoutCause(t.Context(), totalTimeout, errors.New("final answer synthesis timed out after 1s"))
	defer cancel()

	_, err := finalizeAnswer(
		synthCtx,
		newTestEinoModel(synthDriver),
		[]*schema.Message{schema.UserMessage("Question")},
		"",
		"some evidence",
		nil,
	)
	if err == nil {
		t.Fatal("expected total timeout error for endless stream")
	}
	if !strings.Contains(err.Error(), "final answer synthesis timed out after 1s") {
		t.Fatalf("error = %q, want total timeout cause", err.Error())
	}
}

func TestFinalizeAnswer_UsesGenerateWhenModelDisablesStreaming(t *testing.T) {
	setupTestConfig(t)
	withTestFinalizeTimeouts(t, time.Second, 5*time.Second)
	t.Setenv(common.EnvAllowAnyHost, "true")

	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if stream, ok := body["stream"].(bool); !ok || stream {
			t.Errorf("request stream = %v (present=%v), want false", body["stream"], ok)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": "MFA26060020 is a mass-production assembly order at HQ.",
					},
				},
			},
		})
	}))
	defer srv.Close()

	driver := models.NewOpenAIModel(map[string]string{"default": srv.URL}, models.URLSuffix{Chat: "chat/completions"})
	modelName := "gpt-4o-mini"
	apiKey := "test-key"
	streamFalse := false
	synthModel := models.NewEinoChatModel(
		models.NewChatModel(driver, &modelName, &models.APIConfig{ApiKey: &apiKey}),
		&models.ChatConfig{Stream: &streamFalse},
	)

	var contentOut strings.Builder
	ctx := tokenizer.WithRunUsage(common.WithTokenBudget(t.Context(), 100))
	ans, err := Run(ctx, Input{
		Model:         newTestEinoModel(budgetExhaustingExploreDriver()),
		SynthModel:    synthModel,
		TemplateID:    "smart-reasoning",
		Tools:         []tool.BaseTool{NewThinkTool()},
		Messages:      []*schema.Message{schema.UserMessage("What is MFA26060020?")},
		MaxIterations: 10,
		Stream:        true,
		OnDelta: func(contentDelta, _ string) {
			contentOut.WriteString(contentDelta)
		},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	want := "MFA26060020 is a mass-production assembly order at HQ."
	if ans.Answer != want {
		t.Fatalf("answer = %q, want %q", ans.Answer, want)
	}
	if contentOut.String() != want {
		t.Fatalf("streamed content = %q, want %q", contentOut.String(), want)
	}
	if reqCount.Load() != 1 {
		t.Fatalf("HTTP request count = %d, want 1", reqCount.Load())
	}
}

func TestFinalizeAnswer_GeneratePathHonorsFinalizeTimeoutWhenModelDisablesStreaming(t *testing.T) {
	setupTestConfig(t)
	withTestFinalizeTimeouts(t, 50*time.Millisecond, time.Second)

	name := "synth-nonstream-hung"
	streamFalse := false
	hangingDriver := &streamSynthTestDriver{
		name: name,
		chat: func(ctx context.Context, _ []models.Message, _ *models.ChatConfig) (*models.ChatResponse, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
		stream: func(context.Context, []models.Message, *models.ChatConfig, func(*string, *string) error) error {
			t.Fatal("unexpected ChatStreamlyWithSender call when ChatConfig.Stream=false")
			return nil
		},
	}
	synthModel := models.NewEinoChatModel(
		models.NewChatModel(hangingDriver, &name, &models.APIConfig{}),
		&models.ChatConfig{Stream: &streamFalse},
	)

	var contentOut strings.Builder
	ctx := tokenizer.WithRunUsage(common.WithTokenBudget(t.Context(), 100))
	started := time.Now()
	ans, err := Run(ctx, Input{
		Model:         newTestEinoModel(budgetExhaustingExploreDriver()),
		SynthModel:    synthModel,
		TemplateID:    "smart-reasoning",
		Tools:         []tool.BaseTool{NewThinkTool()},
		Messages:      []*schema.Message{schema.UserMessage("What is MFA26060020?")},
		MaxIterations: 10,
		Stream:        true,
		OnDelta: func(contentDelta, _ string) {
			contentOut.WriteString(contentDelta)
		},
	})
	elapsed := time.Since(started)
	if err == nil {
		t.Fatal("expected Run to fail when non-streaming synthesis hangs")
	}
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("timeout took %s, expected near finalizeTimeout (50ms) instead of finalizeMaxTimeout (1s)", elapsed)
	}
	const wantTimeout = "final answer synthesis timed out after 50ms"
	if got := strings.Count(err.Error(), wantTimeout); got != 1 {
		t.Fatalf("timeout occurrence count = %d in %q, want 1", got, err.Error())
	}
	if ans.Answer != "" {
		t.Fatalf("returned answer = %q, want empty on error", ans.Answer)
	}
	if contentOut.Len() != 0 {
		t.Fatalf("OnDelta received stale content %q on failed run", contentOut.String())
	}
}

func TestFinalizeAnswer_RejectsPartialContentWhenStreamCancelsSilently(t *testing.T) {
	setupTestConfig(t)
	withTestFinalizeTimeouts(t, 50*time.Millisecond, time.Second)

	synthDriver := &streamSynthTestDriver{
		name: "synth-silent-eof-after-partial",
		stream: func(ctx context.Context, _ []models.Message, _ *models.ChatConfig, sender func(*string, *string) error) error {
			partial := "Partial answer before stall"
			if err := sender(&partial, nil); err != nil {
				return err
			}
			<-ctx.Done()
			// Simulate a driver (like genai SDK) that exits silently on cancellation.
			return nil
		},
	}

	var contentOut strings.Builder
	ctx := tokenizer.WithRunUsage(common.WithTokenBudget(t.Context(), 100))
	ans, err := Run(ctx, Input{
		Model:         newTestEinoModel(budgetExhaustingExploreDriver()),
		SynthModel:    newTestEinoModel(synthDriver),
		TemplateID:    "smart-reasoning",
		Tools:         []tool.BaseTool{NewThinkTool()},
		Messages:      []*schema.Message{schema.UserMessage("What is MFA26060020?")},
		MaxIterations: 10,
		Stream:        true,
		OnDelta: func(contentDelta, _ string) {
			contentOut.WriteString(contentDelta)
		},
	})
	if err == nil {
		t.Fatal("expected Run to fail when synthesis stream is cancelled after partial content")
	}
	if !strings.Contains(err.Error(), "final answer synthesis timed out after 50ms") {
		t.Fatalf("error = %q, want idle timeout cause", err.Error())
	}
	if ans.Answer != "" {
		t.Fatalf("returned answer = %q, want empty on error", ans.Answer)
	}
	if contentOut.Len() != 0 {
		t.Fatalf("OnDelta received stale partial content %q on failed run", contentOut.String())
	}
}

//go:build !desktop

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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/service"
	"ragflow/internal/tokenizer"
)

// openAICompatUsage mirrors the usage object emitted by the Python
// completion_openai implementation. Agent runs can contain multiple LLM
// calls, so completion tokens are accumulated from the message deltas rather
// than inferred from the number of RunEvent frames.
type openAICompatUsage struct {
	PromptTokens            int                                `json:"prompt_tokens"`
	CompletionTokens        int                                `json:"completion_tokens"`
	TotalTokens             int                                `json:"total_tokens"`
	CompletionTokensDetails openAICompatCompletionTokenDetails `json:"completion_tokens_details"`
}

type openAICompatCompletionTokenDetails struct {
	ReasoningTokens          int `json:"reasoning_tokens"`
	AcceptedPredictionTokens int `json:"accepted_prediction_tokens"`
	RejectedPredictionTokens int `json:"rejected_prediction_tokens"`
}

type openAICompatStreamDelta struct {
	Content          any    `json:"content"`
	ReasoningContent string `json:"reasoning_content,omitempty"`
	Role             string `json:"role"`
	FunctionCall     any    `json:"function_call"`
	ToolCalls        any    `json:"tool_calls"`
	Reference        any    `json:"reference,omitempty"`
	Error            any    `json:"error,omitempty"`
	Cancelled        any    `json:"cancelled,omitempty"`
	WaitingForUser   any    `json:"waiting_for_user,omitempty"`
}

type openAICompatStreamChoice struct {
	Delta        openAICompatStreamDelta `json:"delta"`
	FinishReason any                     `json:"finish_reason"`
	Index        int                     `json:"index"`
	Logprobs     any                     `json:"logprobs"`
}

type openAICompatStreamChunk struct {
	ID                string                     `json:"id"`
	Object            string                     `json:"object"`
	Created           int64                      `json:"created"`
	Model             string                     `json:"model"`
	SystemFingerprint string                     `json:"system_fingerprint"`
	Usage             *openAICompatUsage         `json:"usage"`
	Choices           []openAICompatStreamChoice `json:"choices"`
}

type openAICompatMessage struct {
	Role             string `json:"role"`
	Content          string `json:"content"`
	ReasoningContent string `json:"reasoning_content,omitempty"`
	Reference        any    `json:"reference,omitempty"`
}

// Direct Agent deltas and the final buffered answer use thinking markers.
// Message nodes classify their own deltas before parallel streams interleave.
type openAICompatDecoder struct {
	thinking bool
}

func (d *openAICompatDecoder) decode(ev canvas.RunEvent) openAICompatMessage {
	var data canvas.MessageEvent
	if err := json.Unmarshal([]byte(ev.Data), &data); err != nil {
		return openAICompatMessage{}
	}
	msg := openAICompatMessage{Reference: data.Reference}
	if ev.Type == "message_end" {
		d.thinking = false
		return msg
	}
	switch ev.MessageKind {
	case runtime.MessageAnswer:
		msg.Content = data.Content
		return msg
	case runtime.MessageReasoning:
		msg.ReasoningContent = data.Content
		return msg
	case runtime.MessageThinkingStart, runtime.MessageThinkingEnd:
		return msg
	}
	if data.StartToThink {
		d.thinking = true
	} else if data.EndToThink {
		d.thinking = false
	}
	if d.thinking {
		msg.ReasoningContent = data.Content
	} else {
		msg.Content = data.Content
	}
	return msg
}

type openAICompatCompletionChoice struct {
	Message      openAICompatMessage `json:"message"`
	Logprobs     any                 `json:"logprobs"`
	FinishReason string              `json:"finish_reason"`
	Index        int                 `json:"index"`
}

type openAICompatCompletion struct {
	ID      string                         `json:"id"`
	Object  string                         `json:"object"`
	Created int64                          `json:"created"`
	Model   string                         `json:"model"`
	Param   any                            `json:"param"`
	Usage   openAICompatUsage              `json:"usage"`
	Choices []openAICompatCompletionChoice `json:"choices"`
}

// handleOpenAICompat adapts the Agent RunEvent stream to the direct OpenAI
// chat-completion wire format. It deliberately does not use the normal
// RAGFlow response helpers because those add the {code,data,message} REST
// envelope and are not accepted by OpenAI-compatible clients.
func (h *AgentHandler) handleOpenAICompat(c *gin.Context, req *agentChatCompletionsRequest) {
	question := extractLastUserContent(req.Messages)
	if req.SessionID == "" {
		req.SessionID = common.GenerateToken()
		c.Request = c.Request.WithContext(service.WithAgentSessionID(c.Request.Context(), req.SessionID))
	}

	common.SetOperationResource(c, "session_id", req.SessionID)
	runContext, cancel := context.WithCancel(service.WithOpenAICompatMessages(c.Request.Context(), req.Messages))
	defer cancel()
	events, err := h.chatRunner.RunAgent(
		runContext, req.AgentID, req.SessionID, "", question, req.Files,
	)
	if err != nil {
		writeOpenAICompatError(c, err)
		return
	}

	completionID := req.SessionID
	promptTokens := countOpenAICompatPromptTokens(req.Messages)
	if req.Stream {
		common.FinishOperationLog(c)
		h.streamOpenAICompat(c, events, completionID, req.AgentID, promptTokens)
		return
	}

	// The non-stream path below collects the whole answer before writing it
	// once, so http.Server.WriteTimeout applies to it exactly as it does to the
	// stream branch. Clear the deadline before the collection starts, mirroring
	// openai_chat.go which clears it before branching (issue #21649).
	clearResponseWriteDeadline(c)
	response, err := collectOpenAICompatCompletion(events, completionID, req.AgentID, promptTokens)
	if err != nil {
		writeOpenAICompatError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

// streamOpenAICompat writes the OpenAI-compatible chat.completion.chunk stream
// for an agent run: one `data: {...}` frame per canvas event, then
// `data: [DONE]`. It clears the server write deadline first so an answer that
// takes longer than http.Server.WriteTimeout is not truncated (issue #21649).
// handleOpenAICompat already clears before starting the run, so this call keeps
// the guarantee for the function's own contract and costs one syscall.
func (h *AgentHandler) streamOpenAICompat(
	c *gin.Context,
	events <-chan canvas.RunEvent,
	completionID, model string,
	promptTokens int,
) {
	clearResponseWriteDeadline(c)
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	var decoder openAICompatDecoder
	var content, reasoning strings.Builder
	for ev := range events {
		switch ev.Type {
		case "error":
			message := agentRunEventMessage(ev, "Agent run failed.")
			chunk := newOpenAICompatStreamChunk(completionID, model, nil, "error")
			if !ev.DeferredFailure {
				chunk.Choices[0].Delta.Content = "**ERROR**: " + message
			}
			chunk.Choices[0].Delta.Error = map[string]string{
				"message": message,
				"type":    "server_error",
			}
			chunk.Usage = openAICompatUsageForCompletion(promptTokens, content.String(), reasoning.String())
			_ = writeOpenAICompatSSE(c, chunk)
			return
		case "waiting_for_user":
			chunk := newOpenAICompatStreamChunk(completionID, model, nil, "waiting_for_user")
			chunk.Choices[0].Delta.WaitingForUser = agentWaitingForUser(ev)
			chunk.Usage = openAICompatUsageForCompletion(promptTokens, content.String(), reasoning.String())
			_ = writeOpenAICompatSSE(c, chunk)
			return
		case "cancelled":
			message := agentRunEventMessage(ev, "Agent run was cancelled.")
			chunk := newOpenAICompatStreamChunk(completionID, model, nil, "cancelled")
			chunk.Choices[0].Delta.Cancelled = map[string]string{"message": message}
			chunk.Usage = openAICompatUsageForCompletion(promptTokens, content.String(), reasoning.String())
			_ = writeOpenAICompatSSE(c, chunk)
			return
		}

		if ev.Type != "message" && ev.Type != "message_end" {
			continue
		}

		msg := decoder.decode(ev)
		content.WriteString(msg.Content)
		reasoning.WriteString(msg.ReasoningContent)
		chunk := newOpenAICompatStreamChunk(completionID, model, msg.Content, nil)
		delta := &chunk.Choices[0].Delta
		delta.Reference = msg.Reference
		if msg.ReasoningContent != "" {
			delta.Content = nil
			delta.ReasoningContent = msg.ReasoningContent
		}
		if err := writeOpenAICompatSSE(c, chunk); err != nil {
			return
		}
	}

	finalChunk := newOpenAICompatStreamChunk(completionID, model, nil, "stop")
	finalChunk.Usage = openAICompatUsageForCompletion(promptTokens, content.String(), reasoning.String())
	if err := writeOpenAICompatSSE(c, finalChunk); err != nil {
		return
	}
	_, _ = c.Writer.Write([]byte("data: [DONE]\n\n"))
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
}

func collectOpenAICompatCompletion(
	events <-chan canvas.RunEvent,
	completionID, model string,
	promptTokens int,
) (openAICompatCompletion, error) {
	var content, reasoning strings.Builder
	var decoder openAICompatDecoder
	var reference any
	for ev := range events {
		if ev.Type == "error" {
			return openAICompatCompletion{}, common.NewCodedError(
				common.CodeServerError,
				agentRunEventMessage(ev, "Agent run failed."),
			)
		}
		if ev.Type == "waiting_for_user" {
			return openAICompatCompletion{}, common.NewCodedError(common.CodeConflict, agentWaitingForUserMessage(ev))
		}
		if ev.Type == "cancelled" {
			return openAICompatCompletion{}, common.NewCodedError(
				common.CodeConflict,
				agentRunEventMessage(ev, "Agent run was cancelled."),
			)
		}
		if ev.Type != "message" && ev.Type != "message_end" {
			continue
		}

		msg := decoder.decode(ev)
		content.WriteString(msg.Content)
		reasoning.WriteString(msg.ReasoningContent)
		if msg.Reference != nil {
			reference = msg.Reference
		}
	}

	message := openAICompatMessage{
		Role:             "assistant",
		Content:          content.String(),
		ReasoningContent: reasoning.String(),
		Reference:        reference,
	}

	return openAICompatCompletion{
		ID:      completionID,
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   model,
		Param:   nil,
		Usage:   *openAICompatUsageForCompletion(promptTokens, message.Content, message.ReasoningContent),
		Choices: []openAICompatCompletionChoice{{
			Message:      message,
			Logprobs:     nil,
			FinishReason: "stop",
			Index:        0,
		}},
	}, nil
}

func newOpenAICompatStreamChunk(
	completionID, model string, content any, finishReason any,
) openAICompatStreamChunk {
	return openAICompatStreamChunk{
		ID:                completionID,
		Object:            "chat.completion.chunk",
		Created:           time.Now().Unix(),
		Model:             model,
		SystemFingerprint: "",
		Usage:             nil,
		Choices: []openAICompatStreamChoice{{
			Delta: openAICompatStreamDelta{
				Content:      content,
				Role:         "assistant",
				FunctionCall: nil,
				ToolCalls:    nil,
			},
			FinishReason: finishReason,
			Index:        0,
			Logprobs:     nil,
		}},
	}
}

// A tokenizer can merge tokens across delta boundaries. Count each channel
// once at termination so chunking does not affect the reported usage.
func openAICompatUsageForCompletion(promptTokens int, content, reasoning string) *openAICompatUsage {
	reasoningTokens := tokenizer.NumTokensFromString(reasoning)
	completionTokens := tokenizer.NumTokensFromString(content) + reasoningTokens
	return &openAICompatUsage{
		PromptTokens:            promptTokens,
		CompletionTokens:        completionTokens,
		TotalTokens:             promptTokens + completionTokens,
		CompletionTokensDetails: openAICompatCompletionTokenDetails{ReasoningTokens: reasoningTokens},
	}
}

func writeOpenAICompatSSE(c *gin.Context, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := c.Writer.Write([]byte("data: ")); err != nil {
		return err
	}
	if _, err := c.Writer.Write(data); err != nil {
		return err
	}
	if _, err := c.Writer.Write([]byte("\n\n")); err != nil {
		return err
	}
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
	return nil
}

func writeOpenAICompatError(c *gin.Context, err error) {
	code, message := mapAgentError(err)
	var codedErr *common.CodedError
	if errors.As(err, &codedErr) {
		code, message = codedErr.Code, codedErr.Message
	}
	status, errorType := openAICompatErrorResponse(code)
	c.JSON(status, gin.H{
		"error": gin.H{
			"message": message,
			"type":    errorType,
		},
	})
}

func openAICompatErrorResponse(code common.ErrorCode) (int, string) {
	switch code {
	case common.CodeArgumentError, common.CodeDataError, common.CodeBadRequest, common.CodeParamError:
		return http.StatusBadRequest, "invalid_request_error"
	case common.CodeUnauthorized, common.CodeAuthenticationError:
		return http.StatusUnauthorized, "authentication_error"
	case common.CodeOperatingError, common.CodeForbidden, common.CodePermissionError:
		return http.StatusForbidden, "permission_error"
	case common.CodeNotFound:
		return http.StatusNotFound, "not_found_error"
	case common.CodeConflict:
		return http.StatusConflict, "invalid_request_error"
	default:
		return http.StatusInternalServerError, "server_error"
	}
}

func countOpenAICompatPromptTokens(messages []map[string]interface{}) int {
	total := 0
	for _, message := range messages {
		content, err := service.NormalizeOpenAIMessageContent(message["content"])
		if err != nil {
			continue
		}
		total += tokenizer.NumTokensFromString(content)
	}
	return total
}

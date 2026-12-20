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
	"bytes"
	"io"
	"strings"
	"testing"
)

// TestHandleStreamingResponseBareRootFinishReason verifies the shared handler
// terminates the stream when an event carries only a root-level finish_reason
// with no choices and no trailing [DONE]. Before the fix this event was
// skipped by the choices guard and the handler returned "stream ended before
// [DONE] or finish_reason".
func TestHandleStreamingResponseBareRootFinishReason(t *testing.T) {
	sse := "data: {\"finish_reason\":\"stop\"}\n"

	var contentChunks, reasonChunks []string
	err := HandleStreamingResponse(
		io.NopCloser(bytes.NewBufferString(sse)),
		nil,
		nil,
		OpenAIParserConfig,
		func(content *string, reason *string) error {
			if content != nil && *content != "" {
				contentChunks = append(contentChunks, *content)
			}
			if reason != nil && *reason != "" {
				reasonChunks = append(reasonChunks, *reason)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("HandleStreamingResponse: %v", err)
	}

	// The terminal [DONE] marker is the only content the handler emits for a
	// finish_reason-only event: no tokens arrived and no reasoning was sent.
	if got := strings.Join(contentChunks, ""); got != "[DONE]" {
		t.Errorf("content=%q, want only the [DONE] marker", got)
	}
	if len(reasonChunks) != 0 {
		t.Errorf("reasoning=%q, want none for a finish_reason-only event", strings.Join(reasonChunks, ""))
	}
}

// TestHandleStreamingResponseTruncatedStream verifies a stream that ends
// without [DONE], a root-level finish_reason, or a per-choice finish_reason
// is rejected as truncated. This is the counterpart of the bare
// finish_reason case: only a genuine truncation must fail.
func TestHandleStreamingResponseTruncatedStream(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n"

	err := HandleStreamingResponse(
		io.NopCloser(bytes.NewBufferString(sse)),
		nil,
		nil,
		OpenAIParserConfig,
		func(*string, *string) error { return nil },
	)
	if err == nil || !strings.Contains(err.Error(), "stream ended before [DONE] or finish_reason") {
		t.Fatalf("expected truncation error, got %v", err)
	}
}

func TestHandleNonStreamingResponseGatewayCompatibility(t *testing.T) {
	t.Run("ignores benign false or empty error placeholders when choices exist", func(t *testing.T) {
		for _, payload := range []string{
			`{"id":"1","error":false,"choices":[{"message":{"role":"assistant","content":"ok"}}]}`,
			`{"id":"2","error":"","choices":[{"message":{"role":"assistant","content":"ok"}}]}`,
			`{"id":"3","error":{},"choices":[{"message":{"role":"assistant","content":"ok"}}]}`,
		} {
			resp, err := HandleNonStreamingResponse(t.Context(), []byte(payload), nil, nil, OpenAIParserConfig)
			if err != nil {
				t.Fatalf("payload %s returned unexpected error: %v", payload, err)
			}
			if resp.Answer == nil || *resp.Answer != "ok" {
				t.Fatalf("payload %s Answer=%v, want ok", payload, resp.Answer)
			}
		}
	})

	t.Run("accepts reasoning-only response with null content", func(t *testing.T) {
		payload := `{"id":"r1","choices":[{"message":{"role":"assistant","content":null,"reasoning":"step by step"}}]}`
		resp, err := HandleNonStreamingResponse(t.Context(), []byte(payload), nil, nil, OpenAIParserConfig)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.Answer == nil || *resp.Answer != "" {
			t.Fatalf("Answer=%v, want empty non-nil string", resp.Answer)
		}
		if resp.ReasonContent == nil || *resp.ReasonContent != "step by step" {
			t.Fatalf("ReasonContent=%v, want 'step by step'", resp.ReasonContent)
		}
	})

	t.Run("surfaces HTTP-200 success=false relay error envelope", func(t *testing.T) {
		for _, payload := range []string{
			`{"success":false,"message":"token quota exhausted"}`,
			`{"success":false,"error":false,"message":"token quota exhausted"}`,
			`{"success":false,"error":"","message":"token quota exhausted"}`,
		} {
			_, err := HandleNonStreamingResponse(t.Context(), []byte(payload), nil, nil, OpenAIParserConfig)
			if err == nil || !strings.Contains(err.Error(), "upstream error: token quota exhausted") {
				t.Fatalf("payload %s: expected upstream quota error, got %v", payload, err)
			}
		}
	})
}

func TestHandleStreamingResponseGatewayErrorCompatibility(t *testing.T) {
	t.Run("ignores error:false in valid SSE chunk", func(t *testing.T) {
		sse := "data: {\"error\":false,\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n"
		var got strings.Builder
		err := HandleStreamingResponse(
			io.NopCloser(bytes.NewBufferString(sse)),
			nil,
			nil,
			OpenAIParserConfig,
			func(content *string, _ *string) error {
				if content != nil && *content != "[DONE]" {
					got.WriteString(*content)
				}
				return nil
			},
		)
		if err != nil {
			t.Fatalf("HandleStreamingResponse: %v", err)
		}
		if got.String() != "hi" {
			t.Fatalf("content=%q, want hi", got.String())
		}
	})

	t.Run("surfaces mid-stream success:false error event", func(t *testing.T) {
		for _, sse := range []string{
			"data: {\"success\":false,\"message\":\"upstream channel overloaded\"}\n\n",
			"data: {\"success\":false,\"error\":\"\",\"message\":\"upstream channel overloaded\"}\n\ndata: [DONE]\n",
			"data: {\"success\":false,\"error\":false,\"message\":\"upstream channel overloaded\"}\n\ndata: [DONE]\n",
		} {
			err := HandleStreamingResponse(
				io.NopCloser(bytes.NewBufferString(sse)),
				nil,
				nil,
				OpenAIParserConfig,
				func(*string, *string) error { return nil },
			)
			if err == nil || !strings.Contains(err.Error(), "upstream channel overloaded") {
				t.Fatalf("expected upstream stream error, got %v", err)
			}
		}
	})
}

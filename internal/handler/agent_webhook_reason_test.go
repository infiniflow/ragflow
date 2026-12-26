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

//go:build !desktop

package handler

// Which gate refused, and who is allowed to know.
//
// The 102 envelope carries one sentence, so an operator reading it in the panel
// had to guess whether the canvas was missing a Begin, was in another mode, had
// no `security` block, or was rejecting the method. `data.reason` names the gate
// - on the authenticated test route only, because `security_fail_closed`
// deliberately covers two states an unauthenticated probe must not be able to
// tell apart.

import (
	"encoding/json"
	"testing"

	"ragflow/internal/entity"
)

type webhookRefusal struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

func decodeRefusal(t *testing.T, body []byte) webhookRefusal {
	t.Helper()
	var refusal webhookRefusal
	if err := json.Unmarshal(body, &refusal); err != nil {
		t.Fatalf("decode refusal: %v; body=%s", err, body)
	}
	return refusal
}

// TestWebhookTestRouteNamesTheFailingGate covers the four configuration gates
// that all answered "Webhook not configured"-shaped sentences before.
func TestWebhookTestRouteNamesTheFailingGate(t *testing.T) {
	cases := []struct {
		name   string
		canvas func() *entity.UserCanvas
		body   string
		ctype  string
		want   string
	}{
		{
			name: "no Begin component at all",
			canvas: func() *entity.UserCanvas {
				cv := makeWebhookCanvas("c1", "u-1", "Webhook", nil)
				cv.DSL["components"] = map[string]any{}
				return cv
			},
			body:  `{}`,
			ctype: "application/json",
			want:  webhookReasonBeginMissing,
		},
		{
			name: "Begin in another mode",
			canvas: func() *entity.UserCanvas {
				return makeWebhookCanvas("c1", "u-1", "Chat", nil)
			},
			body:  `{}`,
			ctype: "application/json",
			want:  webhookReasonModeNotWebhook,
		},
		{
			name: "Begin without params",
			canvas: func() *entity.UserCanvas {
				cv := makeWebhookCanvas("c1", "u-1", "Webhook", nil)
				components, _ := cv.DSL["components"].(map[string]any)
				components["begin"] = map[string]any{
					"obj": map[string]any{"component_name": "Begin"},
				}
				return cv
			},
			body:  `{}`,
			ctype: "application/json",
			want:  webhookReasonModeNotWebhook,
		},
		{
			name: "no security block",
			canvas: func() *entity.UserCanvas {
				return makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
					"security":       nil,
					"execution_mode": "Immediately",
					"response":       map[string]any{"status": 200},
				})
			},
			body:  `{}`,
			ctype: "application/json",
			want:  webhookReasonFailClosed,
		},
		{
			name: "token gate refused the call",
			canvas: func() *entity.UserCanvas {
				return makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
					"security": map[string]any{
						"auth_type": "token",
						"token": map[string]any{
							"token_header": "X-Webhook-Token",
							"token_value":  "fixture-token",
						},
					},
					"execution_mode": "Immediately",
					"response":       map[string]any{"status": 200},
				})
			},
			body:  `{}`,
			ctype: "application/json",
			want:  webhookReasonSecurityRejected,
		},
		{
			name: "response status outside 2xx-3xx",
			canvas: func() *entity.UserCanvas {
				return makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
					"execution_mode": "Immediately",
					"response":       map[string]any{"status": 500},
				})
			},
			body:  `{}`,
			ctype: "application/json",
			want:  webhookReasonResponse,
		},
		{
			name: "method not allowed",
			canvas: func() *entity.UserCanvas {
				return makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
					"methods":        []any{"GET"},
					"execution_mode": "Immediately",
					"response":       map[string]any{"status": 200},
				})
			},
			body:  `{}`,
			ctype: "application/json",
			want:  webhookReasonMethodNotAllowed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newWebhookTestAgentHandler(&fakeCanvasLoader{canvas: tc.canvas()})
			c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test", tc.body, tc.ctype)

			h.Webhook(c)

			refusal := decodeRefusal(t, w.Body.Bytes())
			if refusal.Code != 102 {
				t.Fatalf("code = %d, want 102; body=%s", refusal.Code, w.Body.String())
			}
			if got, _ := refusal.Data["reason"].(string); got != tc.want {
				t.Fatalf("data.reason = %q, want %q; body=%s", got, tc.want, w.Body.String())
			}
		})
	}
}

// TestPublicWebhookKeepsTheReasonPrivate pins the other half: the same refusal
// on the credential-authenticated trigger carries no `data` at all, so a probe
// cannot learn whether the canvas has a security block.
func TestPublicWebhookKeepsTheReasonPrivate(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"security":       nil,
		"execution_mode": "Immediately",
		"response":       map[string]any{"status": 200},
	})
	h := newWebhookTestAgentHandler(&fakeCanvasLoader{canvas: cv})
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook", `{}`, "application/json")

	h.Webhook(c)

	refusal := decodeRefusal(t, w.Body.Bytes())
	if refusal.Code != 102 {
		t.Fatalf("code = %d, want 102; body=%s", refusal.Code, w.Body.String())
	}
	if len(refusal.Data) != 0 {
		t.Fatalf("data = %#v, want none on the public trigger", refusal.Data)
	}
	if refusal.Message == "" {
		t.Fatal("the refusal must still explain itself in `message`")
	}
}

// TestWebhookTestRouteNamesSchemaAndContentType keeps the two request-shaped
// gates in the same vocabulary, since the panel renders all of them one way.
func TestWebhookTestRouteNamesSchemaAndContentType(t *testing.T) {
	t.Run("schema", func(t *testing.T) {
		cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
			"execution_mode": "Immediately",
			"response":       map[string]any{"status": 200},
			"schema": map[string]any{"body": map[string]any{
				"properties": map[string]any{"order_id": map[string]any{"type": "string"}},
				"required":   []any{"order_id"},
			}},
		})
		h := newWebhookTestAgentHandler(&fakeCanvasLoader{canvas: cv})
		c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test", `{}`, "application/json")

		h.Webhook(c)

		refusal := decodeRefusal(t, w.Body.Bytes())
		if got, _ := refusal.Data["reason"].(string); got != webhookReasonSchema {
			t.Fatalf("data.reason = %q, want %q; body=%s", got, webhookReasonSchema, w.Body.String())
		}
	})

	t.Run("content type", func(t *testing.T) {
		cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
			"content_types":  "application/json",
			"execution_mode": "Immediately",
			"response":       map[string]any{"status": 200},
		})
		h := newWebhookTestAgentHandler(&fakeCanvasLoader{canvas: cv})
		c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test", "plain", "text/plain")

		h.Webhook(c)

		refusal := decodeRefusal(t, w.Body.Bytes())
		if got, _ := refusal.Data["reason"].(string); got != webhookReasonContentType {
			t.Fatalf("data.reason = %q, want %q; body=%s", got, webhookReasonContentType, w.Body.String())
		}
	})
}

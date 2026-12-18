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

// Payload-fidelity tests for the webhook reader.
//
// Two properties are pinned here and neither is visible from the success path of
// a happy request:
//
//   - Numbers keep the digits the caller sent. `encoding/json` decodes every
//     number as float64, so `{"order_id": 1234567890123456789}` reached the
//     canvas as 1234567890123456800 while every layer reported success.
//   - `multipart/form-data` text fields are ordinary body fields. The whole
//     content type used to answer 501, which blamed the operator's integration
//     for a capability limit that only applies to file parts.

import (
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestParseWebhookRequestPreservesNumberDigits pins the Python number model:
// integer literals arrive as exact integers, decimals as floats, and an integer
// literal wider than int64 survives verbatim instead of rounding.
func TestParseWebhookRequestPreservesNumberDigits(t *testing.T) {
	body := `{"order_id":1234567890123456789,"amount":1.10,"qty":3,` +
		`"huge":123456789012345678901234567890,"nested":{"items":[{"id":9007199254740993}]}}`
	c, _ := webhookCtx("POST", "/", body, "application/json")

	parsed, err := parseWebhookRequest("", c)
	if err != nil {
		t.Fatalf("parse webhook request: %v", err)
	}
	fields, ok := parsed["body"].(map[string]any)
	if !ok {
		t.Fatalf("body = %#v, want a map", parsed["body"])
	}

	if got, want := fields["order_id"], int64(1234567890123456789); got != want {
		t.Errorf("order_id = %#v (%T), want %#v — float64 rounds it", got, got, want)
	}
	if got, want := fields["qty"], int64(3); got != want {
		t.Errorf("qty = %#v (%T), want %#v; a plain int must stay an int", got, got, want)
	}
	if got, want := fields["amount"], 1.1; got != want {
		t.Errorf("amount = %#v (%T), want %#v; decimals are floats, as in Python", got, got, want)
	}
	if got, want := fields["huge"], json.Number("123456789012345678901234567890"); got != want {
		t.Errorf("huge = %#v (%T), want the literal %v", got, got, want)
	}
	nested := fields["nested"].(map[string]any)["items"].([]any)[0].(map[string]any)
	// 2^53+1 is the smallest integer a float64 cannot hold; a recursion that
	// normalised only the top level would leave it as 9007199254740992.
	if got, want := nested["id"], int64(9007199254740993); got != want {
		t.Errorf("nested id = %#v (%T), want %#v", got, got, want)
	}
}

// TestParseWebhookRequestRejectsTrailingJSON keeps the strictness json.Unmarshal
// had: a second document after the first is the caller's typo, not a body.
func TestParseWebhookRequestRejectsTrailingJSON(t *testing.T) {
	c, _ := webhookCtx("POST", "/", `{"a":1}{"b":2}`, "application/json")

	parsed, err := parseWebhookRequest("", c)
	if err == nil || parsed != nil {
		t.Fatalf("parsed = %v, err = %v; want a rejection", parsed, err)
	}
	if !errors.Is(err, ErrWebhookInvalidJSON) {
		t.Fatalf("error = %v, want ErrWebhookInvalidJSON (HTTP 400, not 102)", err)
	}
}

// TestWebhookBigIntReachesCanvasUnrounded is the composition the doc cares
// about: the dispatch boundary hands the run the digits the caller sent.
func TestWebhookBigIntReachesCanvasUnrounded(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Immediately",
		"response":       map[string]any{"status": 200},
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{"order_id": map[string]any{"type": "number"}},
			"required":   []any{"order_id"},
		}},
	})
	loader := &fakeCanvasLoader{canvas: cv, runStarted: make(chan string, 1)}
	h := newWebhookTestAgentHandler(t, loader)
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook", `{"order_id":1234567890123456789}`, "application/json")

	h.Webhook(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	select {
	case <-loader.runStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("the detached run never started")
	}
	body, ok := loader.runPayload["body"].(map[string]any)
	if !ok {
		t.Fatalf("run payload body = %#v, want a map", loader.runPayload["body"])
	}
	if got, want := body["order_id"], int64(1234567890123456789); got != want {
		t.Fatalf("canvas saw order_id = %#v (%T), want %#v", got, got, want)
	}
}

// multipartBody builds a multipart payload; `files` holds part names that must
// be sent with a filename so they are recognised as file parts.
func multipartBody(t *testing.T, fields [][2]string, files []string) (string, string) {
	t.Helper()
	var buf strings.Builder
	writer := multipart.NewWriter(&buf)
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			t.Fatalf("write field %q: %v", field[0], err)
		}
	}
	for _, name := range files {
		part, err := writer.CreateFormFile(name, "notes.txt")
		if err != nil {
			t.Fatalf("create file part %q: %v", name, err)
		}
		if _, err = part.Write([]byte("ignored")); err != nil {
			t.Fatalf("write file part %q: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return buf.String(), "multipart/form-data; boundary=" + writer.Boundary()
}

// TestParseWebhookRequestMultipartTextFields pins the part that used to be
// refused wholesale: text parts are ordinary body fields, repeated names
// collect into a slice.
func TestParseWebhookRequestMultipartTextFields(t *testing.T) {
	body, contentType := multipartBody(t, [][2]string{
		{"order_id", "A-1001"},
		{"tag", "urgent"},
		{"tag", "erp"},
	}, nil)
	c, _ := webhookCtx("POST", "/", body, contentType)

	parsed, err := parseWebhookRequest("", c)
	if err != nil {
		t.Fatalf("parse multipart: %v", err)
	}
	fields := parsed["body"].(map[string]any)
	if fields["order_id"] != "A-1001" {
		t.Errorf("order_id = %#v, want A-1001", fields["order_id"])
	}
	// One list type across both copies: a repeated part is a JSON array, which
	// is the shape `begin@request.body.tag.0` can index (see test below).
	tags, ok := fields["tag"].([]any)
	if !ok || len(tags) != 2 || tags[1] != "erp" {
		t.Errorf("tag = %#v, want the repeated values in order", fields["tag"])
	}
	if parsed["content_type"] != "multipart/form-data" {
		t.Errorf("content_type = %#v, want the bare token", parsed["content_type"])
	}
}

// TestParseWebhookRequestMultipartFilePartNamesTheField keeps the honest part of
// the old refusal: files are still unsupported, but the message names the field
// instead of blaming the whole content type.
func TestParseWebhookRequestMultipartFilePartNamesTheField(t *testing.T) {
	body, contentType := multipartBody(t, [][2]string{{"order_id", "A-1001"}}, []string{"attachment"})
	c, _ := webhookCtx("POST", "/", body, contentType)

	parsed, err := parseWebhookRequest("", c)
	if err == nil || parsed != nil {
		t.Fatalf("parsed = %v, err = %v; want a refusal", parsed, err)
	}
	if !errors.Is(err, ErrWebhookMultipartNotSupported) {
		t.Fatalf("error = %v, want ErrWebhookMultipartNotSupported (HTTP 501)", err)
	}
	if !strings.Contains(err.Error(), "attachment") {
		t.Fatalf("error = %q, want it to name the file field", err.Error())
	}
}

// TestWebhookMultipartTextFieldsSatisfyTheSchema proves the text parts take part
// in schema extraction and the run happens — the behaviour an integration that
// posts a form now gets instead of 501.
func TestWebhookMultipartTextFieldsSatisfyTheSchema(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Immediately",
		"response":       map[string]any{"status": 200},
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{"order_id": map[string]any{"type": "string"}},
			"required":   []any{"order_id"},
		}},
	})
	loader := &fakeCanvasLoader{canvas: cv, runStarted: make(chan string, 1)}
	h := newWebhookTestAgentHandler(t, loader)
	body, contentType := multipartBody(t, [][2]string{{"order_id", "A-1001"}}, nil)
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook", body, contentType)

	h.Webhook(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (Immediately answers its template); body=%s", w.Code, w.Body.String())
	}
	select {
	case <-loader.runStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("the detached run never started")
	}
	if got := loader.runPayload["body"].(map[string]any)["order_id"]; got != "A-1001" {
		t.Fatalf("canvas saw order_id = %#v, want A-1001", got)
	}
}

// TestWebhookMultipartStillHonoursContentTypes keeps the whitelist authoritative:
// accepting multipart text fields must not become a way around a JSON-only
// webhook.
func TestWebhookMultipartStillHonoursContentTypes(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"content_types":  "application/json",
		"execution_mode": "Immediately",
		"response":       map[string]any{"status": 200},
	})
	h := newWebhookTestAgentHandler(t, &fakeCanvasLoader{canvas: cv})
	body, contentType := multipartBody(t, [][2]string{{"order_id", "A-1001"}}, nil)
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook", body, contentType)

	h.Webhook(c)
	code, msg := errBody(t, w.Body.Bytes())
	if code != 102 || !strings.Contains(msg, "invalid content-type") {
		t.Fatalf("response = %s, want the 102 content-type rejection", w.Body.String())
	}
	if strings.Contains(msg, "multipart") && strings.Contains(msg, "not supported") {
		t.Fatalf("message = %q, want the whitelist verdict, not the capability verdict", msg)
	}
}

// TestWebhookMultipartWithFilePartAnswers501 keeps the remaining limit visible
// at the HTTP layer, with a status that says "not ported" rather than "your
// request is wrong".
func TestWebhookMultipartWithFilePartAnswers501(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Immediately",
		"response":       map[string]any{"status": 200},
	})
	h := newWebhookTestAgentHandler(t, &fakeCanvasLoader{canvas: cv})
	body, contentType := multipartBody(t, nil, []string{"attachment"})
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook", body, contentType)

	h.Webhook(c)
	if w.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "attachment") {
		t.Fatalf("body = %s, want it to name the file field", w.Body.String())
	}
}

// TestWebhookBrokenMultipartJsonAnswers400 pins the status for a multipart
// envelope that cannot be read at all: like a broken JSON body it is the
// caller's mistake, so 400 rather than a 102 the operator cannot act on.
func TestWebhookBrokenMultipartAnswers400(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Immediately",
		"response":       map[string]any{"status": 200},
	})
	h := newWebhookTestAgentHandler(t, &fakeCanvasLoader{canvas: cv})
	// A part that opens but never reaches a closing boundary: reading it is
	// where the envelope stops being readable.
	broken := "--missing\r\nContent-Disposition: form-data; name=\"order_id\"\r\n\r\nA-1001"
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook", broken, "multipart/form-data; boundary=missing")

	h.Webhook(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	var envelope struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v; body=%s", err, w.Body.String())
	}
	if envelope.Code == 0 {
		t.Fatalf("envelope = %s, want an error code", w.Body.String())
	}
	t.Logf("broken multipart envelope: %s", w.Body.String())
}

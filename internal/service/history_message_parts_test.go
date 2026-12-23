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

package service

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	modelModule "ragflow/internal/entity/models"
)

// TestHistoryMessagePartsReachTheDriverStripped pins what the model is sent
// when a client posts an answer back as content parts, which
// /api/v1/chat/completions with store_history_messages=false copies into the
// history as it arrives. Message.Content is an interface, so the driver
// serializes the parts unchanged: without the cleanup the previous answer's
// [ID:n] markers reach the model, which reuses them over the new turn's
// passages. The assertion is on the body the driver puts on the wire, since
// that is what the model reads.
func TestHistoryMessagePartsReachTheDriverStripped(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"id":"c","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer server.Close()

	textPart := map[string]interface{}{
		"type":          "text",
		"text":          "La delibera [ID:2] copre gli anni [2024] e il capitolo [2].",
		"cache_control": map[string]interface{}{"type": "ephemeral"},
	}
	imagePart := map[string]interface{}{
		"type":      "image_url",
		"image_url": map[string]interface{}{"url": "https://example.invalid/a.png"},
	}
	history := map[string]interface{}{
		"role":    "assistant",
		"content": []interface{}{textPart, imagePart},
	}

	// The two history borders of the chat pipeline run exactly these calls.
	message := normalizeLLMMessage(history)
	message["content"] = historyMessageContentValue("assistant", message["content"])

	apiKey := "test-key"
	usage := &common.ModelUsage{StartAt: time.Now()}
	driver := modelModule.NewOpenAIAPICompatibleModel(
		map[string]string{"default": server.URL},
		modelModule.URLSuffix{Chat: "chat/completions"},
	)
	if _, err := driver.ChatWithMessages(
		t.Context(),
		"test-model",
		[]modelModule.Message{modelMessageFromMap(message)},
		&modelModule.APIConfig{ApiKey: &apiKey},
		nil,
		usage,
	); err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}

	if strings.Contains(string(body), "[ID:2]") {
		t.Fatalf("the request body still carries the previous answer's marker: %s", body)
	}
	var sent struct {
		Messages []struct {
			Content []map[string]interface{} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("unmarshal request body: %v (%s)", err, body)
	}
	if len(sent.Messages) != 1 || len(sent.Messages[0].Content) != 2 {
		t.Fatalf("the driver did not send the two parts: %s", body)
	}
	gotText := sent.Messages[0].Content[0]
	// The year is not a citation of that turn and the model may need it; the
	// marker of the chunk it cited is gone.
	if gotText["text"] != "La delibera  copre gli anni [2024] e il capitolo ." {
		t.Fatalf("text part = %q", gotText["text"])
	}
	if gotText["type"] != "text" {
		t.Fatalf("the part lost its type: %#v", gotText)
	}
	if !reflect.DeepEqual(gotText["cache_control"], map[string]interface{}{"type": "ephemeral"}) {
		t.Fatalf("the part lost its other fields: %#v", gotText)
	}
	if !reflect.DeepEqual(sent.Messages[0].Content[1], imagePart) {
		t.Fatalf("the image part changed: %#v", sent.Messages[0].Content[1])
	}
	// The caller's own map is untouched: the history of a non-storing request
	// is the client's, and the pipeline reads it more than once.
	if textPart["text"] != "La delibera [ID:2] copre gli anni [2024] e il capitolo [2]." {
		t.Fatalf("the source part was modified in place: %#v", textPart)
	}
}

// TestHistoryMessagePartsShareOneCitationContext pins that the parts of one
// message are read as one answer: a client may send the turn split anywhere,
// and the index cited in one part is the index the next part repeats bare.
// Read part by part, that repetition would survive as the reused marker this
// cleanup exists to remove.
func TestHistoryMessagePartsShareOneCitationContext(t *testing.T) {
	content := []interface{}{
		map[string]interface{}{"type": "text", "text": "La delibera [ID:2] e\u0300 passata."},
		map[string]interface{}{"type": "text", "text": "Vedi [2] per il dettaglio, anno [2024]."},
	}
	got, ok := historyMessageContentValue("assistant", content).([]interface{})
	if !ok || len(got) != 2 {
		t.Fatalf("content value = %#v", got)
	}
	first, _ := got[0].(map[string]interface{})
	second, _ := got[1].(map[string]interface{})
	if first["text"] != "La delibera  e\u0300 passata." {
		t.Fatalf("first part = %q", first["text"])
	}
	// The marker cited in the first part is gone from the second; the year,
	// which no part cited, stays.
	if second["text"] != "Vedi  per il dettaglio, anno [2024]." {
		t.Fatalf("second part = %q", second["text"])
	}

	// The same message split the other way round: a client may send the bare
	// repetition before the part that cites it. The answer is one answer
	// whichever part carries the citation, so the context has to be read
	// across every part before any part is cleaned.
	reversed := []interface{}{
		map[string]interface{}{"type": "text", "text": "Vedi [2] per il dettaglio, anno [2024]."},
		map[string]interface{}{"type": "text", "text": "La delibera [ID:2] e\u0300 passata."},
	}
	back, ok := historyMessageContentValue("assistant", reversed).([]interface{})
	if !ok || len(back) != 2 {
		t.Fatalf("content value = %#v", back)
	}
	early, _ := back[0].(map[string]interface{})
	if early["text"] != "Vedi  per il dettaglio, anno [2024]." {
		t.Fatalf("part before the citation = %q, want the repetition gone and the year kept", early["text"])
	}
}

// TestHistoryMessageContentValueShapes pins that the helper returns the shape
// it was given, so a string history keeps reaching the driver as a string and
// a content the pipeline does not know is passed on untouched.
func TestHistoryMessageContentValueShapes(t *testing.T) {
	if got := historyMessageContentValue("assistant", "testo [2] fine [ID:2]"); got != "testo  fine " {
		t.Fatalf("string content = %#v", got)
	}
	if got := historyMessageContentValue("user", "cosa dice [2]?"); got != "cosa dice [2]?" {
		t.Fatalf("user content = %#v", got)
	}
	if got := historyMessageContentValue("assistant", nil); got != nil {
		t.Fatalf("nil content = %#v", got)
	}
	parts := []interface{}{"not a part", map[string]interface{}{"type": "image_url"}}
	if got := historyMessageContentValue("assistant", parts); !reflect.DeepEqual(got, parts) {
		t.Fatalf("unknown parts changed: %#v", got)
	}
}

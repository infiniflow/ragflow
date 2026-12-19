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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The ingestion VLM paths (vision_enhancement, media_dispatch) send figures as
// OpenAI-style image_url parts holding a base64 data URL. Gemini only accepts
// file URIs it can fetch, so the image has to travel as inlineData bytes with
// the MIME type from the data URL.
func TestGoogleMessagePartsSendsDataURLImageInline(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	parts, err := googleMessageParts([]interface{}{
		map[string]any{"type": "text", "text": "describe"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,iVBORw0KGgo="}},
	})
	if err != nil {
		t.Fatalf("googleMessageParts: %v", err)
	}
	if len(parts) != 2 {
		t.Fatalf("len(parts) = %d, want 2", len(parts))
	}
	img := parts[1]
	if img.FileData != nil {
		t.Fatalf("data URL sent as fileData %+v, want inlineData", img.FileData)
	}
	if img.InlineData == nil {
		t.Fatal("image part has no inlineData")
	}
	if img.InlineData.MIMEType != "image/png" {
		t.Errorf("MIMEType = %q, want image/png", img.InlineData.MIMEType)
	}
	if !bytes.Equal(img.InlineData.Data, png) {
		t.Errorf("Data = %x, want decoded PNG header %x", img.InlineData.Data, png)
	}
}

func TestGoogleMessagePartsAcceptsUnpaddedBase64DataURL(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	parts, err := googleMessageParts([]interface{}{
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,iVBORw0KGgo"}},
	})
	if err != nil {
		t.Fatalf("googleMessageParts: %v", err)
	}
	if len(parts) != 1 || parts[0].InlineData == nil {
		t.Fatalf("parts = %+v, want one inlineData part", parts)
	}
	if !bytes.Equal(parts[0].InlineData.Data, png) {
		t.Errorf("Data = %x, want decoded PNG header %x", parts[0].InlineData.Data, png)
	}
}

func TestGoogleMessagePartsKeepsRemoteImageURL(t *testing.T) {
	parts, err := googleMessageParts([]interface{}{
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/figure.png"}},
	})
	if err != nil {
		t.Fatalf("googleMessageParts: %v", err)
	}
	if len(parts) != 1 || parts[0].FileData == nil {
		t.Fatalf("parts = %+v, want one fileData part", parts)
	}
	if parts[0].FileData.FileURI != "https://example.com/figure.png" {
		t.Errorf("FileURI = %q", parts[0].FileData.FileURI)
	}
	if parts[0].FileData.MIMEType != "image/png" {
		t.Errorf("MIMEType = %q, want image/png", parts[0].FileData.MIMEType)
	}
}

func TestGoogleMessagePartsRejectsMalformedDataURL(t *testing.T) {
	_, err := googleMessageParts([]interface{}{
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,%%%"}},
	})
	if err == nil {
		t.Fatal("malformed data URL accepted, want an error instead of a request Gemini rejects")
	}
}

func TestGoogleSystemInstructionRejectsInlineImage(t *testing.T) {
	_, err := googleSystemInstruction([]Message{{Role: "system", Content: []interface{}{
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,iVBORw0KGgo="}},
	}}})
	if err == nil {
		t.Fatal("system message with an inline image accepted, want an error")
	}
}

// End to end through the SDK: the request body Gemini receives must carry the
// image as inlineData, not as a fileData.fileUri holding the data URL.
func TestGoogleModelChatSendsDataURLImageAsInlineData(t *testing.T) {
	withSSRFBypass(t)

	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"a chart"}]}}]}`))
	}))
	defer srv.Close()

	model := NewGoogleModel(map[string]string{"default": srv.URL}, URLSuffix{})
	apiKey := "test-api-key"
	messages := []Message{{Role: "user", Content: []interface{}{
		map[string]any{"type": "text", "text": "describe"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,iVBORw0KGgo="}},
	}}}
	if _, err := model.ChatWithMessages(t.Context(), "gemini-2.5-flash", messages, &APIConfig{ApiKey: &apiKey}, nil, nil); err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}

	var req struct {
		Contents []struct {
			Parts []map[string]json.RawMessage `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode request %s: %v", body, err)
	}
	if len(req.Contents) != 1 || len(req.Contents[0].Parts) != 2 {
		t.Fatalf("request contents = %s", body)
	}
	img := req.Contents[0].Parts[1]
	if _, ok := img["fileData"]; ok {
		t.Fatalf("image sent as fileData: %s", body)
	}
	var inline struct {
		MIMEType string `json:"mimeType"`
		Data     string `json:"data"`
	}
	if err := json.Unmarshal(img["inlineData"], &inline); err != nil {
		t.Fatalf("image part has no inlineData: %s", body)
	}
	if inline.MIMEType != "image/png" || inline.Data != "iVBORw0KGgo=" {
		t.Errorf("inlineData = %+v, want image/png iVBORw0KGgo=", inline)
	}
}

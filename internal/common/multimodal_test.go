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

package common

import (
	"testing"
)

func TestConvertLastUserMsgToMultimodalFactoryCaseInsensitive(t *testing.T) {
	const dataURI = "data:image/png;base64,iVBORw0KGgo="

	for _, factory := range []string{"Anthropic", "ANTHROPIC", " anthropic "} {
		t.Run("anthropic/"+factory, func(t *testing.T) {
			msg := map[string]interface{}{
				"role":    "user",
				"content": "describe",
			}
			got, err := ConvertLastUserMsgToMultimodal(msg, []string{dataURI}, factory)
			if err != nil {
				t.Fatalf("ConvertLastUserMsgToMultimodal(%q): %v", factory, err)
			}
			parts, ok := got["content"].([]map[string]interface{})
			if !ok {
				t.Fatalf("content type = %T, want []map[string]interface{}", got["content"])
			}
			if len(parts) != 2 {
				t.Fatalf("len(parts) = %d (%#v), want 2 (text + image)", len(parts), parts)
			}
			if parts[1]["type"] != "image" {
				t.Errorf("parts[1].type = %v, want image", parts[1]["type"])
			}
			src, ok := parts[1]["source"].(map[string]interface{})
			if !ok || src["type"] != "base64" || src["media_type"] != "image/png" || src["data"] != "iVBORw0KGgo=" {
				t.Errorf("parts[1].source = %#v, want base64 image/png source map", parts[1]["source"])
			}
		})
	}

	for _, factory := range []string{"Gemini", "GEMINI", " gemini "} {
		t.Run("gemini/"+factory, func(t *testing.T) {
			msg := map[string]interface{}{
				"role":    "user",
				"content": "describe",
			}
			got, err := ConvertLastUserMsgToMultimodal(msg, []string{dataURI}, factory)
			if err != nil {
				t.Fatalf("ConvertLastUserMsgToMultimodal(%q): %v", factory, err)
			}
			parts, ok := got["content"].([]map[string]interface{})
			if !ok {
				t.Fatalf("content type = %T, want []map[string]interface{}", got["content"])
			}
			if len(parts) != 2 {
				t.Fatalf("len(parts) = %d (%#v), want 2 (text + inline_data)", len(parts), parts)
			}
			inline, ok := parts[1]["inline_data"].(map[string]interface{})
			if !ok || inline["mime_type"] != "image/png" || inline["data"] != "iVBORw0KGgo=" {
				t.Errorf("parts[1].inline_data = %#v, want inline_data image/png", parts[1]["inline_data"])
			}
		})
	}

	t.Run("openai default stays image_url", func(t *testing.T) {
		msg := map[string]interface{}{
			"role":    "user",
			"content": "describe",
		}
		got, err := ConvertLastUserMsgToMultimodal(msg, []string{dataURI}, "OpenAI")
		if err != nil {
			t.Fatalf("ConvertLastUserMsgToMultimodal(OpenAI): %v", err)
		}
		parts, ok := got["content"].([]map[string]interface{})
		if !ok || len(parts) != 2 || parts[1]["type"] != "image_url" {
			t.Fatalf("OpenAI parts = %#v, want text + image_url", got["content"])
		}
	})

	t.Run("content array images with Anthropic", func(t *testing.T) {
		msg := map[string]interface{}{
			"role": "user",
			"content": []map[string]interface{}{
				{"type": "text", "text": "compare"},
				{"type": "image_url", "image_url": map[string]interface{}{"url": dataURI}},
			},
		}
		got, err := ConvertLastUserMsgToMultimodal(msg, []string{"https://example.com/a.png"}, "Anthropic")
		if err != nil {
			t.Fatalf("ConvertLastUserMsgToMultimodal: %v", err)
		}
		parts, ok := got["content"].([]map[string]interface{})
		if !ok || len(parts) != 3 {
			t.Fatalf("parts = %#v, want 3 (text + 2 images)", got["content"])
		}
		if parts[1]["type"] != "image" || parts[2]["type"] != "image" {
			t.Fatalf("parts[1..2] types = %v, %v, want image, image", parts[1]["type"], parts[2]["type"])
		}
		urlSrc, ok := parts[2]["source"].(map[string]interface{})
		if !ok || urlSrc["type"] != "url" || urlSrc["url"] != "https://example.com/a.png" {
			t.Fatalf("parts[2].source = %#v, want url source map", parts[2]["source"])
		}
		if _, hasMediaType := urlSrc["media_type"]; hasMediaType {
			t.Fatalf("parts[2].source unexpectedly included media_type: %#v", urlSrc)
		}
	})
}

func TestRenderContentPartsForFactoryTrimsWhitespace(t *testing.T) {
	parts := []ContentPart{
		{Type: "text", Text: "hi"},
		{Type: "inline_data", Source: &ContentSource{Type: "base64", MediaType: "image/png", Data: "iVBORw0KGgo="}},
	}
	rendered, err := RenderContentPartsForFactory(parts, " Gemini ")
	if err != nil {
		t.Fatalf("RenderContentPartsForFactory: %v", err)
	}
	out, ok := rendered.([]map[string]interface{})
	if !ok || len(out) != 2 {
		t.Fatalf("rendered = %#v, want 2 gemini parts", rendered)
	}
	if _, ok := out[1]["inline_data"].(map[string]interface{}); !ok {
		t.Fatalf("out[1] = %#v, want inline_data", out[1])
	}
}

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

package historycodec

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestFlattenMessageRoundTrip(t *testing.T) {
	for _, item := range []string{
		`{"role":"assistant","content":"answer","reference":{"chunks":[{"id":"chunk-1"}],"doc_aggs":[]}}`,
		`{"role":"assistant","reference":{}}`,
		`{"role":"assistant","content":"agentic answer","usage":{"prompt_tokens":896,"completion_tokens":71,"total_tokens":967},"elapsed_ms":4168.774506}`,
		`{"role":"assistant","content":"answer","prompt":"system prompt","usage":{"prompt_tokens":896,"completion_tokens":71,"total_tokens":967},"elapsed_ms":4168.774506}`,
		`{"role":"assistant","prompt":"","usage":null,"elapsed_ms":0}`,
		`{"id":"turn-1","role":"assistant","content":"你好\nanswer","status":"completed","thumbup":false,"feedback":"","created_at":123.25,"attachments":[{"id":"file-1"}]}`,
		`{"role":"user","content":[{"type":"text","text":"question"},{"type":"image_url","image_url":{"url":"test"}}],"tool_calls":[]}`,
		`{"id":null,"role":null,"content":null,"thumbup":null,"created_at":null,"feedback":null}`,
		`{"id":1,"role":false,"content":{"text":"question"},"thumbup":"false","created_at":"123","feedback":{"reason":"bad"},"status":[]}`,
		`{}`,
	} {
		t.Run(item, func(t *testing.T) {
			fields, err := FlattenConversationMessage(json.RawMessage(item))
			if err != nil {
				t.Fatal(err)
			}
			raw, err := MarshalConversationMessage(fields, ConversationHistoryOptions{IncludeReference: true, IncludePrompt: true, IncludeUsage: true, IncludeElapsedMs: true})
			if err != nil {
				t.Fatal(err)
			}
			var want, got interface{}
			if err := json.Unmarshal([]byte(item), &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("round trip = %s, want %s", raw, item)
			}
		})
	}
	for _, item := range []string{`null`, `[]`, `"text"`} {
		if _, err := FlattenConversationMessage(json.RawMessage(item)); err == nil {
			t.Fatalf("accepted non-object message %s", item)
		}
	}
}

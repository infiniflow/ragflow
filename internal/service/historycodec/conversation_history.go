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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"ragflow/internal/entity"
)

// ConversationHistoryOptions selects message payloads needed by the caller.
// The zero value loads history without answer details.
type ConversationHistoryOptions struct {
	NoHistory        bool
	IncludeReference bool
	IncludePrompt    bool
	IncludeUsage     bool
	IncludeElapsedMs bool
}

func splitConversationMessages(raw json.RawMessage) ([]json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return []json.RawMessage{}, nil
	}
	if raw[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		return items, nil
	}
	if raw[0] != '{' {
		return nil, errors.New("conversation history must be a JSON array or object")
	}

	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	if len(object) == 0 {
		return []json.RawMessage{}, nil
	}
	if wrapped, ok := object["messages"]; ok {
		return splitConversationMessages(wrapped)
	}
	return nil, errors.New("conversation message object has no messages array")
}

// FlattenConversationMessage preserves nonstandard values in message metadata.
func FlattenConversationMessage(item json.RawMessage) (entity.ConversationMessageFields, error) {
	var fields entity.ConversationMessageFields
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(item, &metadata); err != nil {
		return fields, err
	}
	if metadata == nil {
		return fields, errors.New("conversation message must be a JSON object")
	}
	fields.Reference = metadata["reference"]
	delete(metadata, "reference")
	for key, target := range map[string]interface{}{
		"id": &fields.MessageID, "role": &fields.Role, "status": &fields.Status,
		"thumbup": &fields.ThumbUp, "feedback": &fields.Feedback, "created_at": &fields.CreatedAt,
		"prompt": &fields.Prompt, "usage": &fields.Usage, "elapsed_ms": &fields.ElapsedMs,
	} {
		if value, ok := metadata[key]; ok && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			if err := json.Unmarshal(value, target); err == nil {
				delete(metadata, key)
			} else {
				// Keep nonstandard values in metadata without populating the typed column.
				if err := json.Unmarshal([]byte("null"), target); err != nil {
					return fields, err
				}
			}
		}
	}
	fields.ContentType = "text"
	if value, ok := metadata["content"]; ok {
		var content string
		if err := json.Unmarshal(value, &content); err != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			content = string(value)
			fields.ContentType = "json"
		}
		fields.Content = &content
		delete(metadata, "content")
	}
	raw, err := json.Marshal(metadata)
	fields.Metadata = string(raw)
	return fields, err
}

// MarshalConversationMessage reconstructs a message with the requested detail fields.
func MarshalConversationMessage(fields entity.ConversationMessageFields, options ConversationHistoryOptions) (json.RawMessage, error) {
	metadata := make(map[string]json.RawMessage)
	if len(fields.Metadata) > 0 {
		if err := json.Unmarshal([]byte(fields.Metadata), &metadata); err != nil {
			return nil, err
		}
		if metadata == nil {
			metadata = make(map[string]json.RawMessage)
		}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, err
	}
	for key, value := range values {
		metadata[key] = value
	}
	if fields.Content != nil && fields.ContentType == "json" {
		metadata["content"] = json.RawMessage(*fields.Content)
	}
	for key, include := range map[string]bool{
		"reference": options.IncludeReference, "prompt": options.IncludePrompt,
		"usage": options.IncludeUsage, "elapsed_ms": options.IncludeElapsedMs,
	} {
		if !include {
			delete(metadata, key)
		}
	}
	return json.Marshal(metadata)
}

// ParseConversationHistory preserves payload indexes as stored message positions.
func ParseConversationHistory(conversationID string, raw json.RawMessage) ([]entity.ConversationMessage, error) {
	items, err := splitConversationMessages(raw)
	if err != nil {
		return nil, fmt.Errorf("split message history: %w", err)
	}
	rows := make([]entity.ConversationMessage, 0, len(items))
	for position, item := range items {
		fields, err := FlattenConversationMessage(item)
		if err != nil {
			return nil, fmt.Errorf("flatten message %d: %w", position, err)
		}
		rows = append(rows, entity.ConversationMessage{ConversationID: conversationID, Position: position, ConversationMessageFields: fields})
	}
	return rows, nil
}

// AssembleConversationHistory encodes ordered message rows, including empty histories.
func AssembleConversationHistory(conversationIDs []string, rows []entity.ConversationMessage, options ConversationHistoryOptions) (map[string]json.RawMessage, error) {
	result := make(map[string]json.RawMessage, len(conversationIDs))
	itemsByConversation := make(map[string][]json.RawMessage, len(conversationIDs))
	for _, row := range rows {
		fields := row.ConversationMessageFields
		raw, err := MarshalConversationMessage(fields, options)
		if err != nil {
			return nil, fmt.Errorf("marshal message for conversation %s: %w", row.ConversationID, err)
		}
		itemsByConversation[row.ConversationID] = append(itemsByConversation[row.ConversationID], raw)
	}
	for _, id := range conversationIDs {
		items := itemsByConversation[id]
		if items == nil {
			items = []json.RawMessage{}
		}
		raw, err := json.Marshal(items)
		if err != nil {
			return nil, fmt.Errorf("marshal history for conversation %s: %w", id, err)
		}
		result[id] = raw
	}
	return result, nil
}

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

package entity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
)

const (
	ConversationMessageTable      = "conversation_message"
	ConversationReferenceTable    = "conversation_reference"
	ApiConversationMessageTable   = "api_4_conversation_message"
	ApiConversationReferenceTable = "api_4_conversation_reference"
	ConversationHistoryIDColumn   = "conversation_id"
)

// HistoryModel returns the typed row model for a history child table. History
// inserts must carry it: GORM's create callback calls result.LastInsertId()
// on every schema-less (Table+map) insert, which MySQL answers with a silent
// 0 but lib/pq — the Vastbase driver — rejects with "LastInsertId is not
// supported by this driver", failing writes that actually succeeded. With the
// model attached GORM sees the composite string primary key and skips the
// read-back entirely.
func HistoryModel(table string) interface{} {
	switch table {
	case ConversationMessageTable:
		return &ConversationMessage{}
	case ConversationReferenceTable:
		return &ConversationReference{}
	case ApiConversationMessageTable:
		return &API4ConversationMessage{}
	case ApiConversationReferenceTable:
		return &API4ConversationReference{}
	default:
		panic("unknown conversation history table: " + table)
	}
}

func splitHistory(raw json.RawMessage, kind string) ([]json.RawMessage, error) {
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
	if kind == "message" {
		if wrapped, ok := object["messages"]; ok {
			return splitHistory(wrapped, kind)
		}
		return nil, errors.New("conversation message object has no messages array")
	}
	if _, ok := object["chunks"]; ok {
		return []json.RawMessage{raw}, nil
	}
	if _, ok := object["doc_aggs"]; ok {
		return []json.RawMessage{raw}, nil
	}

	positions := make([]int, 0, len(object))
	byPosition := make(map[int]json.RawMessage, len(object))
	for key, value := range object {
		position, err := strconv.Atoi(key)
		if err != nil {
			return nil, fmt.Errorf("conversation reference key %q is not numeric", key)
		}
		positions = append(positions, position)
		byPosition[position] = value
	}
	sort.Ints(positions)
	items := make([]json.RawMessage, 0, len(positions))
	for _, position := range positions {
		items = append(items, byPosition[position])
	}
	return items, nil
}

func FlattenMessage(item json.RawMessage) (ConversationMessageFields, error) {
	var fields ConversationMessageFields
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(item, &metadata); err != nil {
		return fields, err
	}
	if metadata == nil {
		return fields, errors.New("conversation message must be a JSON object")
	}
	for key, target := range map[string]interface{}{
		"id": &fields.MessageID, "role": &fields.Role, "status": &fields.Status,
		"thumbup": &fields.ThumbUp, "feedback": &fields.Feedback, "created_at": &fields.CreatedAt,
		"prompt": &fields.Prompt, "usage": &fields.Usage, "elapsed_ms": &fields.ElapsedMs, "reference": &fields.Reference,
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

func MessageValues(fields ConversationMessageFields) map[string]interface{} {
	var reference interface{}
	if len(fields.Reference) > 0 {
		reference = string(fields.Reference)
	}
	return map[string]interface{}{
		"message_id": fields.MessageID, "role": fields.Role, "content": fields.Content, "content_type": fields.ContentType,
		"status": fields.Status, "thumb_up": fields.ThumbUp, "feedback": fields.Feedback, "created_at": fields.CreatedAt, "metadata": fields.Metadata,
		"prompt": fields.Prompt, "usage": fields.Usage, "elapsed_ms": fields.ElapsedMs, "reference": reference,
	}
}

// HistoryRows flattens a message or reference payload into child rows. Its
// positions are the payload indexes, starting from zero.
func HistoryRows(kind, conversationID string, raw json.RawMessage) ([]map[string]interface{}, error) {
	items, err := splitHistory(raw, kind)
	if err != nil {
		return nil, fmt.Errorf("split %s history: %w", kind, err)
	}
	rows := make([]map[string]interface{}, 0, len(items))
	for position, item := range items {
		row := map[string]interface{}{"conversation_id": conversationID, "position": position, "reference": string(item)}
		if kind == "message" {
			fields, err := FlattenMessage(item)
			if err != nil {
				return nil, fmt.Errorf("flatten message %d: %w", position, err)
			}
			row = MessageValues(fields)
			row["conversation_id"], row["position"] = conversationID, position
		}
		rows = append(rows, row)
	}
	return rows, nil
}

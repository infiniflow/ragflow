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
	"testing"
	"time"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/agent/runlog"
)

type recordingAgentLogStore struct {
	writes []string
}

func (s *recordingAgentLogStore) Set(ctx context.Context, key, value string, ttl time.Duration) bool {
	s.writes = append(s.writes, value)
	return true
}

// memoryAgentLogStore keeps the written payload so a test can read it back the
// way the get_agent_logs handler does.
type memoryAgentLogStore struct {
	values map[string]string
	writes []string
}

func (s *memoryAgentLogStore) Set(ctx context.Context, key, value string, ttl time.Duration) bool {
	s.values[key] = value
	s.writes = append(s.writes, value)
	return true
}

func (s *memoryAgentLogStore) Get(ctx context.Context, key string) (string, error) {
	// kvrocks.Get reports a missing key as an empty payload, not as an error.
	return s.values[key], nil
}

// TestPersistAgentToolInvocationsWritesTheFirstTraceOfANewRun covers a run
// whose log does not exist yet: the getter answers a missing key with an empty
// payload. Decoding that payload fails, so treating it as an unreadable log
// would abort every first write and leave new runs without any tool trace.
func TestPersistAgentToolInvocationsWritesTheFirstTraceOfANewRun(t *testing.T) {
	store := &memoryAgentLogStore{values: map[string]string{}}
	h := (&AgentHandler{}).WithRedisGetter(store.Get).WithRedisStore(store)

	h.persistAgentToolInvocations(context.Background(), "canvas-1", canvas.RunEvent{
		Type:      "node_finished",
		MessageID: "message-1",
		Data:      `{"component_id":"first","component_name":"First","outputs":{"tool_invocations":[{"tool_name":"added"}]}}`,
	})

	if len(store.writes) != 1 {
		t.Fatalf("expected the first trace to be written, got %d writes", len(store.writes))
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(store.values[runlog.Key("canvas-1", "message-1")]), &entries); err != nil {
		t.Fatalf("written payload is not a JSON array: %v", err)
	}
	if len(entries) != 1 || entries[0]["component_id"] != "first" {
		t.Fatalf("unexpected readback: %v", entries)
	}
	if traces, ok := entries[0]["trace"].([]any); !ok || len(traces) != 1 {
		t.Fatalf("expected one trace on the first component, got %v", entries[0]["trace"])
	}
}

// TestPersistAgentToolInvocationsKeepsAnUndecodableLogIntact covers a stored
// trace log the decoder reads only partially: the first element is complete
// when the payload stops. Merging into the partial slice would persist just
// that prefix and drop every entry behind it, so the write is skipped instead.
func TestPersistAgentToolInvocationsKeepsAnUndecodableLogIntact(t *testing.T) {
	const stored = `[{"component_id":"first","trace":[{"tool_name":"kept"}]},{"component_id":"second","trace":[{"tool_name":"lost"}]}`
	store := &recordingAgentLogStore{}
	h := (&AgentHandler{}).
		WithRedisGetter(func(ctx context.Context, key string) (string, error) { return stored, nil }).
		WithRedisStore(store)

	h.persistAgentToolInvocations(context.Background(), "canvas-1", canvas.RunEvent{
		Type:      "node_finished",
		MessageID: "message-1",
		Data:      `{"component_id":"second","component_name":"Second","outputs":{"tool_invocations":[{"tool_name":"added"}]}}`,
	})

	if len(store.writes) != 0 {
		t.Fatalf("undecodable log was rewritten: %v", store.writes)
	}
}

// TestPersistAgentToolInvocationsIgnoresTrailingData covers a log that decodes
// completely and then carries extra data. The decoder reports that payload as
// an error even though every entry arrived, so the same guard applies: a log
// this process cannot account for is left for whoever wrote it.
func TestPersistAgentToolInvocationsIgnoresTrailingData(t *testing.T) {
	const stored = `[{"component_id":"first","trace":[{"tool_name":"kept"}]}] {"component_id":"second"}`
	store := &recordingAgentLogStore{}
	h := (&AgentHandler{}).
		WithRedisGetter(func(ctx context.Context, key string) (string, error) { return stored, nil }).
		WithRedisStore(store)

	h.persistAgentToolInvocations(context.Background(), "canvas-1", canvas.RunEvent{
		Type:      "node_finished",
		MessageID: "message-1",
		Data:      `{"component_id":"second","component_name":"Second","outputs":{"tool_invocations":[{"tool_name":"added"}]}}`,
	})

	if len(store.writes) != 0 {
		t.Fatalf("log with trailing data was rewritten: %v", store.writes)
	}
}

// TestPersistAgentToolInvocationsMergesIntoADecodableLog guards the path the
// skip above must not break: a readable log still receives the new traces.
func TestPersistAgentToolInvocationsMergesIntoADecodableLog(t *testing.T) {
	const stored = `[{"component_id":"first","trace":[{"tool_name":"kept"}]}]`
	store := &recordingAgentLogStore{}
	h := (&AgentHandler{}).
		WithRedisGetter(func(ctx context.Context, key string) (string, error) { return stored, nil }).
		WithRedisStore(store)

	h.persistAgentToolInvocations(context.Background(), "canvas-1", canvas.RunEvent{
		Type:      "node_finished",
		MessageID: "message-1",
		Data:      `{"component_id":"second","component_name":"Second","outputs":{"tool_invocations":[{"tool_name":"added"}]}}`,
	})

	if len(store.writes) != 1 {
		t.Fatalf("expected exactly one write, got %d", len(store.writes))
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(store.writes[0]), &entries); err != nil {
		t.Fatalf("written payload is not a JSON array: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected the stored entry plus the new one, got %d entries", len(entries))
	}
	if entries[0]["component_id"] != "first" || entries[1]["component_id"] != "second" {
		t.Fatalf("unexpected entry order: %v", entries)
	}
}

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

package component

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/testutil"
)

const testFailoverGroupID = "88b17c7a88b17c7a88b17c7a88b17c7a"

func openFailoverTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}

type recordedCall struct {
	toolChoice *schema.ToolChoice
	exhausted  bool
}

type failoverStubModel struct {
	id          string
	mu          sync.Mutex
	genCalls    []recordedCall
	strCalls    []recordedCall
	onGenerate  func(call int) (*schema.Message, error)
	onStream    func(call int) (*schema.StreamReader[*schema.Message], error)
	onWithTools func()
}

func (m *failoverStubModel) record(input []*schema.Message, opts []model.Option) recordedCall {
	commonOpts := model.GetCommonOptions(&model.Options{}, opts...)
	exhausted := false
	for _, msg := range input {
		if msg != nil && strings.Contains(msg.Content, "tool-call budget is exhausted") {
			exhausted = true
			break
		}
	}
	return recordedCall{
		toolChoice: commonOpts.ToolChoice,
		exhausted:  exhausted,
	}
}

func (m *failoverStubModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	if m.onWithTools != nil {
		m.onWithTools()
	}
	return m, nil
}

func (m *failoverStubModel) Generate(_ context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	m.mu.Lock()
	m.genCalls = append(m.genCalls, m.record(input, opts))
	call := len(m.genCalls)
	m.mu.Unlock()
	if m.onGenerate != nil {
		return m.onGenerate(call)
	}
	return &schema.Message{Role: schema.Assistant, Content: "ok:" + m.id}, nil
}

func (m *failoverStubModel) Stream(_ context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	m.mu.Lock()
	m.strCalls = append(m.strCalls, m.record(input, opts))
	call := len(m.strCalls)
	m.mu.Unlock()
	if m.onStream != nil {
		return m.onStream(call)
	}
	return schema.StreamReaderFromArray([]*schema.Message{{Role: schema.Assistant, Content: "ok:" + m.id}}), nil
}

func extractStubModelID(m model.ToolCallingChatModel) string {
	if rl, ok := m.(*roundLimitedChatModel); ok {
		return extractStubModelID(rl.ToolCallingChatModel)
	}
	if s, ok := m.(*failoverStubModel); ok {
		return s.id
	}
	return ""
}

func assertNotExhausted(t *testing.T, label string, call recordedCall) {
	t.Helper()
	if call.toolChoice != nil && *call.toolChoice == schema.ToolChoiceForbidden {
		t.Fatalf("%s received ToolChoiceForbidden before spending a round", label)
	}
	if call.exhausted {
		t.Fatalf("%s received budget-exhausted system prompt before spending a round", label)
	}
}

func assertExhausted(t *testing.T, label string, call recordedCall) {
	t.Helper()
	if call.toolChoice == nil || *call.toolChoice != schema.ToolChoiceForbidden {
		t.Fatalf("%s toolChoice = %v, want ToolChoiceForbidden", label, call.toolChoice)
	}
	if !call.exhausted {
		t.Fatalf("%s missing budget-exhausted system prompt after spending the round", label)
	}
}

func newTestGroupFailoverModel(t *testing.T, memberA, memberB *failoverStubModel, remaining int) *groupFailoverChatModel {
	t.Helper()
	limiter := &roundLimitedChatModel{
		ToolCallingChatModel: memberA,
		modelName:            "model-a",
		remaining:            remaining,
	}
	group := agentModelGroup{
		modelRef: "gp-" + testFailoverGroupID,
		tenantID: "tenant-1",
		db:       openFailoverTestDB(t),
		driver:   "openai",
		apiKey:   "test-key",
		baseURL:  "https://example.invalid",
	}
	return newGroupFailoverChatModel(limiter, "member-a", group, func(context.Context, string, string, string, string) (model.ToolCallingChatModel, error) {
		return memberB, nil
	})
}

func TestGroupFailoverGeneratePreservesRoundBudget(t *testing.T) {
	memberA := &failoverStubModel{
		id: "member-a",
		onGenerate: func(int) (*schema.Message, error) {
			return nil, errors.New("temporary 503")
		},
	}
	memberB := &failoverStubModel{id: "member-b"}
	wrapped := newTestGroupFailoverModel(t, memberA, memberB, 1)

	msg, err := wrapped.Generate(t.Context(), []*schema.Message{schema.UserMessage("hello")})
	if err != nil {
		t.Fatalf("Turn 1 Generate error = %v, want nil via failover", err)
	}
	if msg.Content != "ok:member-b" {
		t.Fatalf("Turn 1 content = %q, want ok:member-b", msg.Content)
	}
	if len(memberA.genCalls) != 1 || len(memberB.genCalls) != 1 {
		t.Fatalf("calls = (A:%d, B:%d), want (1, 1)", len(memberA.genCalls), len(memberB.genCalls))
	}
	assertNotExhausted(t, "Turn 1 member-b", memberB.genCalls[0])

	// Turn 2 must now see the exhausted budget after Turn 1 succeeded.
	_, err = wrapped.Generate(t.Context(), []*schema.Message{schema.UserMessage("follow-up")})
	if err != nil {
		t.Fatalf("Turn 2 Generate error = %v, want nil", err)
	}
	if len(memberB.genCalls) != 2 {
		t.Fatalf("member-b calls = %d, want 2", len(memberB.genCalls))
	}
	assertExhausted(t, "Turn 2 member-b", memberB.genCalls[1])
}

func TestGroupFailoverStreamPreservesRoundBudgetOnEarlyFailure(t *testing.T) {
	cases := []struct {
		name     string
		onStream func(int) (*schema.StreamReader[*schema.Message], error)
	}{
		{
			name: "sync_stream_error",
			onStream: func(int) (*schema.StreamReader[*schema.Message], error) {
				return nil, errors.New("temporary 503")
			},
		},
		{
			name: "async_stream_error_before_output",
			onStream: func(int) (*schema.StreamReader[*schema.Message], error) {
				reader, writer := schema.Pipe[*schema.Message](1)
				go func() {
					defer writer.Close()
					writer.Send(nil, errors.New("connection reset before first chunk"))
				}()
				return reader, nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			memberA := &failoverStubModel{id: "member-a", onStream: tc.onStream}
			memberB := &failoverStubModel{id: "member-b"}
			wrapped := newTestGroupFailoverModel(t, memberA, memberB, 1)

			stream, err := wrapped.Stream(t.Context(), []*schema.Message{schema.UserMessage("hello")})
			if err != nil {
				t.Fatalf("Turn 1 Stream error = %v", err)
			}
			chunk, rerr := stream.Recv()
			stream.Close()
			if rerr != nil || chunk == nil || chunk.Content != "ok:member-b" {
				t.Fatalf("Turn 1 Recv = (%v, %v), want ok:member-b", chunk, rerr)
			}
			if len(memberA.strCalls) != 1 || len(memberB.strCalls) != 1 {
				t.Fatalf("calls = (A:%d, B:%d), want (1, 1)", len(memberA.strCalls), len(memberB.strCalls))
			}
			assertNotExhausted(t, "Turn 1 member-b", memberB.strCalls[0])

			// Turn 2 must now see the exhausted budget after Turn 1 succeeded.
			stream2, err := wrapped.Stream(t.Context(), []*schema.Message{schema.UserMessage("follow-up")})
			if err != nil {
				t.Fatalf("Turn 2 Stream error = %v", err)
			}
			_, rerr = stream2.Recv()
			if rerr != nil && !errors.Is(rerr, io.EOF) {
				stream2.Close()
				t.Fatalf("Turn 2 Recv error = %v", rerr)
			}
			stream2.Close()
			if len(memberB.strCalls) != 2 {
				t.Fatalf("member-b calls = %d, want 2", len(memberB.strCalls))
			}
			assertExhausted(t, "Turn 2 member-b", memberB.strCalls[1])
		})
	}
}

func TestGroupFailoverWithToolsSnapshotsModelAndMemberID(t *testing.T) {
	var wrapped *groupFailoverChatModel
	memberB := &failoverStubModel{id: "member-b"}
	memberA := &failoverStubModel{
		id: "member-a",
		onWithTools: func() {
			// Simulate a concurrent failover swap completing after WithTools
			// selects member-a and before WithTools constructs the returned wrapper.
			wrapped.mu.Lock()
			wrapped.inner = memberB
			wrapped.currentID = "member-b"
			wrapped.mu.Unlock()
		},
	}
	group := agentModelGroup{
		modelRef: "gp-" + testFailoverGroupID,
		tenantID: "tenant-1",
		db:       openFailoverTestDB(t),
		driver:   "openai",
		apiKey:   "test-key",
		baseURL:  "https://example.invalid",
	}
	wrapped = newGroupFailoverChatModel(memberA, "member-a", group, func(context.Context, string, string, string, string) (model.ToolCallingChatModel, error) {
		return memberB, nil
	})

	bound, err := wrapped.WithTools([]*schema.ToolInfo{{Name: "search"}})
	if err != nil {
		t.Fatalf("WithTools error = %v", err)
	}
	gf := bound.(*groupFailoverChatModel)
	gotModelID := extractStubModelID(gf.inner)
	if gotModelID != gf.currentID {
		t.Fatalf("mismatched snapshot: model=%q currentID=%q, want both member-a", gotModelID, gf.currentID)
	}
}

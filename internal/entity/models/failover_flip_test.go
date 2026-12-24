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
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"

	"ragflow/internal/common"
)

// failoverFlipDriver is a two-behaviour stub: the failing entries return a
// configurable error, the serving entry answers "ok". It embeds the shared
// captureToolDriver stub so it satisfies the full ModelDriver interface.
type failoverFlipDriver struct {
	*captureToolDriver
	invoke func() error
	calls  int
}

func (d *failoverFlipDriver) ChatWithMessages(_ context.Context, _ string, _ []Message, _ *APIConfig, _ *ChatConfig, _ *common.ModelUsage) (*ChatResponse, error) {
	d.calls++
	if d.invoke != nil {
		if err := d.invoke(); err != nil {
			return nil, err
		}
	}
	answer := "ok"
	return &ChatResponse{Answer: &answer}, nil
}

func (d *failoverFlipDriver) ChatStreamlyWithSender(_ context.Context, _ string, _ []Message, _ *APIConfig, _ *ChatConfig, _ *common.ModelUsage, sender func(*string, *string) error) error {
	d.calls++
	if d.invoke != nil {
		if err := d.invoke(); err != nil {
			return err
		}
	}
	answer := "ok"
	return sender(&answer, nil)
}

// TestFailoverChainFlipReportsFailedMember checks the flip contract across
// both generation paths: a chain entry carrying a tenant-model ID that fails
// a member-health failure reports that ID to the flip callback, while the
// serving entry triggers nothing. The status set mirrors the criterion every
// other model-call flip path applies (IsRequestRejected): the member-health
// 401/402/403, the transient 408/429, and 5xx all flip.
func TestFailoverChainFlipReportsFailedMember(t *testing.T) {
	for _, status := range []int{
		http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden,
		http.StatusRequestTimeout, http.StatusTooManyRequests,
		http.StatusInternalServerError, http.StatusServiceUnavailable,
	} {
		for _, streaming := range []bool{false, true} {
			t.Run(fmt.Sprintf("status=%d/stream=%v", status, streaming), func(t *testing.T) {
				failed := &failoverFlipDriver{invoke: func() error {
					return &APIStatusError{Status: status, Body: "down"}
				}}
				succeeded := &failoverFlipDriver{}
				var flipped []string
				model, err := NewFailoverEinoChatModelWithFlip([]*ChatModel{
					{ModelDriver: failed, ModelName: ptr("primary"), ModelID: "member-a"},
					{ModelDriver: succeeded, ModelName: ptr("fallback"), ModelID: "member-b"},
				}, nil, nil, func(_ context.Context, memberID string, err error) {
					if memberID != "member-a" {
						t.Errorf("flip memberID = %q, want member-a", memberID)
					}
					if err == nil {
						t.Error("flip err = nil, want the provider failure")
					}
					flipped = append(flipped, memberID)
				})
				if err != nil {
					t.Fatal(err)
				}
				messages := []*schema.Message{schema.SystemMessage("hi")}
				retries := 0
				ctx := WithModelRetry(t.Context(), func() { retries++ })
				if streaming {
					stream, serr := model.Stream(ctx, messages)
					if serr != nil {
						t.Fatal(serr)
					}
					defer stream.Close()
					for {
						if _, err := stream.Recv(); err == io.EOF {
							break
						} else if err != nil {
							break
						}
					}
				} else if _, gerr := model.Generate(ctx, messages); gerr != nil {
					t.Fatal(gerr)
				}
				if retries != 1 {
					t.Fatalf("model switches = %d, want 1", retries)
				}
				if len(flipped) != 1 || flipped[0] != "member-a" {
					t.Fatalf("flipped = %v, want exactly [member-a]", flipped)
				}
				if failed.calls != 1 || succeeded.calls != 1 {
					t.Fatalf("calls: failed=%d succeeded=%d, want 1 and 1", failed.calls, succeeded.calls)
				}
			})
		}
	}
}

// TestFailoverChainFlipSkipsRequestSpecificFailures checks the flip gate: a
// request-specific rejection (plain 4xx-class error) must NOT reach the flip
// callback — it fails identically on every member and flipping would retire
// a healthy provider. Entries without a tenant-model ID never report either.
func TestFailoverChainFlipSkipsRequestSpecificFailures(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%v", streaming), func(t *testing.T) {
			failed := &failoverFlipDriver{invoke: func() error {
				return &APIStatusError{Status: http.StatusBadRequest, Body: "bad request"}
			}}
			anonymous := &failoverFlipDriver{invoke: func() error {
				return errors.New("plain failure without member identity")
			}}
			succeeded := &failoverFlipDriver{}
			model, err := NewFailoverEinoChatModelWithFlip([]*ChatModel{
				{ModelDriver: failed, ModelName: ptr("bad-request"), ModelID: "member-a"},
				{ModelDriver: anonymous, ModelName: ptr("no-identity")},
				{ModelDriver: succeeded, ModelName: ptr("fallback"), ModelID: "member-b"},
			}, nil, nil, func(_ context.Context, memberID string, err error) {
				t.Errorf("flip callback fired for %q, want no callback at all", memberID)
			})
			if err != nil {
				t.Fatal(err)
			}
			messages := []*schema.Message{schema.SystemMessage("hi")}
			if streaming {
				stream, serr := model.Stream(t.Context(), messages)
				if serr != nil {
					t.Fatal(serr)
				}
				defer stream.Close()
				for {
					if _, err := stream.Recv(); err == io.EOF {
						break
					} else if err != nil {
						t.Fatalf("unexpected stream error: %v", err)
					}
				}
			} else if _, gerr := model.Generate(t.Context(), messages); gerr != nil {
				t.Fatal(gerr)
			}
			if failed.calls != 1 || anonymous.calls != 1 || succeeded.calls != 1 {
				t.Fatalf("calls: %d/%d/%d, want 1/1/1", failed.calls, anonymous.calls, succeeded.calls)
			}
		})
	}
}

// TestFailoverChainFlipSurvivesWithToolsCopy guards the agentic path: the
// ReAct agent binds tools per call through WithTools, and WithToolChoice
// derives another copy the same way. Those copies must carry the flip
// callback — a dropped callback means the chain still fails over in memory
// while the dead member is never marked inactive in the model group.
func TestFailoverChainFlipSurvivesWithToolsCopy(t *testing.T) {
	failed := &failoverFlipDriver{invoke: func() error {
		return &APIStatusError{Status: http.StatusServiceUnavailable, Body: "down"}
	}}
	succeeded := &failoverFlipDriver{}
	var flipped []string
	model, err := NewFailoverEinoChatModelWithFlip([]*ChatModel{
		{ModelDriver: failed, ModelName: ptr("primary"), ModelID: "member-a"},
		{ModelDriver: succeeded, ModelName: ptr("fallback"), ModelID: "member-b"},
	}, nil, nil, func(_ context.Context, memberID string, _ error) {
		flipped = append(flipped, memberID)
	})
	if err != nil {
		t.Fatal(err)
	}

	tools, terr := model.WithTools([]*schema.ToolInfo{{Name: "search_semantic_chunks"}})
	if terr != nil {
		t.Fatal(terr)
	}
	withTools, ok := tools.(*EinoChatModel)
	if !ok {
		t.Fatalf("WithTools returned %T, want *EinoChatModel", tools)
	}

	withChoice := model.WithToolChoice("auto")

	messages := []*schema.Message{schema.SystemMessage("hi")}
	for name, derived := range map[string]*EinoChatModel{"WithTools": withTools, "WithToolChoice": withChoice} {
		if _, gerr := derived.Generate(t.Context(), messages); gerr != nil {
			t.Fatalf("%s copy: %v", name, gerr)
		}
		if len(flipped) != 1 || flipped[0] != "member-a" {
			t.Fatalf("%s copy: flipped = %v, want exactly [member-a]", name, flipped)
		}
		flipped = nil
		if failed.calls != 1 || succeeded.calls != 1 {
			t.Fatalf("%s copy: calls: failed=%d succeeded=%d, want 1 and 1", name, failed.calls, succeeded.calls)
		}
		failed.calls, succeeded.calls = 0, 0
	}
}

// TestFailoverChainFlipSkipsCallerFinishedContext pins the boundary between
// the caller's budget and the member's health: a failure surfacing after the
// caller's own context was cancelled belongs to the caller — a run past its
// deadline, a client disconnect — and must not retire a member that may be
// perfectly healthy. A member's OWN timeout still flips, because in that case
// the caller context is alive while the driver reports its deadline.
func TestFailoverChainFlipSkipsCallerFinishedContext(t *testing.T) {
	gate := make(chan struct{})
	failed := &failoverFlipDriver{invoke: func() error {
		<-gate // hold the attempt until the caller's context is done
		return &APIStatusError{Status: http.StatusServiceUnavailable, Body: "down"}
	}}
	var flipped []string
	model, err := NewFailoverEinoChatModelWithFlip([]*ChatModel{
		{ModelDriver: failed, ModelName: ptr("primary"), ModelID: "member-a"},
	}, nil, nil, func(_ context.Context, memberID string, _ error) {
		flipped = append(flipped, memberID)
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	genErr := make(chan error, 1)
	go func() {
		_, gerr := model.Generate(ctx, []*schema.Message{schema.SystemMessage("hi")})
		genErr <- gerr
	}()
	cancel()
	close(gate)
	if gerr := <-genErr; gerr == nil {
		t.Fatal("Generate on a cancelled context must fail")
	}
	if len(flipped) != 0 {
		t.Fatalf("flipped = %v, want no flip on a finished caller context", flipped)
	}
}

// TestFailoverChainFlipSkipsReceiverClosedStream pins the other caller-driven
// failure mode: the consumer closes the stream reader before the first delta,
// the driver's next send comes back with the receiver-closed sentinel, and
// that local delivery artifact must not retire the member — the sweep still
// moves on to the fallback, which is exactly the in-memory behaviour callers
// expect.
func TestFailoverChainFlipSkipsReceiverClosedStream(t *testing.T) {
	gate := make(chan struct{})
	blocked := &failoverFlipDriver{invoke: func() error {
		<-gate // hold until the receiving side is closed
		return nil
	}}
	succeeded := &failoverFlipDriver{}
	var flipped []string
	model, err := NewFailoverEinoChatModelWithFlip([]*ChatModel{
		{ModelDriver: blocked, ModelName: ptr("primary"), ModelID: "member-a"},
		{ModelDriver: succeeded, ModelName: ptr("fallback"), ModelID: "member-b"},
	}, nil, nil, func(_ context.Context, memberID string, _ error) {
		flipped = append(flipped, memberID)
	})
	if err != nil {
		t.Fatal(err)
	}

	stream, serr := model.Stream(t.Context(), []*schema.Message{schema.SystemMessage("hi")})
	if serr != nil {
		t.Fatal(serr)
	}
	stream.Close()
	close(gate)

	// The skip decision for member-a precedes the fallback attempt, so once
	// the fallback is reached the verdict is final.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && succeeded.calls == 0 {
		time.Sleep(time.Millisecond)
	}
	if succeeded.calls == 0 {
		t.Fatal("fallback member was never reached")
	}
	if len(flipped) != 0 {
		t.Fatalf("flipped = %v, want no flip when the receiver closed the stream", flipped)
	}
}

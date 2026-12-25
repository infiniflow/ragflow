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

package nats

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"ragflow/internal/common"
)

// waitForConsumerPending blocks until the default-lane consumer reports at
// least want messages pending. PublishTask returning only guarantees the
// message reached the stream; it does not guarantee the durable consumer has
// caught up. Pulling before the consumer is visible can return (nil, nil)
// within the per-lane tierFetchWindow and fail tests that expect a message.
// Polling NumPending removes that publish-to-visible race instead of relying
// on a larger pull budget.
func waitForConsumerPending(t *testing.T, queue *NatsEngine, want int) {
	t.Helper()
	consumer, err := queue.consumerHandle(defaultTier())
	if err != nil {
		t.Fatalf("consumer handle: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		info, err := consumer.Info(t.Context())
		if err != nil {
			t.Fatalf("consumer info: %v", err)
		}
		if info.NumPending >= uint64(want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("consumer pending = %d, want >= %d", info.NumPending, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForStreamMsgs(t *testing.T, ctx context.Context, queue *NatsEngine, want uint64) {
	t.Helper()
	for {
		info, err := queue.streams[defaultTier()].Info(ctx)
		if err != nil {
			t.Fatalf("stream info after ACKs: %v", err)
		}
		if info.State.Msgs == want {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("stream holds %d messages after ACKs, want %d: %v", info.State.Msgs, want, ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func listMessageTaskIDs(t *testing.T, messages []map[string]string) []string {
	t.Helper()
	ids := make([]string, 0, len(messages))
	for _, m := range messages {
		var task common.TaskMessage
		if err := json.Unmarshal([]byte(m["message"]), &task); err != nil {
			t.Fatalf("unmarshal listed message: %v", err)
		}
		ids = append(ids, task.TaskID)
	}
	return ids
}

// TestListMessagesSkipsAckedGaps covers a WorkQueue stream whose acked messages
// left a run of holes between FirstSeq and LastSeq. GetMsg answers
// ErrMsgNotFound for those sequences; treating the first one as the end of the
// stream truncated the listing and hid every later message.
func TestListMessagesSkipsAckedGaps(t *testing.T) {
	queue := newTaskQueue(t)
	publishTask(t, queue, "keep-1")
	publishTask(t, queue, "gap-1")
	publishTask(t, queue, "gap-2")
	publishTask(t, queue, "gap-3")
	publishTask(t, queue, "keep-2")
	// The consumer may not see the published messages on its first round trip;
	// wait until all five are pending before pulling, otherwise the per-lane
	// fetch window can expire with an empty result (flake seen in parallel CI).
	waitForConsumerPending(t, queue, 5)

	ctx, cancel := publishedPullContext(t)
	defer cancel()

	// Pull the first four and ack only the middle three, so a contiguous run of
	// removed sequences sits between two live messages.
	first, err := queue.PullMessage(ctx)
	if err != nil {
		t.Fatalf("pull first: %v", err)
	}
	if first == nil {
		t.Fatal("pull first: no message")
	}
	for _, want := range []string{"gap-1", "gap-2", "gap-3"} {
		handle, pullErr := queue.PullMessage(ctx)
		if pullErr != nil {
			t.Fatalf("pull %s: %v", want, pullErr)
		}
		if handle == nil {
			t.Fatalf("pull %s: no message", want)
		}
		if got := handle.GetMessage().TaskID; got != want {
			t.Fatalf("pulled %q, want %s", got, want)
		}
		if ackErr := handle.Ack(); ackErr != nil {
			t.Fatalf("ack %s: %v", want, ackErr)
		}
	}

	// Ack publishes asynchronously. Wait for JetStream to remove the three
	// messages so the listing actually encounters the intended gap.
	waitForStreamMsgs(t, ctx, queue, 2)

	messages, err := queue.ListMessages("ingestion", false)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("ListMessages returned %d messages, want 2: an acked gap must be skipped, not end the listing",
			len(messages))
	}
	got := listMessageTaskIDs(t, messages)
	want := []string{"keep-1", "keep-2"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("listed task ids = %v, want %v", got, want)
		}
	}
}

// sparseTierStream is a jetstream.Stream whose retained messages sit far apart.
// A plain GetMsg probes one sequence; the subject-scoped form answers with the
// first sequence >= seq carrying that subject, which is what the listing uses
// to jump over a run of acked sequences. getCalls counts both, so the test can
// assert the jump instead of one round trip per hole.
type sparseTierStream struct {
	jetstream.Stream

	subject   string
	firstSeq  uint64
	lastSeq   uint64
	retained  map[uint64][]byte
	getCalls  int
	scopedGet int
}

func (s *sparseTierStream) Info(ctx context.Context, opts ...jetstream.StreamInfoOpt) (*jetstream.StreamInfo, error) {
	return &jetstream.StreamInfo{
		Config: jetstream.StreamConfig{Name: "sparse-test", Subjects: []string{s.subject}},
		State: jetstream.StreamState{
			Msgs:     uint64(len(s.retained)),
			FirstSeq: s.firstSeq,
			LastSeq:  s.lastSeq,
		},
	}, nil
}

func (s *sparseTierStream) GetMsg(ctx context.Context, seq uint64, opts ...jetstream.GetMsgOpt) (*jetstream.RawStreamMsg, error) {
	s.getCalls++
	if len(opts) > 0 {
		s.scopedGet++
		var next uint64
		for sq := range s.retained {
			if sq >= seq && (next == 0 || sq < next) {
				next = sq
			}
		}
		if next == 0 {
			return nil, jetstream.ErrMsgNotFound
		}
		return s.rawMsg(next), nil
	}
	if data, ok := s.retained[seq]; ok {
		return s.rawMsgWithData(seq, data), nil
	}
	return nil, jetstream.ErrMsgNotFound
}

func (s *sparseTierStream) rawMsg(seq uint64) *jetstream.RawStreamMsg {
	return s.rawMsgWithData(seq, s.retained[seq])
}

func (s *sparseTierStream) rawMsgWithData(seq uint64, data []byte) *jetstream.RawStreamMsg {
	return &jetstream.RawStreamMsg{Subject: s.subject, Sequence: seq, Data: data}
}

// TestListMessagesJumpsAcrossLongAckedRun pins the cost of a sparse stream: with
// sequence 1 and 100002 retained and every sequence between them acked, the
// listing must reach both messages without one GetMsg per missing sequence.
// Walking the hole one sequence at a time would issue ~100k sequential requests
// under the 10s deadline and fail the whole listing.
func TestListMessagesJumpsAcrossLongAckedRun(t *testing.T) {
	payload := func(id string) []byte {
		data, err := json.Marshal(common.TaskMessage{TaskID: id, TaskType: common.TaskTypeIngestionTask})
		if err != nil {
			t.Fatalf("marshal task: %v", err)
		}
		return data
	}
	stream := &sparseTierStream{
		subject:  "tasks.RAGFLOW",
		firstSeq: 1,
		lastSeq:  100002,
		retained: map[uint64][]byte{
			1:      payload("first"),
			100002: payload("last"),
		},
	}
	queue := &NatsEngine{streams: map[common.Tier]jetstream.Stream{defaultTier(): stream}}

	messages, err := queue.ListMessages("ingestion", false)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("ListMessages returned %d messages, want 2", len(messages))
	}
	got := listMessageTaskIDs(t, messages)
	if got[0] != "first" || got[1] != "last" {
		t.Fatalf("listed task ids = %v, want [first last]", got)
	}
	if stream.getCalls > 10 {
		t.Errorf("ListMessages issued %d GetMsg calls for a two-message sparse stream, want a bounded number: "+
			"it is probing each acked sequence instead of jumping to the next retained one", stream.getCalls)
	}
	if stream.scopedGet == 0 {
		t.Error("ListMessages never used the subject-scoped GetMsg to jump over the gap")
	}
}

// TestNextRetainedMsgErrorsSurface keeps a real lookup failure from being
// reported as an empty tail.
func TestNextRetainedMsgErrorsSurface(t *testing.T) {
	failing := &failingScopedStream{err: errors.New("boom")}
	if _, err := nextRetainedMsg(t.Context(), failing, []string{"tasks.RAGFLOW"}, 2); err == nil {
		t.Fatal("nextRetainedMsg returned nil error, want the lookup failure")
	}
}

type failingScopedStream struct {
	jetstream.Stream
	err error
}

func (s *failingScopedStream) GetMsg(ctx context.Context, seq uint64, opts ...jetstream.GetMsgOpt) (*jetstream.RawStreamMsg, error) {
	return nil, s.err
}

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
	"encoding/json"
	"testing"

	"ragflow/internal/common"
)

// TestListMessagesSkipsAckedGaps covers a WorkQueue stream whose acked message
// left a hole between FirstSeq and LastSeq. GetMsg answers ErrMsgNotFound for
// that sequence; treating it as the end of the stream truncated the listing and
// hid every later message, so the admin queue view silently under-reported.
func TestListMessagesSkipsAckedGaps(t *testing.T) {
	queue := newTaskQueue(t)
	publishTask(t, queue, "keep-1")
	publishTask(t, queue, "acked-gap")
	publishTask(t, queue, "keep-2")

	ctx, cancel := publishedPullContext(t)
	defer cancel()

	// Pull the first two and ack only the second, so the removed sequence sits
	// between two live ones instead of at the tail.
	first, err := queue.PullMessage(ctx)
	if err != nil {
		t.Fatalf("pull first: %v", err)
	}
	if first == nil {
		t.Fatal("pull first: no message")
	}
	second, err := queue.PullMessage(ctx)
	if err != nil {
		t.Fatalf("pull second: %v", err)
	}
	if second == nil {
		t.Fatal("pull second: no message")
	}
	if got := second.GetMessage().TaskID; got != "acked-gap" {
		t.Fatalf("second message = %q, want acked-gap", got)
	}
	if err := second.Ack(); err != nil {
		t.Fatalf("ack second: %v", err)
	}

	messages, err := queue.ListMessages("ingestion", false)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("ListMessages returned %d messages, want 2: an acked gap must be skipped, not end the listing",
			len(messages))
	}

	got := make([]string, 0, len(messages))
	for _, m := range messages {
		var task common.TaskMessage
		if err := json.Unmarshal([]byte(m["message"]), &task); err != nil {
			t.Fatalf("unmarshal listed message: %v", err)
		}
		got = append(got, task.TaskID)
	}
	want := []string{"keep-1", "keep-2"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("listed task ids = %v, want %v", got, want)
		}
	}
}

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
	"context"
	"errors"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"ragflow/internal/agent/runtime"
)

// budgetChatInvoker replays a fixed sequence of replies, one per call, and
// counts how many were consumed. A reply of "" with an error is an unanswered
// call; anything else is handed to GenJSON as the model's content.
type budgetChatInvoker struct {
	mu      sync.Mutex
	replies []budgetReply
	delay   time.Duration
	calls   int
}

type budgetReply struct {
	content string
	err     error
	// delay overrides the invoker's delay for this one reply, so a test can make
	// a single call slow without making every call slow.
	delay time.Duration
}

func (s *budgetChatInvoker) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	s.mu.Lock()
	index := s.calls
	s.calls++
	delay := s.delay
	var reply budgetReply
	if index < len(s.replies) {
		reply = s.replies[index]
		if reply.delay > 0 {
			delay = reply.delay
		}
	}
	s.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	if index >= len(s.replies) {
		return nil, errors.New("connection timeout")
	}
	if reply.err != nil {
		return nil, reply.err
	}
	return &ChatResponse{Content: reply.content}, nil
}

func hung() budgetReply {
	return budgetReply{err: errors.New("net/http: timeout awaiting response headers")}
}

func garbled() budgetReply {
	return budgetReply{content: "I could not answer that one."}
}

func answered(content string) budgetReply {
	return budgetReply{content: content}
}

// TestAHungEndpointSpendsTheTimeBudgetNotTheAttemptBudget pins which budget
// stops a loop that never gets an answer. The attempt budget is for replies that
// came back wrong; a call that never comes back costs the whole response-header
// timeout, so with a spent time budget the loop must give up after the first
// unanswered call instead of spending all five format retries on it.
func TestAHungEndpointSpendsTheTimeBudgetNotTheAttemptBudget(t *testing.T) {
	// Every call takes 5ms, so the 2ms budget is provably spent by the time the
	// first one fails: the loop's next decision cannot depend on clock
	// resolution.
	invoker := &budgetChatInvoker{delay: 5 * time.Millisecond, replies: []budgetReply{hung(), hung(), hung(), hung(), hung()}}
	ctx := WithRetryDelay(t.Context(), time.Millisecond)
	ctx = WithHangBudget(ctx, 2*time.Millisecond)
	if _, err := GenJSON(ctx, invoker, ChatRequest{}, 5); err == nil {
		t.Fatal("expected an error from an endpoint that never answers")
	}
	if invoker.calls != 1 {
		t.Errorf("calls = %d, want 1: the time budget was already spent, so a retry here only repeats the wait", invoker.calls)
	}
}

// TestAnUnansweredCallDoesNotSpendTheFormatRetries is the other half of the same
// claim, and the one the issue was filed about: two hangs followed by two
// garbled replies used to be four failures against a three-attempt budget, so
// the fifth call — the one that answers — was never made. The two kinds are now
// counted separately, so both retry budgets survive the hang cycle.
func TestAnUnansweredCallDoesNotSpendTheFormatRetries(t *testing.T) {
	invoker := &budgetChatInvoker{replies: []budgetReply{
		hung(), hung(), garbled(), garbled(), answered(`{"ok": true}`),
	}}
	ctx := WithRetryDelay(t.Context(), time.Millisecond)
	ctx = WithHangBudget(ctx, time.Hour)
	got, err := GenJSON(ctx, invoker, ChatRequest{}, 2)
	if err != nil {
		t.Fatalf("GenJSON returned %v, want the fifth call's answer", err)
	}
	if got["ok"] != true {
		t.Fatalf("result = %#v, want the parsed answer", got)
	}
	if invoker.calls != 5 {
		t.Fatalf("calls = %d, want 5 (two hangs + two garbled replies + the answer)", invoker.calls)
	}
}

// TestAnUnansweredCallStillHasItsOwnAttemptCap keeps the wall clock from turning
// into "retry until the ten minutes are gone" against an endpoint that fails
// instantly: the unanswered side keeps the same attempt cap as the format side.
func TestAnUnansweredCallStillHasItsOwnAttemptCap(t *testing.T) {
	invoker := &budgetChatInvoker{replies: []budgetReply{hung(), hung(), hung(), hung(), hung(), hung()}}
	ctx := WithRetryDelay(t.Context(), time.Millisecond)
	ctx = WithHangBudget(ctx, time.Hour)
	if _, err := GenJSON(ctx, invoker, ChatRequest{}, 2); err == nil {
		t.Fatal("expected an error")
	}
	if invoker.calls != 3 {
		t.Errorf("calls = %d, want 3 (1 call + 2 unanswered retries)", invoker.calls)
	}
}

// TestAMalformedReplyDoesNotSpendTheHangBudget is the mirror image of the test
// above, and the one review asked for. The budget is named after calls that do
// not answer, so a call that answers *badly* must not be charged for it: this
// invoker spends 250ms on a malformed reply with a 200ms budget, and an
// accounting that measured wall clock from the first call would then refuse to
// retry the transient failure that follows - although nothing had hung yet.
func TestAMalformedReplyDoesNotSpendTheHangBudget(t *testing.T) {
	slowGarbled := garbled()
	slowGarbled.delay = 250 * time.Millisecond
	invoker := &budgetChatInvoker{replies: []budgetReply{
		// One reply is slow and wrong; the second call fails fast; the third
		// answers. The slow malformed call is longer than the whole budget.
		slowGarbled, hung(), answered(`{"ok": true}`),
	}}
	ctx := WithRetryDelay(t.Context(), time.Millisecond)
	ctx = WithHangBudget(ctx, 200*time.Millisecond)
	got, err := GenJSON(ctx, invoker, ChatRequest{}, 2)
	if err != nil {
		t.Fatalf("GenJSON returned %v, want the third call's answer", err)
	}
	if got["ok"] != true {
		t.Fatalf("result = %#v, want the parsed answer", got)
	}
	if invoker.calls != 3 {
		t.Fatalf("calls = %d, want 3: a malformed reply's latency is not time spent waiting for an answer", invoker.calls)
	}
}

// TestASlowEndpointStopsWhenTheClockSaysSo proves the wall clock is really read:
// with an attempt cap of 10 and a budget that only two slow calls fit into, the
// loop stops long before the cap.
func TestASlowEndpointStopsWhenTheClockSaysSo(t *testing.T) {
	invoker := &budgetChatInvoker{delay: 150 * time.Millisecond, replies: []budgetReply{hung(), hung(), hung(), hung(), hung()}}
	ctx := WithRetryDelay(t.Context(), time.Millisecond)
	ctx = WithHangBudget(ctx, 200*time.Millisecond)
	started := time.Now()
	if _, err := GenJSON(ctx, invoker, ChatRequest{}, 10); err == nil {
		t.Fatal("expected an error")
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("GenJSON took %s: the time budget did not bound the loop", elapsed)
	}
	if invoker.calls > 3 {
		t.Fatalf("calls = %d, want at most 3: a 200ms budget cannot hold three 150ms calls", invoker.calls)
	}
}

// attemptFraction matches the "attempt N/M" shape the retry reporter prints. The
// two numbers are what a caller watching a compile sees, so a numerator above
// the denominator is the caller being told the run is further than it can go.
var attemptFraction = regexp.MustCompile(`attempt (\d+)/(\d+)`)

// TestProgressMessagesNeverNameAnAttemptAboveTheTotal covers the worst case the
// two independent caps allow: with maxRetries=2 the loop may make two malformed
// replies, two unanswered calls and then a fifth call that ends it. The reporter
// used to be told the total was maxRetries+1 = 3, so that fifth call was
// announced as "attempt 5/3".
func TestProgressMessagesNeverNameAnAttemptAboveTheTotal(t *testing.T) {
	invoker := &budgetChatInvoker{replies: []budgetReply{
		garbled(), hung(), garbled(), hung(), hung(),
	}}
	var messages []string
	ctx := runtime.WithProgressMessageCallback(t.Context(), func(component, message string) {
		messages = append(messages, message)
	})
	ctx = WithRetryDelay(ctx, time.Millisecond)
	// A generous clock budget keeps the attempt caps in charge here.
	ctx = WithHangBudget(ctx, time.Hour)
	if _, err := GenJSON(ctx, invoker, ChatRequest{}, 2); err == nil {
		t.Fatal("want an error once both caps are spent")
	}
	// Without this the assertion below could pass on a run that never got past
	// its third call.
	if invoker.calls < 4 {
		t.Fatalf("calls = %d, want at least 4: this test is about the calls past maxRetries+1", invoker.calls)
	}
	if len(messages) == 0 {
		t.Fatal("want progress messages")
	}
	for _, message := range messages {
		for _, match := range attemptFraction.FindAllStringSubmatch(message, -1) {
			attempt, _ := strconv.Atoi(match[1])
			total, _ := strconv.Atoi(match[2])
			if attempt > total {
				t.Fatalf("message reports attempt %d of %d: %q", attempt, total, message)
			}
		}
	}
}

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
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"ragflow/internal/common"
)

// defaultConsumerName is the default lane's task consumer (RAGFLOW_CONSUMER).
func defaultConsumerName() string {
	return tierStreams[defaultTier()].consumerName
}

func taskConsumerConfig(t *testing.T, queue *NatsEngine) jetstream.ConsumerConfig {
	t.Helper()
	consumer, err := queue.stream.Consumer(t.Context(), defaultConsumerName())
	if err != nil {
		t.Fatalf("task consumer: %v", err)
	}
	return consumer.CachedInfo().Config
}

func assertDurableTaskConsumer(t *testing.T, queue *NatsEngine) {
	t.Helper()
	cfg := taskConsumerConfig(t, queue)
	if cfg.Durable != defaultConsumerName() {
		t.Errorf("Durable = %q, want %q", cfg.Durable, defaultConsumerName())
	}
	if cfg.InactiveThreshold != 0 {
		t.Errorf("InactiveThreshold = %s, want 0 (never reaped)", cfg.InactiveThreshold)
	}
}

func taskConsumerInfo(t *testing.T, queue *NatsEngine) *jetstream.ConsumerInfo {
	t.Helper()
	consumer, err := queue.stream.Consumer(t.Context(), defaultConsumerName())
	if err != nil {
		t.Fatalf("task consumer: %v", err)
	}
	info, err := consumer.Info(t.Context())
	if err != nil {
		t.Fatalf("consumer info: %v", err)
	}
	return info
}

// deliverAndLeaveUnacked delivers count tasks and leaves them unacknowledged,
// as an ingestor killed mid-task does.
func deliverAndLeaveUnacked(t *testing.T, consumer jetstream.Consumer, count int) {
	t.Helper()
	batch, err := consumer.Fetch(count, jetstream.FetchMaxWait(5*time.Second))
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	delivered := 0
	for range batch.Messages() {
		delivered++
	}
	if err := batch.Error(); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if delivered != count {
		t.Fatalf("delivered %d messages, want %d", delivered, count)
	}
}

// The task consumer must be durable: an ephemeral one is reaped after 5s
// without a pull, so any ingestor downtime recreated it with fresh delivery
// counters and every poison message ran MaxDeliver times again.
func TestInitConsumer_CreatesDurableConsumer(t *testing.T) {
	assertDurableTaskConsumer(t, newTaskQueue(t))
}

// A deployment that still has the ephemeral RAGFLOW_CONSUMER must come up
// durable, and the task that was in flight must survive the migration: on a
// WorkQueue stream the consumer's unacknowledged messages and their delivery
// counts are the only record of the work, so the consumer is updated in place
// and never deleted. Its inactivity threshold cannot be cleared - a zero
// value is omitted by the client - so it is pushed out of reach instead.
func TestInitConsumer_AdoptsEphemeralConsumerKeepingItsWork(t *testing.T) {
	host, port := newEmbeddedNatsServer(t)
	queue := NewNatsEngine(host, port)
	if err := queue.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	ephemeral, err := queue.stream.CreateOrUpdateConsumer(t.Context(), jetstream.ConsumerConfig{
		Name:          defaultConsumerName(),
		AckPolicy:     jetstream.AckExplicitPolicy,
		MaxDeliver:    4,
		FilterSubject: common.DefaultTierSubject(),
		AckWait:       60 * time.Second,
		// MaxWaiting is immutable, and an older release left one that is not
		// the server default: an update that does not carry it back is
		// refused outright, which would leave every other setting as it was.
		MaxWaiting: 7,
	})
	if err != nil {
		t.Fatalf("create ephemeral consumer: %v", err)
	}
	if got := ephemeral.CachedInfo().Config.InactiveThreshold; got == 0 {
		t.Fatal("precondition: a consumer without Durable should get an inactivity threshold")
	}
	publishTask(t, queue, "in-flight")
	deliverAndLeaveUnacked(t, ephemeral, 1)

	if err := queue.InitConsumer(common.DefaultTierSubject()); err != nil {
		t.Fatalf("InitConsumer over an ephemeral consumer: %v", err)
	}

	cfg := taskConsumerConfig(t, queue)
	if cfg.Durable != defaultConsumerName() {
		t.Errorf("Durable = %q, want %q", cfg.Durable, defaultConsumerName())
	}
	if cfg.InactiveThreshold < 24*time.Hour {
		t.Errorf("InactiveThreshold = %s, want it pushed beyond any downtime", cfg.InactiveThreshold)
	}
	// The requested delivery limit now applies, so the lane stops handing out
	// a poison message at the limit this build asks for.
	if cfg.MaxDeliver != common.TaskMaxDeliver {
		t.Errorf("MaxDeliver = %d, want %d", cfg.MaxDeliver, common.TaskMaxDeliver)
	}
	if cfg.MaxWaiting != 7 {
		t.Errorf("MaxWaiting = %d, want the immutable 7 carried back", cfg.MaxWaiting)
	}
	// The task is still held by the consumer. A deleted consumer would have
	// handed it back as a fresh message, to be run a second time while the
	// first run may still be writing, with its delivery count back to zero.
	if info := taskConsumerInfo(t, queue); info.NumAckPending != 1 || info.NumPending != 0 {
		t.Fatalf("after the migration: NumAckPending=%d NumPending=%d, want 1 and 0",
			info.NumAckPending, info.NumPending)
	}

	// Redelivered once its lease lapses, counted as the second delivery. The
	// worker polls for it, as the ingestor's loop does: the redelivery waits
	// out the consumer's first backoff step.
	handle := pollForTask(t, queue, 30*time.Second)
	if handle == nil || handle.GetMessage().TaskID != "in-flight" {
		t.Fatalf("handle = %v, want the unacknowledged in-flight task", handle)
	}
	meta, err := handle.message.Metadata()
	if err != nil {
		t.Fatalf("delivery metadata: %v", err)
	}
	if meta.NumDelivered != 2 {
		t.Fatalf("NumDelivered = %d after the migration, want 2: the count must survive it", meta.NumDelivered)
	}
}

// pollForTask pulls until a task is delivered or the budget runs out, the way
// the ingestor's loop waits for a redelivery.
func pollForTask(t *testing.T, queue *NatsEngine, budget time.Duration) *NatsMessageHandle {
	t.Helper()
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		ctx, cancel := taskPullContext(t)
		handle, err := queue.PullMessage(ctx)
		cancel()
		if err != nil {
			t.Fatalf("PullMessage: %v", err)
		}
		if handle != nil {
			natsHandle, ok := handle.(*NatsMessageHandle)
			if !ok {
				t.Fatalf("PullMessage returned %T, want the NATS handle", handle)
			}
			return natsHandle
		}
	}
	return nil
}

// Both the ingestor's startup and the administrative pull endpoint initialize
// the consumer, so two initializers can run together. Neither may take work
// away from the other: a consumer deleted and recreated underneath a running
// ingestor hands every unacknowledged task to a second worker with its
// delivery count reset.
func TestInitConsumer_ConcurrentInitializersKeepEveryUnackedTask(t *testing.T) {
	queue := newTaskQueue(t)
	const inFlight = 3
	for i := range inFlight {
		publishTask(t, queue, fmt.Sprintf("in-flight-%d", i))
	}
	consumer, err := queue.stream.Consumer(t.Context(), defaultConsumerName())
	if err != nil {
		t.Fatalf("task consumer: %v", err)
	}
	deliverAndLeaveUnacked(t, consumer, inFlight)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = queue.InitConsumer(common.TaskSubject)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent InitConsumer %d: %v", i, err)
		}
	}

	assertDurableTaskConsumer(t, queue)
	info := taskConsumerInfo(t, queue)
	if info.NumAckPending != inFlight || info.NumPending != 0 {
		t.Fatalf("NumAckPending=%d NumPending=%d, want %d and 0: the in-flight tasks must stay with their owner",
			info.NumAckPending, info.NumPending, inFlight)
	}
	if info.NumRedelivered != 0 {
		t.Fatalf("NumRedelivered = %d, want 0: no task may be handed out twice by a reinitialization", info.NumRedelivered)
	}
}

func TestTaskConsumerMaxDeliverMatchesIngestorLimit(t *testing.T) {
	consumer, err := newTaskQueue(t).stream.Consumer(t.Context(), defaultConsumerName())
	if err != nil {
		t.Fatalf("task consumer: %v", err)
	}
	if got := consumer.CachedInfo().Config.MaxDeliver; got != common.TaskMaxDeliver {
		t.Fatalf("MaxDeliver = %d, want common.TaskMaxDeliver = %d", got, common.TaskMaxDeliver)
	}
}

// LastDelivery must be true on exactly the delivery after which the broker
// gives up: earlier would fail a task that can still be retried, and never
// would leave it RUNNING.
func TestTaskHandleReportsLastDelivery(t *testing.T) {
	queue := newTaskQueue(t)
	publishTask(t, queue, "poison")
	for delivery := 1; delivery <= common.TaskMaxDeliver; delivery++ {
		handle := pollForTask(t, queue, 10*time.Second)
		if handle == nil {
			t.Fatalf("delivery %d never arrived", delivery)
		}
		if got, want := handle.LastDelivery(), delivery == common.TaskMaxDeliver; got != want {
			t.Fatalf("delivery %d: LastDelivery() = %v, want %v", delivery, got, want)
		}
		if err := handle.Nack(); err != nil {
			t.Fatalf("nack delivery %d: %v", delivery, err)
		}
	}
	if handle := pollForTask(t, queue, 2*time.Second); handle != nil {
		t.Fatal("the broker delivered the task again after its last delivery")
	}
}

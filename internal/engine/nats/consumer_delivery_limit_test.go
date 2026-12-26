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
	"testing"
	"time"

	"ragflow/internal/common"
)

// A handle built from a delivered message reports the consumer's delivery
// limit together with the broker's delivery count, so the runner can settle a
// task exactly when the broker stops redelivering it.
func TestDeliveredHandleReportsRedeliveryBudget(t *testing.T) {
	queue := newTaskQueue(t)
	publishTask(t, queue, "budget-task")

	ctx, cancel := taskPullContext(t)
	defer cancel()
	handle, err := queue.PullMessage(ctx)
	if err != nil {
		t.Fatalf("PullMessage: %v", err)
	}
	counter, ok := handle.(interface {
		RedeliveryBudget() (uint64, uint64, bool)
	})
	if !ok {
		t.Fatalf("handle %T does not report a redelivery budget", handle)
	}
	delivered, limit, known := counter.RedeliveryBudget()
	if !known {
		t.Fatal("delivered handle reported an unknown budget")
	}
	if delivered != 1 {
		t.Fatalf("delivered = %d, want 1 for the first delivery", delivered)
	}
	if limit != uint64(common.TaskMaxDeliver) {
		t.Fatalf("limit = %d, want %d", limit, common.TaskMaxDeliver)
	}
}

// A handle whose consumer limit is unknown must say so instead of reporting a
// budget: the runner then leaves the task for redelivery rather than settling
// it on a guessed limit.
func TestUnknownDeliveryLimitReportsNoBudget(t *testing.T) {
	queue := newTaskQueue(t)
	publishTask(t, queue, "unknown-budget-task")

	ctx, cancel := taskPullContext(t)
	defer cancel()
	handle, err := queue.PullMessage(ctx)
	if err != nil {
		t.Fatalf("PullMessage: %v", err)
	}
	counter, ok := handle.(interface {
		RedeliveryBudget() (uint64, uint64, bool)
	})
	if !ok {
		t.Fatalf("handle %T does not report a redelivery budget", handle)
	}
	counter.(*NatsMessageHandle).maxDeliver = 0
	if _, _, known := counter.RedeliveryBudget(); known {
		t.Fatal("expected an unknown budget when the consumer limit is not confirmed")
	}
}

// A handle that carries a delivery limit asks the broker for a paced
// redelivery instead of the immediate one a bare Nak produces.
func TestNackWithDelayPacesRedelivery(t *testing.T) {
	queue := newTaskQueue(t)
	publishTask(t, queue, "paced-task")

	ctx, cancel := taskPullContext(t)
	defer cancel()
	handle, err := queue.PullMessage(ctx)
	if err != nil {
		t.Fatalf("PullMessage: %v", err)
	}
	nacker, ok := handle.(interface{ NackWithDelay(time.Duration) error })
	if !ok {
		t.Fatalf("handle %T does not support a delayed nack", handle)
	}
	if err := nacker.NackWithDelay(50 * time.Millisecond); err != nil {
		t.Fatalf("NackWithDelay: %v", err)
	}
}

// An out-of-band change to the consumer's limit must be visible to a handle
// that was built before the change, so the runner settles at the limit the
// broker actually enforces.
func TestLiveDeliveryLimitReadsCurrentConsumerConfig(t *testing.T) {
	queue := newTaskQueue(t)
	publishTask(t, queue, "live-limit-task")

	ctx, cancel := taskPullContext(t)
	defer cancel()
	handle, err := queue.PullMessage(ctx)
	if err != nil {
		t.Fatalf("PullMessage: %v", err)
	}
	refresher, ok := handle.(interface {
		LiveDeliveryLimit(context.Context) (uint64, bool)
	})
	if !ok {
		t.Fatalf("handle %T does not report a live delivery limit", handle)
	}

	spec := tierStreams[defaultTier()]
	consumer, err := queue.stream.Consumer(ctx, spec.consumerName)
	if err != nil {
		t.Fatalf("load consumer: %v", err)
	}
	cfg := consumer.CachedInfo().Config
	cfg.MaxDeliver = 32
	if _, err := queue.stream.CreateOrUpdateConsumer(ctx, cfg); err != nil {
		t.Fatalf("raise consumer limit: %v", err)
	}

	limit, known := refresher.LiveDeliveryLimit(ctx)
	if !known {
		t.Fatal("expected the live limit to be readable")
	}
	if limit != 32 {
		t.Fatalf("live limit = %d, want 32", limit)
	}
}

// A handle built outside a lane has no consumer to ask, so the live read
// reports nothing rather than inventing a limit.
func TestLiveDeliveryLimitUnknownWithoutLane(t *testing.T) {
	handle := &NatsMessageHandle{maxDeliver: common.TaskMaxDeliver}
	if _, known := handle.LiveDeliveryLimit(context.Background()); known {
		t.Fatal("expected no live limit for a handle without a lane")
	}
}

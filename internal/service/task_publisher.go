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

package service

import (
	"encoding/json"
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/engine"
)

type TaskPublisher interface {
	PublishTaskMessage(subject string, msg common.TaskMessage) error
}

type MessageQueueTaskPublisher struct {
	// mqEngine is the injected MQ engine. A nil value falls back to the
	// process-wide engine.GetMessageQueueEngine() for legacy callers that have
	// not migrated to injection. The memory module always injects, so its
	// publish path never reads the global.
	mqEngine engine.MessageQueue
}

func NewMessageQueueTaskPublisher() *MessageQueueTaskPublisher {
	return &MessageQueueTaskPublisher{}
}

// NewMessageQueueTaskPublisherWithEngine builds a publisher backed by the
// injected MQ engine. The memory module uses this so its publish path does not
// reach the process-wide engine.GetMessageQueueEngine() global.
func NewMessageQueueTaskPublisherWithEngine(mq engine.MessageQueue) *MessageQueueTaskPublisher {
	return &MessageQueueTaskPublisher{mqEngine: mq}
}

func (p *MessageQueueTaskPublisher) PublishTaskMessage(subject string, msg common.TaskMessage) error {
	// Prefer the injected engine; fall back to the process-wide global only for
	// legacy callers that construct the publisher without injection. The memory
	// module always injects, so its publish path never reads the global.
	msgQueueEngine := p.mqEngine
	if msgQueueEngine == nil {
		msgQueueEngine = engine.GetMessageQueueEngine()
	}
	if msgQueueEngine == nil {
		return fmt.Errorf("message queue engine is not initialized")
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return msgQueueEngine.PublishTask(subject, payload)
}

// SyncerTaskPublisher is the message-queue capability the syncer subscribes to.
type SyncerTaskPublisher interface {
	PublishSyncerTask(taskID string) error
}

// PublishSyncerTasks queues the sync tasks a binding change created. A task row
// alone only gets picked up at the next process start, so every path that
// creates one has to publish it here — without this a newly bound dataset waits
// for a restart before anything is scanned.
func PublishSyncerTasks(taskIDs []string) {
	if len(taskIDs) == 0 {
		return
	}
	publisher, ok := engine.GetMessageQueueEngine().(SyncerTaskPublisher)
	if !ok {
		common.Warn("syncer task publisher is not configured")
		return
	}
	for _, taskID := range taskIDs {
		if taskID == "" {
			continue
		}
		if err := publisher.PublishSyncerTask(taskID); err != nil {
			common.Warn("syncer task publish failed: " + taskID + ": " + err.Error())
		}
	}
}

// SyncerTaskWakeupPublisher publishes a syncer task message that JetStream will
// not deduplicate against an earlier publish of the same task ID.
type SyncerTaskWakeupPublisher interface {
	PublishSyncerTaskWakeup(taskID string) error
}

// WakeupSyncerTasks delivers an immediate, non-deduplicated wake-up for existing
// scheduled tasks. A manual scan reuses an existing SCHEDULED row; publishing it
// with WithMsgID(taskID) inside JetStream's deduplication window is silently
// dropped, leaving a task in retry backoff asleep until its timer fires. When
// the engine has no dedicated wakeup method, fall back to PublishSyncerTask.
func WakeupSyncerTasks(taskIDs []string) {
	if len(taskIDs) == 0 {
		return
	}
	mq := engine.GetMessageQueueEngine()
	wakeup, hasWakeup := mq.(SyncerTaskWakeupPublisher)
	publisher, hasPublish := mq.(SyncerTaskPublisher)
	if !hasWakeup && !hasPublish {
		common.Warn("syncer task publisher is not configured")
		return
	}
	for _, taskID := range taskIDs {
		if taskID == "" {
			continue
		}
		var err error
		if hasWakeup {
			err = wakeup.PublishSyncerTaskWakeup(taskID)
		} else {
			err = publisher.PublishSyncerTask(taskID)
		}
		if err != nil {
			common.Warn("syncer task wakeup failed: " + taskID + ": " + err.Error())
		}
	}
}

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

import "time"

// Tier identifies the ingestion lane an ingestion task is published to. The
// open-source build uses a single default lane; the enterprise build defines
// its own lane set in a build-tagged file so the OSS tree carries no other
// lane names.
type Tier string

const (
	// TierDefault is the single community/OSS ingestion lane. The enterprise
	// build introduces additional lanes and designates its own "primary" lane
	// in a build-tagged policy file.
	TierDefault Tier = "default"
)

const (
	// TaskSubject is the canonical community/OSS ingestion subject. The
	// open-source edition publishes here for its single default lane, and the
	// enterprise build reuses it for its lowest-priority lane so an OSS split
	// needs no rename and OSS and EE can share one NATS server.
	TaskSubject = "tasks.RAGFLOW"
)

// SubjectForTier maps a tier to its JetStream subject. The mapping is
// edition-specific: the community build resolves only the default lane, while
// the enterprise build resolves its full lane set. Both delegate to the
// build-tagged subjectForTier so the shared signature never hard-codes an
// edition's lane names, and an unknown tier is an error rather than a silent
// fallback to the default lane.
func SubjectForTier(tier Tier) (string, error) {
	return subjectForTier(tier)
}

// ParseIngestorTier validates and normalizes a user-supplied ingestor tier
// string (e.g. from --ingestor-tier or RAGFLOW_INGESTOR_TIER) into a Tier.
// The accepted values are edition-specific: the community build resolves only
// the default/low lane, while the enterprise build accepts its full
// high/medium/low set. Both delegate to the build-tagged parseIngestorTier so
// the shared signature never hard-codes an edition's tier names, and an unknown
// value is an error rather than a silent fallback to the default tier.
func ParseIngestorTier(s string) (Tier, error) {
	return parseIngestorTier(s)
}

const (
	// MaxManualPullMessages is the largest task batch the administrative queue
	// pull endpoint accepts.
	MaxManualPullMessages = 100
	// TaskMaxDeliver is how many times the broker delivers a task message
	// before it stops. The ingestor fails a task on its last delivery, so a
	// message that crashes the worker every time cannot leave its task
	// RUNNING forever.
	TaskMaxDeliver = 16
	// TaskAckWait is how long the broker waits for a worker's acknowledgement,
	// or for the heartbeat that renews it, before it treats the delivery as
	// lapsed and hands the message out again.
	TaskAckWait = 60 * time.Second

	TaskTypeIngestionTask = "ingestion_task"
	TaskTypeIngestionTest = "ingestion_test"
	// TaskTypeSyncer is the NATS wake-up message type for datasource sync_logs tasks.
	TaskTypeSyncer = "syncer"
	// TaskTypeMemory is the async memory-extraction task type. Memory tasks
	// share the tiered tasks.RAGFLOW.<tier> subjects and the Ingestor's
	// consumer + worker pool with ingestion tasks; handleAndExecute dispatches
	// them by TaskType. Their TaskMessage is only a wake-up; input lives in
	// memory_task.
	TaskTypeMemory = "memory"
)

// TaskMessage is a broker wake-up that identifies one durable task.
type TaskMessage struct {
	TaskID   string `json:"task_id" binding:"required"`
	TaskType string `json:"task_type" binding:"required"`
}

// TaskHandle controls settlement and heartbeat for a received task message.
type TaskHandle interface {
	GetMessage() TaskMessage
	// Subject returns the broker subject the message actually arrived on.
	// Routing identity belongs to the message, not to the consumer's config.
	Subject() string
	Ack() error
	Nack() error

	// InProgress resets the AckWait timer without acknowledging the message,
	// signalling the broker that the worker is still processing. Call
	// periodically during long tasks to avoid in-flight redelivery.
	InProgress() error

	// NumDelivered returns how many times the broker has delivered this
	// message, this delivery included (1 on the first), or 0 when unknown.
	NumDelivered() uint64

	// MaxDeliver returns the delivery limit of the consumer this message came
	// from, or 0 when there is none to read. It comes from that consumer
	// rather than from the configuration the broker was asked for: an update
	// the broker refuses leaves a consumer with a different limit, and a
	// worker that waited for a delivery the broker never makes would leave
	// its task RUNNING.
	MaxDeliver() uint64
}

// RawMessage is a broker message carrying opaque bytes (used by the dataset-level
// compile consumer, which publishes arbitrary JSON payloads rather than the
// TaskMessage shape). The NATS engine returns RawMessage from FetchKnowledgeCompileMessages.
type RawMessage interface {
	Data() []byte
	Ack() error
	Nak() error
}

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

package entity

import "time"

// MemoryConsolidationStatus is the durable state of one memory's observation
// consolidation pass.
//
// Extraction stores one row per statement; consolidation folds those rows into
// observations. The two are separate passes because consolidation reads every
// stored row of a memory, not just the conversation just extracted, and its
// input grows with the memory rather than with one message.
type MemoryConsolidationStatus string

const (
	// MemoryConsolidationIdle means every stored row has been considered.
	MemoryConsolidationIdle MemoryConsolidationStatus = "idle"
	// MemoryConsolidationPending means new rows await a consolidation pass.
	MemoryConsolidationPending MemoryConsolidationStatus = "pending"
	// MemoryConsolidationRunning means a worker holds the pass.
	MemoryConsolidationRunning MemoryConsolidationStatus = "running"
	// MemoryConsolidationFailed means the last pass failed and will be retried
	// by the durable memory task, not by this row.
	MemoryConsolidationFailed MemoryConsolidationStatus = "failed"
	// MemoryConsolidationWaiting is awakened by the last extraction, or
	// recovered by the scanner if an earlier worker missed the handoff.
	MemoryConsolidationWaiting MemoryConsolidationStatus = "waiting"
	// MemoryConsolidationExhausted requires new input or a manual retry.
	MemoryConsolidationExhausted MemoryConsolidationStatus = "exhausted"
)

// MemoryConsolidation records outstanding work and the last pass outcome.
// The durable task owns execution leases, retry times and attempt counts.
type MemoryConsolidation struct {
	MemoryID string                    `gorm:"column:memory_id;primaryKey;size:32" json:"memory_id"`
	Status   MemoryConsolidationStatus `gorm:"column:status;size:16;not null;default:'idle';index" json:"status"`
	// OwnerTaskID identifies the consolidation task across retries. In
	// waiting it identifies the extraction that most recently added facts.
	OwnerTaskID    string     `gorm:"column:owner_task_id;size:32;not null;default:''" json:"owner_task_id"`
	ConsolidatedAt *time.Time `gorm:"column:consolidated_at;default:null" json:"consolidated_at,omitempty"`
	AttemptCount   int        `gorm:"column:attempt_count;not null;default:0" json:"attempt_count"`
	LastError      string     `gorm:"column:last_error;type:text;not null" json:"last_error"`
	BaseModel
}

// TableName returns the consolidation state table name.
func (MemoryConsolidation) TableName() string { return "memory_consolidation" }

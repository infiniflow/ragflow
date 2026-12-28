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

// MemoryCaptureOperation is the durable idempotency reservation for one hook
// capture batch. It deliberately stores no original text: the Raw document is
// the source of truth and operation rows only coordinate retries.
type MemoryCaptureOperation struct {
	ID          string     `gorm:"column:id;primaryKey;size:64" json:"id"`
	MemoryID    string     `gorm:"column:memory_id;size:32;not null;index" json:"memory_id"`
	PayloadHash string     `gorm:"column:payload_hash;size:64;not null" json:"payload_hash"`
	RawID       int64      `gorm:"column:raw_id;not null" json:"raw_id"`
	State       string     `gorm:"column:state;size:16;not null;index:idx_memory_capture_due,priority:1" json:"state"`
	NextCheckAt *time.Time `gorm:"column:next_check_at;index:idx_memory_capture_due,priority:2" json:"next_check_at,omitempty"`
	BaseModel
}

func (MemoryCaptureOperation) TableName() string { return "memory_capture_operation" }

// MemoryRawSource is the authoritative visibility and version of a captured
// Raw row. Every extraction task pins the version it was created for; a
// withdrawn or superseded source fails closed instead of resurrecting content.
type MemoryRawSource struct {
	ID                string     `gorm:"column:id;primaryKey;size:64" json:"id"`
	MemoryID          string     `gorm:"column:memory_id;size:32;not null;index" json:"memory_id"`
	RawID             int64      `gorm:"column:raw_id;not null" json:"raw_id"`
	Version           int64      `gorm:"column:version;not null" json:"version"`
	Visible           bool       `gorm:"column:visible;not null" json:"visible"`
	Forgotten         bool       `gorm:"column:forgotten;not null" json:"forgotten"`
	VectorReady       bool       `gorm:"column:vector_ready;not null" json:"vector_ready"`
	NextVectorRetryAt *time.Time `gorm:"column:next_vector_retry_at" json:"next_vector_retry_at,omitempty"`
	BaseModel
}

func (MemoryRawSource) TableName() string { return "memory_raw_source" }

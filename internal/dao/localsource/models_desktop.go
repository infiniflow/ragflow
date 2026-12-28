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

//go:build desktop

// Package localsource stores the desktop-only local folder source's durable
// sync journal, skip ledger and per-source metadata. Its tables live in the
// desktop SQLite database and are created with explicit CREATE TABLE IF NOT
// EXISTS DDL in EnsureSchema (not via AutoMigrate and not via versioned
// migrations), so the server baseline and migration version are untouched.
// Nothing in this package exists in the server build.
package localsource

import "time"

// Journal states for one document's in-flight replacement. A row moves to
// `clean` only after the document's post-write acknowledgement has committed.
const (
	StateClean        = "clean"
	StateReplaceStart = "replace_start"
	StateBound        = "bound"
)

// FileState is one document's latest replacement journal entry.
type FileState struct {
	DocID       string    `gorm:"column:doc_id;primaryKey;size:64" json:"doc_id"`
	ConnectorID string    `gorm:"column:connector_id;size:64;index" json:"connector_id"`
	SourceID    string    `gorm:"column:source_id;size:512" json:"source_id"`
	Rel         string    `gorm:"column:rel;size:1024;index" json:"rel"`
	ContentHash string    `gorm:"column:content_hash;size:128" json:"content_hash"`
	State       string    `gorm:"column:state;size:32;index" json:"state"`
	UpdatedAt   time.Time `gorm:"column:updated_at" json:"updated_at"`
}

func (FileState) TableName() string { return "desktop_local_source_files" }

// SkipEntry records why one file was skipped and the file revision that skip
// applied to, so an unchanged skipped file is neither re-processed nor logged
// repeatedly on every scan.
type SkipEntry struct {
	ID          string    `gorm:"column:id;primaryKey;size:64" json:"-"`
	ConnectorID string    `gorm:"column:connector_id;size:64;uniqueIndex:idx_local_skip_conn_rel" json:"connector_id"`
	Rel         string    `gorm:"column:rel;size:1024;uniqueIndex:idx_local_skip_conn_rel" json:"rel"`
	ReasonCode  string    `gorm:"column:reason_code;size:32;index" json:"reason_code"`
	Reason      string    `gorm:"column:reason;size:1024" json:"reason"`
	Revision    string    `gorm:"column:revision;size:128" json:"-"`
	Size        int64     `gorm:"column:size" json:"size"`
	UpdatedAt   time.Time `gorm:"column:updated_at" json:"-"`
}

func (SkipEntry) TableName() string { return "desktop_local_source_skips" }

// Meta is a small per-source key/value table (currently the pinned embedding
// model identity).
type Meta struct {
	Key       string    `gorm:"column:key;primaryKey;size:191" json:"key"`
	Value     string    `gorm:"column:value;size:512" json:"value"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"-"`
}

func (Meta) TableName() string { return "desktop_local_source_meta" }

// Reason codes used in SkipEntry and preview summaries.
const (
	ReasonUnsupported      = "unsupported"
	ReasonOversized        = "oversized"
	ReasonBinary           = "binary"
	ReasonVideo            = "video"
	ReasonCloudPlaceholder = "cloud_placeholder"
)

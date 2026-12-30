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

import (
	"database/sql/driver"
	"encoding/json"
	"time"

	"ragflow/internal/common"
)

// Connector connector model
type Connector struct {
	ID             string          `gorm:"column:id;primaryKey;size:32" json:"id"`
	UserID         string          `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID       string          `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	Name           string          `gorm:"column:name;size:128;not null" json:"name"`
	Source         string          `gorm:"column:source;size:128;not null;index" json:"source"`
	InputType      string          `gorm:"column:input_type;size:128;not null;index" json:"input_type"`
	ConfigRevision int64           `gorm:"column:config_revision;not null;default:0" json:"config_revision"`
	Config         ConnectorConfig `gorm:"column:config;type:longtext;not null" json:"config"`
	RefreshFreq    int64           `gorm:"column:refresh_freq;default:0" json:"refresh_freq"`
	PruneFreq      int64           `gorm:"column:prune_freq;default:0" json:"prune_freq"`
	TimeoutSecs    int64           `gorm:"column:timeout_secs;default:3600" json:"timeout_secs"`
	IndexingStart  *time.Time      `gorm:"column:indexing_start;index" json:"indexing_start,omitempty"`
	Status         string          `gorm:"column:status;size:16;not null;default:schedule;index" json:"status"`
	// RootIdentity is the identity of the volume a filesystem source lives on
	// (fsid on unix). It detects "the same path now points at a different
	// disk", which must not silently re-point an existing index. Empty for
	// every other source.
	RootIdentity string `gorm:"column:root_identity;size:512;not null;default:''" json:"root_identity,omitempty"`
	// SourceState is the last observed availability of the source's bytes:
	// empty (unknown/ok), "unreachable" (root missing or unreadable) or
	// "replaced" (a different volume is mounted at the same path). It is
	// informational: scans keep failing loudly instead of deleting rows.
	SourceState string `gorm:"column:source_state;size:16;not null;default:''" json:"source_state,omitempty"`
	BaseModel
}

// TableName specify table name
func (Connector) TableName() string {
	return "connector"
}

// ConnectorConfig is the connector config column. Writes encrypt config["credentials"] when
// RAGFLOW_CONNECTOR_KEY is set. Reads keep it encrypted, so access checks and deletes work
// without the key; callers that need the credentials call common.DecryptConnectorCredentials.
type ConnectorConfig map[string]interface{}

// Value implements driver.Valuer interface
func (c ConnectorConfig) Value() (driver.Value, error) {
	if c == nil {
		return nil, nil
	}
	config, err := common.EncryptConnectorCredentials(c)
	if err != nil {
		return nil, err
	}
	return json.Marshal(config)
}

// Scan implements sql.Scanner interface
func (c *ConnectorConfig) Scan(value interface{}) error {
	if value == nil {
		*c = nil
		return nil
	}
	b, ok := value.([]byte)
	if !ok {
		return json.Unmarshal([]byte(value.(string)), c)
	}
	return json.Unmarshal(b, c)
}

func (c *ConnectorConfig) GormDataType() string {
	return "longtext"
}

// MarshalJSON formats connector timestamps to match the Python API contract.
func (c Connector) MarshalJSON() ([]byte, error) {
	type connectorJSON struct {
		ID                string  `json:"id"`
		TenantID          string  `json:"tenant_id"`
		Name              string  `json:"name"`
		Source            string  `json:"source"`
		InputType         string  `json:"input_type"`
		ConfigRevision    int64   `json:"config_revision"`
		Config            JSONMap `json:"config"`
		RefreshFreq       int64   `json:"refresh_freq"`
		PruneFreq         int64   `json:"prune_freq"`
		TimeoutSecs       int64   `json:"timeout_secs"`
		IndexingStart     *string `json:"indexing_start"`
		IndexingStartTime *int64  `json:"indexing_start_time,omitempty"`
		Status            string  `json:"status"`
		CreateTime        *int64  `json:"create_time,omitempty"`
		CreateDate        *string `json:"create_date,omitempty"`
		UpdateTime        *int64  `json:"update_time,omitempty"`
		UpdateDate        *string `json:"update_date,omitempty"`
	}

	return json.Marshal(connectorJSON{
		ID:                c.ID,
		TenantID:          c.TenantID,
		Name:              c.Name,
		Source:            c.Source,
		InputType:         c.InputType,
		ConfigRevision:    c.ConfigRevision,
		Config:            JSONMap(c.Config),
		RefreshFreq:       c.RefreshFreq,
		PruneFreq:         c.PruneFreq,
		TimeoutSecs:       c.TimeoutSecs,
		IndexingStart:     formatConnectorTime(c.IndexingStart),
		IndexingStartTime: timeMillisPtr(c.IndexingStart),
		Status:            c.Status,
		CreateTime:        c.CreateTime,
		CreateDate:        formatConnectorTime(c.CreateDate),
		UpdateTime:        c.UpdateTime,
		UpdateDate:        formatConnectorTime(c.UpdateDate),
	})
}

func formatConnectorTime(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.Format(time.RFC3339)
	return &formatted
}

// Import modes a connector binding can choose.
const (
	// ImportModeCopy stores a copy of every source document in object storage.
	// It is the default so existing bindings keep today's behaviour.
	ImportModeCopy = "copy"
	// ImportModeReference keeps the bytes at the source and indexes them in
	// place. Only sources that can be read back at parse time support it.
	ImportModeReference = "reference"
)

// Connector2Kb connector to knowledge base mapping model
type Connector2Kb struct {
	ID          string `gorm:"column:id;primaryKey;size:32" json:"id"`
	ConnectorID string `gorm:"column:connector_id;size:32;not null;index" json:"connector_id"`
	KbID        string `gorm:"column:kb_id;size:32;not null;index" json:"kb_id"`
	AutoParse   string `gorm:"column:auto_parse;size:1;not null;default:1" json:"auto_parse"`
	// ImportMode decides what a bound dataset does with the source bytes:
	// ImportModeCopy stores a copy (today's behaviour, and the default so every
	// existing row keeps it), ImportModeReference keeps the bytes at the source
	// and indexes them in place.
	ImportMode string `gorm:"column:import_mode;size:16;not null;default:copy" json:"import_mode,omitempty"`
	BaseModel
}

// TableName specify table name
func (Connector2Kb) TableName() string {
	return "connector2kb"
}

// SyncLogs sync logs model
type SyncLogs struct {
	// Identity is captured at creation so history survives resource deletion.
	ConnectorName        *string `gorm:"column:connector_name;size:128" json:"-"`
	DatasetName          *string `gorm:"column:dataset_name;size:128" json:"-"`
	OwnerUserID          *string `gorm:"column:owner_user_id;size:32" json:"-"`
	OwnerNickname        *string `gorm:"column:owner_nickname;size:100" json:"-"`
	OwnerEmail           *string `gorm:"column:owner_email;size:255" json:"-"`
	ID                   string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	ConnectorID          string  `gorm:"column:connector_id;size:32;index" json:"connector_id"`
	TaskType             string  `gorm:"column:task_type;size:32;not null;default:sync;index" json:"task_type"`
	Status               string  `gorm:"column:status;size:128;not null;index" json:"status"`
	FromBeginning        *string `gorm:"column:from_beginning;size:1" json:"from_beginning,omitempty"`
	NewDocsIndexed       int64   `gorm:"column:new_docs_indexed;default:0" json:"new_docs_indexed"`
	TotalDocsIndexed     int64   `gorm:"column:total_docs_indexed;default:0" json:"total_docs_indexed"`
	DocsRemovedFromIndex int64   `gorm:"column:docs_removed_from_index;default:0" json:"docs_removed_from_index"`
	ErrorMsg             string  `gorm:"column:error_msg;type:longtext;not null" json:"error_msg"`
	ErrorCount           int64   `gorm:"column:error_count;default:0" json:"error_count"`
	// ErrorClass identifies the retry class of the most recent failure; it is
	// empty before the task's first failure.
	ErrorClass string `gorm:"column:error_class;size:32;default:''" json:"error_class"`
	// RetryCount is the number of consecutive failures for ErrorClass. It
	// resets to 1 whenever the failure class changes so one class's retries
	// never consume another class's budget. ErrorCount keeps the total
	// failure count for diagnostics.
	RetryCount int64 `gorm:"column:retry_count;default:0" json:"retry_count"`
	// PollScope identifies the selection covered by the polling boundary.
	PollScope string `gorm:"column:poll_scope;size:64" json:"-"`
	// FetchRetrySet is the JSON list of documents the run failed to fetch. It
	// rides on the next scheduled task so the advance of the completion
	// watermark and the retry obligation commit in one transaction, and it is
	// also recorded on the completing row so a replacement task created by a
	// reschedule can restore it. TEXT has no DDL default (MySQL 8 rejects a
	// literal default on TEXT, Error 1101); the writer always sets it.
	FetchRetrySet      string        `gorm:"column:fetch_retry_set;type:longtext;not null" json:"-"`
	FullExceptionTrace *string       `gorm:"column:full_exception_trace;type:longtext" json:"full_exception_trace,omitempty"`
	TimeStarted        *time.Time    `gorm:"column:time_started;index" json:"time_started,omitempty"`
	PollRangeStart     *FlexibleTime `gorm:"column:poll_range_start;type:varchar(255);index" json:"poll_range_start,omitempty"`
	PollRangeEnd       *FlexibleTime `gorm:"column:poll_range_end;type:varchar(255);index" json:"poll_range_end,omitempty"`
	KbID               string        `gorm:"column:kb_id;size:32;not null;index" json:"kb_id"`
	BaseModel
}

// TableName specify table name
func (SyncLogs) TableName() string {
	return "sync_logs"
}

// ConnectorSyncLog is the API projection used by the connector logs endpoint.
type ConnectorSyncLog struct {
	ID                   string     `gorm:"column:id" json:"id"`
	ConnectorID          string     `gorm:"column:connector_id" json:"connector_id"`
	TaskType             string     `gorm:"column:task_type" json:"task_type"`
	KbID                 string     `gorm:"column:kb_id" json:"kb_id"`
	UpdateDate           *time.Time `gorm:"column:update_date" json:"update_date,omitempty"`
	UpdateTime           *int64     `gorm:"column:update_time" json:"update_time,omitempty"`
	NewDocsIndexed       int64      `gorm:"column:new_docs_indexed" json:"new_docs_indexed"`
	TotalDocsIndexed     int64      `gorm:"column:total_docs_indexed" json:"total_docs_indexed"`
	DocsRemovedFromIndex int64      `gorm:"column:docs_removed_from_index" json:"docs_removed_from_index"`
	ErrorMsg             string     `gorm:"column:error_msg" json:"error_msg"`
	ErrorCount           int64      `gorm:"column:error_count" json:"error_count"`
	TimeStarted          *time.Time `gorm:"column:time_started" json:"time_started,omitempty"`
	RefreshFreq          int64      `gorm:"column:refresh_freq" json:"refresh_freq"`
	PruneFreq            int64      `gorm:"column:prune_freq" json:"prune_freq"`
	KbName               string     `gorm:"column:kb_name" json:"kb_name"`
	Status               string     `gorm:"column:status" json:"status"`
}

// MarshalJSON formats datetime fields to match the Python API encoder.
func (c ConnectorSyncLog) MarshalJSON() ([]byte, error) {
	type connectorSyncLogJSON struct {
		ID                   string  `json:"id"`
		ConnectorID          string  `json:"connector_id"`
		TaskType             string  `json:"task_type"`
		KbID                 string  `json:"kb_id"`
		UpdateDate           *string `json:"update_date,omitempty"`
		UpdateTime           *int64  `json:"update_time,omitempty"`
		NewDocsIndexed       int64   `json:"new_docs_indexed"`
		TotalDocsIndexed     int64   `json:"total_docs_indexed"`
		DocsRemovedFromIndex int64   `json:"docs_removed_from_index"`
		ErrorMsg             string  `json:"error_msg"`
		ErrorCount           int64   `json:"error_count"`
		TimeStarted          *int64  `json:"time_started,omitempty"`
		RefreshFreq          int64   `json:"refresh_freq"`
		PruneFreq            int64   `json:"prune_freq"`
		KbName               string  `json:"kb_name"`
		Status               string  `json:"status"`
	}

	return json.Marshal(connectorSyncLogJSON{
		ID:                   c.ID,
		ConnectorID:          c.ConnectorID,
		TaskType:             c.TaskType,
		KbID:                 c.KbID,
		UpdateDate:           formatConnectorLogTime(c.UpdateDate),
		UpdateTime:           c.UpdateTime,
		NewDocsIndexed:       c.NewDocsIndexed,
		TotalDocsIndexed:     c.TotalDocsIndexed,
		DocsRemovedFromIndex: c.DocsRemovedFromIndex,
		ErrorMsg:             c.ErrorMsg,
		ErrorCount:           c.ErrorCount,
		TimeStarted:          timeMillisPtr(c.TimeStarted),
		RefreshFreq:          c.RefreshFreq,
		PruneFreq:            c.PruneFreq,
		KbName:               c.KbName,
		Status:               c.Status,
	})
}

func formatConnectorLogTime(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.Format(time.RFC3339)
	return &formatted
}

func timeMillisPtr(value *time.Time) *int64 {
	if value == nil {
		return nil
	}
	ms := value.UnixMilli()
	return &ms
}

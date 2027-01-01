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

package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrSyncResumeInvalid reports that a saved sync resume anchor no longer exists
// in the current source listing. The runner treats this as invalid progress and
// restarts the current task window instead of silently guessing a new offset.
var ErrSyncResumeInvalid = errors.New("sync resume checkpoint is no longer valid")

// ErrDocumentSkipped marks a per-document fetch failure the runner must not
// treat as a task failure, so one unreadable file cannot block the whole task.
// A source that can seed retries (WebDAV) lets the completion watermark advance
// and carries the failed documents forward in a bounded retry set, which the
// next task's listing selects again; the set is dropped after a few consecutive
// failures so one permanently denied path stops costing a request per poll. A
// source without retry seeding instead holds the watermark behind the document,
// so the next listing window selects it again.
var ErrDocumentSkipped = errors.New("document fetch skipped")

// ErrDocumentIneligible marks a document a source can never deliver as it
// currently stands: a zero-byte body, or a body above the hard download cap.
// Retrying it changes nothing until the file itself changes, and a change
// brings a new modified time, so the normal listing window picks it up again.
// The runner therefore counts it as skipped without holding the watermark
// behind it, which would otherwise keep every later file in every poll.
var ErrDocumentIneligible = errors.New("document permanently ineligible")

// RetrySource is one document the previous run could not fetch. The runner
// carries it on the next task row so the connector can select the document
// again even when its modified time has left the listing window.
type RetrySource struct {
	SourceID    string
	UpdatedAt   time.Time
	SizeBytes   int64
	Fingerprint string
	// Failures is the number of consecutive runs that failed to fetch the
	// document, including the run that produced this entry.
	Failures int
}

// RetrySeedCapable marks a connector whose sync session re-selects
// SyncRequest.RetrySources regardless of the window. Only such a connector may
// let the completion watermark advance past a failed fetch: for the others the
// runner keeps holding the watermark behind the failure, because nothing else
// would select the document again.
type RetrySeedCapable interface {
	SeedsRetries() bool
}

// SourceDocument is the normalized document emitted by datasource connectors.
type SourceDocument struct {
	SourceID           string
	SemanticIdentifier string
	// DisplayName preserves a source's path in metadata; storage keys use a sanitized filename.
	DisplayName string
	Extension   string
	Blob        []byte
	// Locator is the source-native path of a document whose bytes stay at the
	// source. It is empty for sources that always hand over bytes, and for a
	// reference import it is what the document stores instead of an object key.
	Locator     string
	FetchRef    *FetchReference
	UpdatedAt   time.Time
	SizeBytes   int64
	Metadata    map[string]any
	Fingerprint string
}

// FetchReference describes a lazy document fetch.
type FetchReference struct {
	Key      string
	SizeHint int64
}

// BatchBound optionally bounds how many batches of one sync session may be in
// flight at once. SyncRunner drains a completed batch before submitting the
// next one once a session reports a bound, so one source cannot fill the shared
// worker pool and queue while its own downloads are throttled.
type BatchBound interface {
	MaxOutstandingBatches() int
}

// SyncCheckpoint is a connector-owned resume point.
type SyncCheckpoint struct {
	Cursor    string     `json:"cursor,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	SourceID  string     `json:"source_id,omitempty"`
}

// SyncCheckpointState is the running checkpoint for one sync task.
type SyncCheckpointState struct {
	Version        int             `json:"version"`
	TaskID         string          `json:"task_id"`
	ConnectorID    string          `json:"connector_id"`
	ConfigRevision int64           `json:"config_revision"`
	KBID           string          `json:"kb_id"`
	WindowStart    *time.Time      `json:"window_start,omitempty"`
	WindowEnd      time.Time       `json:"window_end"`
	NextCommitSeq  int64           `json:"next_commit_seq"`
	Checkpoint     *SyncCheckpoint `json:"checkpoint,omitempty"`
	RestartCount   int             `json:"restart_count,omitempty"`
	Added          int64           `json:"added,omitempty"`
	Updated        int64           `json:"updated,omitempty"`
	Skipped        int64           `json:"skipped,omitempty"`
	ErrorCount     int64           `json:"error_count,omitempty"`
	ErrorMsg       string          `json:"error_msg,omitempty"`
}

// SyncRequest describes one fixed sync window.
type SyncRequest struct {
	TaskID       string
	ConnectorID  string
	KBID         string
	SourceType   string
	Fingerprints map[string]string
	PollScope    string

	FromBeginning bool
	WindowStart   *time.Time
	WindowEnd     time.Time
	Resume        *SyncCheckpoint
	// ImportMode is the binding's mode. A reference binding asks the source to
	// emit a locator and skip the per-document fetch entirely.
	ImportMode string
	// RetrySources lists documents an earlier run failed to fetch. A connector
	// that implements RetrySeedCapable selects them even when they fall
	// outside the window.
	RetrySources []RetrySource
}

// SyncBatch contains one serially processed batch.
type SyncBatch struct {
	Documents  []SourceDocument
	Checkpoint *SyncCheckpoint
}

// PruneRequest describes one complete prune snapshot request.
type PruneRequest struct {
	TaskID      string
	ConnectorID string
	KBID        string
}

// SlimDocument is the minimal prune snapshot row.
type SlimDocument struct {
	SourceID string
}

// PruneBatch contains one slim snapshot batch.
type PruneBatch struct {
	Documents []SlimDocument
}

// rdbmsQuery is one base SQL query plus the identity used by resume cursors:
// the table name in per-table mode, or "" for a single custom query.
type rdbmsQuery struct {
	name string
	sql  string
}

// rdbmsSyncQuery is one prepared sync query with its resume metadata.
type rdbmsSyncQuery struct {
	name     string
	sql      string
	ordered  bool
	fallback string
	// build makes sql and fallback when the sync opens this query. It is set
	// when the query text depends on a lookup in the source database.
	build func(ctx context.Context, db rdbmsSessionDB) (sql, fallback string, err error)
}

// rdbmsResumeCursor identifies where a MySQL/PostgreSQL sync left off: the
// query that produced the last committed batch, the ordering key the stream
// was sorted by (a single column, or "timestamp,id" for incremental windows),
// and the SourceID of the last emitted row (the resume anchor). It is stored
// JSON-encoded in SyncCheckpoint.Cursor so arbitrary table names and source
// ids survive the round trip.
type rdbmsResumeCursor struct {
	Query    string `json:"q"`
	Order    string `json:"o"`
	SourceID string `json:"s"`
}

// encodeRDBMSCursor serializes a resume cursor for SyncCheckpoint.Cursor.
func encodeRDBMSCursor(query, order, sourceID string) string {
	raw, _ := json.Marshal(rdbmsResumeCursor{Query: query, Order: order, SourceID: sourceID})
	return string(raw)
}

// parseRDBMSCursor decodes a resume cursor. A missing or malformed cursor is
// treated as invalid progress so the runner restarts the task window instead
// of guessing an offset.
func parseRDBMSCursor(cursor string) (rdbmsResumeCursor, error) {
	var c rdbmsResumeCursor
	if cursor == "" {
		return c, fmt.Errorf("rdbms sync checkpoint has no cursor: %w", ErrSyncResumeInvalid)
	}
	if err := json.Unmarshal([]byte(cursor), &c); err != nil {
		return c, fmt.Errorf("rdbms sync checkpoint cursor is malformed: %w", ErrSyncResumeInvalid)
	}
	if c.SourceID == "" {
		return c, fmt.Errorf("rdbms sync checkpoint has no source anchor: %w", ErrSyncResumeInvalid)
	}
	return c, nil
}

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
	"context"
	"errors"
	syncerconnector "ragflow/internal/syncer/connector"
	"time"
)

const (
	// DocumentActionAdded means a document was newly inserted.
	DocumentActionAdded = "added"
	// DocumentActionUpdated means a document was changed.
	DocumentActionUpdated = "updated"
	// DocumentActionSkipped means a document was left untouched: its
	// fingerprint matched, or its fetch failed for that document only.
	DocumentActionSkipped = "skipped"
)

// ErrUnsupportedDocumentType reports a source file whose type RAGFlow cannot
// parse. It describes the file, not the sync: the source is skipped and the rest
// of the tree is still indexed. Failing the task instead would leave the dataset
// half-built and stop it from ever picking up later changes, because every retry
// stops at the same file.
var ErrUnsupportedDocumentType = errors.New("unsupported document type")

// ErrSourceDocumentTooLarge reports a reference document the filesystem
// source's max_document_bytes limit refuses at admission. Like an unsupported
// type it describes one file, not the sync: the file is skipped and the rest of
// the tree still indexes. Files that grow past the limit after the scan are
// still rejected by the read path.
var ErrSourceDocumentTooLarge = errors.New("source document exceeds the size limit")

// ErrInvalidDocumentParser reports a document whose stored built-in parser_id
// is not recognized by the built-in ingestion registry. Like an unsupported
// type it describes one document, not the sync: the runner skips it so
// checkpoint progress is not blocked, while the document stays unacknowledged
// until its parser selection is repaired.
var ErrInvalidDocumentParser = errors.New("invalid document parser")

// DocumentUpsertInput describes one normalized source document write.
type DocumentUpsertInput struct {
	TaskContext    SyncTaskContext
	SourceType     string
	DocumentID     string
	LegacyID       string
	NewID          string
	SourceDocument syncerconnector.SourceDocument
	AutoParse      bool
	IdentityPolicy SyncIdentityPolicy
	// ImportMode decides whether the sink stores a copy or an address. It is
	// copied from the connector binding; an empty value means "copy", which is
	// what every binding created before zero-copy sources holds.
	ImportMode string
}

// DocumentUpsertResult describes one sink write result.
type DocumentUpsertResult struct {
	DocID  string
	Action string
	// FetchSkipped marks a result produced by a fetch that failed with the
	// connector's ErrDocumentSkipped: the runner keeps the watermark behind
	// the failed document so a later sync lists it again instead of dropping
	// it once its modified time leaves the listing window.
	FetchSkipped bool
}

// DocumentSink stores one normalized source document.
type DocumentSink interface {
	// Upsert stores one normalized source document.
	Upsert(ctx context.Context, input DocumentUpsertInput) (DocumentUpsertResult, error)
}

// RetryableError marks a failure as safe to retry.
type RetryableError struct {
	Err        error
	After      time.Duration
	Temporary  bool
	StatusCode int
}

// Error returns the wrapped error message.
func (e *RetryableError) Error() string {
	if e == nil || e.Err == nil {
		return "retryable sync error"
	}
	return e.Err.Error()
}

// Unwrap returns the wrapped error.
func (e *RetryableError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// IsRetryable reports whether an error should be retried.
func IsRetryable(err error) bool {
	if _, ok := errors.AsType[*RetryableError](err); ok {
		return true
	}
	return false
}

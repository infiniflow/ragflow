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

//go:build integration

package connector

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestTaskadeConnectorLiveAPI runs validation, a full sync, a resume, and a
// prune snapshot against a real Taskade account. It needs TASKADE_API_TOKEN.
// TASKADE_WORKSPACE_IDS and TASKADE_INCLUDE_NOTES are optional, and
// TASKADE_REQUEST_INTERVAL (a Go duration) slows the requests further.
func TestTaskadeConnectorLiveAPI(t *testing.T) {
	token := os.Getenv("TASKADE_API_TOKEN")
	if token == "" {
		t.Skip("TASKADE_API_TOKEN is not set")
	}
	config := map[string]any{
		"credentials":   map[string]any{"taskade_api_token": token},
		"workspace_ids": os.Getenv("TASKADE_WORKSPACE_IDS"),
		"include_notes": os.Getenv("TASKADE_INCLUDE_NOTES"),
		"batch_size":    5,
	}
	conn, err := NewTaskadeConnector(config)
	if err != nil {
		t.Fatalf("NewTaskadeConnector: %v", err)
	}
	if interval, err := time.ParseDuration(os.Getenv("TASKADE_REQUEST_INTERVAL")); err == nil && interval > conn.minInterval {
		conn.minInterval = interval
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()

	// Validate runs the test-connection probe without its 7 second limit, so a
	// shared IP address that is near the rate limit does not fail the run.
	if err := conn.Validate(ctx); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	session, err := conn.OpenSync(ctx, SyncRequest{FromBeginning: true, WindowEnd: time.Now().UTC()})
	if err != nil {
		t.Fatalf("OpenSync: %v", err)
	}
	defer session.Close()
	first, err := session.NextBatch(ctx)
	if err != nil {
		t.Fatalf("first NextBatch: %v", err)
	}
	docs := append(slices.Clone(first.Documents), drainTaskadeSync(t, ctx, session)...)
	synced := map[string]struct{}{}
	for _, doc := range docs {
		if _, dup := synced[doc.SourceID]; dup {
			t.Fatalf("source ID %s emitted twice", doc.SourceID)
		}
		synced[doc.SourceID] = struct{}{}
		if !strings.HasPrefix(string(doc.Blob), "# ") || doc.Fingerprint == "" || doc.Metadata["url"] == "" {
			t.Fatalf("incomplete document %s: blob=%d fingerprint=%q", doc.SourceID, len(doc.Blob), doc.Fingerprint)
		}
	}
	t.Logf("full sync: %d documents", len(docs))

	if len(docs) > len(first.Documents) {
		resumed, err := conn.OpenSync(ctx, SyncRequest{FromBeginning: true, WindowEnd: time.Now().UTC(), Resume: first.Checkpoint})
		if err != nil {
			t.Fatalf("OpenSync with resume: %v", err)
		}
		defer resumed.Close()
		var resumedIDs []string
		for _, doc := range drainTaskadeSync(t, ctx, resumed) {
			resumedIDs = append(resumedIDs, doc.SourceID)
		}
		if anchor := first.Checkpoint.SourceID; slices.Contains(resumedIDs, anchor) {
			t.Fatalf("resume re-emitted the committed anchor %s", anchor)
		}
		for _, doc := range docs[len(first.Documents):] {
			if !slices.Contains(resumedIDs, doc.SourceID) {
				t.Fatalf("resume missed uncommitted document %s", doc.SourceID)
			}
		}
	}

	prune, err := conn.OpenPrune(ctx, PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune: %v", err)
	}
	defer prune.Close()
	var retained []string
	for {
		batch, err := prune.NextBatch(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("prune NextBatch: %v", err)
		}
		for _, doc := range batch.Documents {
			retained = append(retained, doc.SourceID)
		}
	}
	for sourceID := range synced {
		if !slices.Contains(retained, sourceID) {
			t.Fatalf("prune snapshot is missing synced document %s", sourceID)
		}
	}
	t.Logf("prune snapshot: %d documents", len(retained))
}

func drainTaskadeSync(t *testing.T, ctx context.Context, session SyncSession) []SourceDocument {
	t.Helper()
	var docs []SourceDocument
	for {
		batch, err := session.NextBatch(ctx)
		if errors.Is(err, io.EOF) {
			return docs
		}
		if err != nil {
			t.Fatalf("NextBatch: %v", err)
		}
		docs = append(docs, batch.Documents...)
	}
}

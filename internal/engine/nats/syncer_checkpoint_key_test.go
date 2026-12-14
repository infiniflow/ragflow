//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package nats

import (
	"context"
	"strings"
	"testing"
	"time"

	syncerconnector "ragflow/internal/syncer/connector"
)

func TestValidateSyncCheckpointKeyAcceptsStoreKeys(t *testing.T) {
	for _, key := range []string{"task.task-1", "task.deferred.conn-1.kb-1", "task.a_b-c9"} {
		if err := validateSyncCheckpointKey(key); err != nil {
			t.Fatalf("validateSyncCheckpointKey(%q) = %v, want nil", key, err)
		}
	}
}

func TestValidateSyncCheckpointKeyRejectsUnsafeKeys(t *testing.T) {
	for _, key := range []string{"", "task.", "task..source", "task.deferred:conn-1:kb-1", "task.a b", "task.a/b"} {
		if err := validateSyncCheckpointKey(key); err == nil {
			t.Fatalf("validateSyncCheckpointKey(%q) = nil, want an error", key)
		}
	}
}

func TestSyncCheckpointRejectsAnUnsafeKeyBeforeTheStream(t *testing.T) {
	engine := setupSyncerNATSEngine(t)

	err := engine.SaveSyncCheckpoint(context.Background(), "deferred:conn-1:kb-1", syncerconnector.SyncCheckpointState{Version: 1})

	if err == nil {
		t.Fatal("SaveSyncCheckpoint accepted a key the stream rejects")
	}
	if !strings.Contains(err.Error(), "does not allow") {
		t.Fatalf("error = %v, want it to name the unsupported rune", err)
	}
}

func TestDeferredSyncKeyRoundTripsThroughTheCheckpointStore(t *testing.T) {
	engine := setupSyncerNATSEngine(t)
	key := "deferred.conn-1.kb-1"
	want := syncerconnector.SyncCheckpointState{
		Version:     1,
		ConnectorID: "conn-1",
		KBID:        "kb-1",
		Deferred:    []string{"source-a", "source-b"},
	}

	if err := engine.SaveSyncCheckpoint(context.Background(), key, want); err != nil {
		t.Fatalf("SaveSyncCheckpoint: %v", err)
	}
	loaded, err := engine.LoadSyncCheckpoint(context.Background(), key)
	if err != nil {
		t.Fatalf("LoadSyncCheckpoint: %v", err)
	}
	if loaded == nil {
		t.Fatal("LoadSyncCheckpoint returned nil")
	}
	if got := strings.Join(loaded.Deferred, ","); got != "source-a,source-b" {
		t.Fatalf("deferred = %q, want source-a,source-b", got)
	}
	if err := engine.DeleteSyncCheckpoint(context.Background(), key); err != nil {
		t.Fatalf("DeleteSyncCheckpoint: %v", err)
	}
	if loaded, err = engine.LoadSyncCheckpoint(context.Background(), key); err != nil {
		t.Fatalf("LoadSyncCheckpoint after delete: %v", err)
	}
	if loaded != nil {
		t.Fatalf("checkpoint survived delete: %+v", loaded)
	}
}

func TestSyncCheckpointTTLCoversTheLongestRefreshInterval(t *testing.T) {
	// refresh_freq accepts up to 11520 minutes (8 days); a checkpoint that lives
	// only between polls must not expire before the next one.
	if syncCheckpointTTL < 8*24*time.Hour {
		t.Fatalf("syncCheckpointTTL = %s, want at least the 8-day refresh interval", syncCheckpointTTL)
	}
}

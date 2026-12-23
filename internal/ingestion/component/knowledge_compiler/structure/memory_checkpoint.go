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

package structure

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// Cached MAP products are temporary: the existing task checkpoint remains the
// authoritative result after the ordered embedding and deduplication phases.
const memoryMapCheckpointTTL = 30 * 24 * time.Hour

type memoryBatchCheckpoint struct {
	Nodes []map[string]any `json:"nodes"`
	Edges []map[string]any `json:"edges"`
}

func memoryBatchCheckpointKey(deps common.Deps, cfg CompileConfig, nodePrompt, edgePrompt, gateMode, packed string, batchIDs []string) (string, error) {
	if deps.MapCheckpoints == nil {
		return "", nil
	}
	// The complete model-facing inputs and evidence policy participate in the
	// digest; a changed task, template, model or retry round cannot reuse them.
	input := struct {
		Version                                  string
		Tenant, Scope                            string
		Config                                   CompileConfig
		NodePrompt, EdgePrompt, GateMode, Packed string
		BatchIDs                                 []string
		ModelContextLen, ModelMaxOutput, Attempt int
	}{"memory-map-v1", deps.TenantID, deps.DatasetID, cfg, nodePrompt, edgePrompt, gateMode, packed, batchIDs, deps.ModelContextLen, deps.ModelMaxOutput, deps.MapCheckpointAttempt}
	buf, err := json.Marshal(input)
	if err != nil {
		return "", fmt.Errorf("memory MAP checkpoint fingerprint: %w", err)
	}
	sum := sha256.Sum256(buf)
	return "memory:compile:map:v1:" + hex.EncodeToString(sum[:]), nil
}

func loadMemoryBatchCheckpoint(ctx context.Context, store common.MapCheckpointStore, key string) (memoryBatchCheckpoint, bool, error) {
	if store == nil {
		return memoryBatchCheckpoint{}, false, nil
	}
	value, err := store.Get(ctx, key)
	if err != nil {
		return memoryBatchCheckpoint{}, false, fmt.Errorf("memory MAP checkpoint read: %w", err)
	}
	if value == "" {
		return memoryBatchCheckpoint{}, false, nil
	}
	var checkpoint memoryBatchCheckpoint
	if err := json.Unmarshal([]byte(value), &checkpoint); err != nil {
		return memoryBatchCheckpoint{}, false, fmt.Errorf("memory MAP checkpoint decode: %w", err)
	}
	return checkpoint, true, nil
}

func saveMemoryBatchCheckpoint(ctx context.Context, store common.MapCheckpointStore, key string, value memoryBatchCheckpoint) error {
	if store == nil {
		return nil
	}
	buf, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("memory MAP checkpoint encode: %w", err)
	}
	// Persist a completed result even if another parallel batch failed and its
	// cancellation reached this worker at the end of its own model request.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if !store.Set(writeCtx, key, string(buf), memoryMapCheckpointTTL) {
		return fmt.Errorf("memory MAP checkpoint write failed")
	}
	return nil
}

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
	"encoding/json"
	"os"
	"regexp"

	"ragflow/internal/common"
)

var memoryFactTraceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// memoryFactTrace records the order at the actual retrieval boundaries. A
// non-fact may occupy a slot, so the recorded fact ranks retain any gaps.
type memoryFactTrace struct {
	directory string
	ID        string                 `json:"id"`
	Limit     int                    `json:"limit"`
	Offset    int                    `json:"offset"`
	Stages    []memoryFactTraceStage `json:"stages"`
}

type memoryFactTraceStage struct {
	Name       string               `json:"name"`
	Candidates int                  `json:"candidates"`
	Facts      []memoryFactTraceRow `json:"facts"`
}

type memoryFactTraceRow struct {
	Rank       int                `json:"rank"`
	MessageID  string             `json:"message_id"`
	DocumentID string             `json:"document_id,omitempty"`
	SourceID   string             `json:"source_id,omitempty"`
	SessionID  string             `json:"session_id,omitempty"`
	ValidAt    string             `json:"valid_at,omitempty"`
	Content    string             `json:"content"`
	Score      float64            `json:"score"`
	Sources    []memoryFactSource `json:"sources,omitempty"`
}

func startMemoryFactTrace(params map[string]interface{}, limit, offset int) *memoryFactTrace {
	id := memoryStringParam(params["fact_trace_id"])
	directory := os.Getenv("RAGFLOW_MEMORY_TRACE_DIR")
	if directory == "" || !memoryFactTraceID.MatchString(id) {
		return nil
	}
	return &memoryFactTrace{directory: directory, ID: id, Limit: limit, Offset: offset}
}

func (t *memoryFactTrace) stage(name string, count int, rowAt func(int) (map[string]interface{}, float64)) {
	if t == nil {
		return
	}
	stage := memoryFactTraceStage{Name: name, Candidates: count, Facts: make([]memoryFactTraceRow, 0, count)}
	for index := 0; index < count; index++ {
		row, score := rowAt(index)
		if memoryStringParam(row["message_type"]) != "memory_facts" {
			continue
		}
		stage.Facts = append(stage.Facts, memoryFactTraceRow{
			Rank: index + 1, MessageID: memoryStringParam(row["message_id"]),
			DocumentID: memoryStringParam(row["id"]), SourceID: memoryStringParam(row["source_id"]),
			SessionID: memoryStringParam(row["session_id"]), ValidAt: memoryStringParam(row["valid_at"]),
			Content: memoryStringParam(row["content"]), Score: score,
			Sources: decodeMemoryRowMeta(row["meta"]).Sources,
		})
	}
	t.Stages = append(t.Stages, stage)
}

func (t *memoryFactTrace) rows(name string, rows []map[string]interface{}) {
	t.stage(name, len(rows), func(index int) (map[string]interface{}, float64) {
		return rows[index], memoryRowRawScore(rows[index])
	})
}

func (t *memoryFactTrace) fused(name string, rows []*memoryFusionScore) {
	t.stage(name, len(rows), func(index int) (map[string]interface{}, float64) {
		row := rows[index]
		if row.Reranked {
			return row.Row, row.RerankScore
		}
		return row.Row, row.Score
	})
}

func (t *memoryFactTrace) write() {
	if t == nil {
		return
	}
	// CreateTemp keeps concurrent repeats distinct and trace files private.
	file, err := os.CreateTemp(t.directory, t.ID+"-*.json")
	if err == nil {
		err = json.NewEncoder(file).Encode(t)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		common.Warn("memory: could not save fact retrieval trace: " + err.Error())
	}
}

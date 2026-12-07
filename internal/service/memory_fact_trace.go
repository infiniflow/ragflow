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
	"strings"

	"ragflow/internal/common"
)

var memoryFactTraceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// memoryFactTrace records the order at the actual retrieval boundaries. A
// non-fact may occupy a slot, so the recorded fact ranks retain any gaps.
type memoryFactTrace struct {
	directory       string
	ID              string                     `json:"id"`
	Limit           int                        `json:"limit"`
	Offset          int                        `json:"offset"`
	Stages          []memoryFactTraceStage     `json:"stages"`
	FusionDecisions []memoryFactFusionDecision `json:"fusion_decisions,omitempty"`
	DedupDecisions  []memoryFactDedupDecision  `json:"dedup_decisions,omitempty"`
	Backfilled      []memoryFactBackfill       `json:"backfilled,omitempty"`
}

// RRF ranks refer to the sorted, untruncated candidates before observation
// selection. Returned means the retrieval API page, not AnswerMemory's based_on.
type memoryFactFusionDecision struct {
	MessageID                  string  `json:"message_id"`
	DocumentID                 string  `json:"document_id,omitempty"`
	RRFOriginalRank            int     `json:"rrf_original_rank"`
	RRFScore                   float64 `json:"rrf_score"`
	Decision                   string  `json:"decision"`
	ObservationID              string  `json:"observation_id,omitempty"`
	ObservationMessageID       string  `json:"observation_message_id,omitempty"`
	ObservationCandidate       bool    `json:"observation_candidate"`
	ObservationRRFOriginalRank int     `json:"observation_rrf_original_rank,omitempty"`
	ObservationInFusionPool    bool    `json:"observation_in_fusion_pool"`
	ObservationReturned        bool    `json:"observation_returned"`
	FactReturned               bool    `json:"fact_returned"`
}

// memoryFactDedupDecision records an exact linked duplicate and the row retained.
type memoryFactDedupDecision struct {
	RemovedID string `json:"removed_id"`
	KeptID    string `json:"kept_id"`
	Reason    string `json:"reason"`
}

type memoryFactBackfill struct {
	DocumentID string `json:"document_id"`
	BeforeRank int    `json:"before_rank"`
	AfterRank  int    `json:"after_rank"`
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

// fusionDecisions records RRF ranks and linked observations before page selection.
func (t *memoryFactTrace) fusionDecisions(sorted, retained []*memoryFusionScore) {
	if t == nil {
		return
	}
	pool := make(map[string]struct{}, len(retained))
	for _, entry := range retained {
		pool[memoryRowKey(entry.Row)] = struct{}{}
	}
	observations := make(map[string]int)
	observationMessages := make(map[string]string)
	for index, entry := range sorted {
		if strings.EqualFold(memoryStringParam(entry.Row["message_type"]), memoryObservationType) {
			id := memoryRowKey(entry.Row)
			observations[id] = index + 1
			observationMessages[id] = memoryStringParam(entry.Row["message_id"])
		}
	}
	for index, entry := range sorted {
		if memoryStringParam(entry.Row["message_type"]) != "memory_facts" {
			continue
		}
		id := memoryRowKey(entry.Row)
		observationID := strings.TrimSpace(decodeMemoryRowMeta(entry.Row["meta"]).ObservationID)
		_, inPool := pool[id]
		_, observationInPool := pool[observationID]
		decision := "retained"
		if !inPool {
			decision = "outside_fusion_limit"
		}
		rank, candidate := observations[observationID]
		t.FusionDecisions = append(t.FusionDecisions, memoryFactFusionDecision{
			MessageID: memoryStringParam(entry.Row["message_id"]), DocumentID: id,
			RRFOriginalRank: index + 1, RRFScore: entry.Score, Decision: decision,
			ObservationID: observationID, ObservationMessageID: observationMessages[observationID],
			ObservationCandidate: candidate, ObservationRRFOriginalRank: rank,
			ObservationInFusionPool: observationInPool,
		})
	}
}

// pageBackfills records rows newly entering the requested page after exact
// deduplication; a group representative can also move into the page.
func (t *memoryFactTrace) pageBackfills(before, after []*memoryFusionScore, offset, limit int) {
	if t == nil {
		return
	}
	original := make(map[string]int, len(before))
	for i, entry := range before {
		original[memoryRowKey(entry.Row)] = i + 1
	}
	for i, entry := range after {
		if i < offset || i >= offset+limit {
			continue
		}
		id := memoryRowKey(entry.Row)
		if rank := original[id]; rank > 0 && (rank <= offset || rank > offset+limit) {
			t.Backfilled = append(t.Backfilled, memoryFactBackfill{DocumentID: id, BeforeRank: rank, AfterRank: i + 1})
		}
	}
}

func (t *memoryFactTrace) finalizeFusionDecisions(rows []map[string]interface{}) {
	if t == nil {
		return
	}
	returned := make(map[string]map[string]bool)
	for _, row := range rows {
		kind := strings.ToLower(memoryStringParam(row["message_type"]))
		if returned[kind] == nil {
			returned[kind] = make(map[string]bool)
		}
		returned[kind][memoryStringParam(row["message_id"])] = true
	}
	for i := range t.FusionDecisions {
		decision := &t.FusionDecisions[i]
		decision.FactReturned = returned["memory_facts"][decision.MessageID]
		decision.ObservationReturned = decision.ObservationMessageID != "" && returned[memoryObservationType][decision.ObservationMessageID]
	}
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

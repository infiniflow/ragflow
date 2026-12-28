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

package task

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/engine/types"
	"ragflow/internal/ingestion"
	"ragflow/internal/server/config"
)

// rollbackTestEngine keeps rows in memory and can fail the specific calls the
// executor makes after the chunk write. It replaces only the engine boundary;
// the executor and wiki state write run as in production.
type rollbackTestEngine struct {
	engine.DocEngine
	rows           map[string]map[string]any
	failWikiState  bool
	failChunkWrite bool
	failOnText     string
	deleteFailures int
	deletes        int
	refreshCalls   int
	searchRequests []*types.SearchRequest
}

func newRollbackTestEngine() *rollbackTestEngine {
	return &rollbackTestEngine{rows: make(map[string]map[string]any)}
}

func (e *rollbackTestEngine) GetType() string { return "elasticsearch" }

func (e *rollbackTestEngine) RefreshChunkIndex(context.Context, string) error {
	e.refreshCalls++
	return nil
}

func (e *rollbackTestEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.searchRequests = append(e.searchRequests, req)
	matched := make([]map[string]any, 0)
	for _, row := range e.rows {
		if !rollbackFilterMatches(row, req.Filter) {
			continue
		}
		selected := make(map[string]any, len(row))
		if len(req.SelectFields) == 0 {
			for k, v := range row {
				selected[k] = v
			}
		} else {
			for _, field := range req.SelectFields {
				if v, ok := row[field]; ok {
					selected[field] = v
				}
			}
		}
		matched = append(matched, selected)
	}
	sort.Slice(matched, func(i, j int) bool {
		a, _ := matched[i]["id"].(string)
		b, _ := matched[j]["id"].(string)
		return a < b
	})
	start := req.Offset
	if start < 0 {
		start = 0
	}
	if start > len(matched) {
		start = len(matched)
	}
	end := len(matched)
	if req.Limit > 0 && start+req.Limit < end {
		end = start + req.Limit
	}
	return &types.SearchResult{Chunks: matched[start:end], Total: int64(len(matched))}, nil
}

func rollbackFilterMatches(row map[string]any, filter map[string]any) bool {
	for key, want := range filter {
		got, ok := row[key]
		if !ok {
			return false
		}
		switch values := want.(type) {
		case []string:
			if !rollbackContainsString(values, fmt.Sprint(got)) {
				return false
			}
		case string:
			if fmt.Sprint(got) != values {
				return false
			}
		default:
			if fmt.Sprint(got) != fmt.Sprint(want) {
				return false
			}
		}
	}
	return true
}

func rollbackContainsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func (e *rollbackTestEngine) InsertChunks(_ context.Context, chunks []map[string]any, _, datasetID, _ string) ([]string, error) {
	hasWikiState := false
	for _, row := range chunks {
		if row["type_kwd"] == "wiki_map_active" {
			hasWikiState = true
			break
		}
	}
	if e.failWikiState && hasWikiState {
		return nil, errors.New("wiki active state index unavailable")
	}
	if e.failChunkWrite {
		return nil, errors.New("chunk write unavailable")
	}
	if e.failOnText != "" {
		for _, row := range chunks {
			if row["content_with_weight"] == e.failOnText {
				return nil, errors.New("chunk write unavailable")
			}
		}
	}
	ids := make([]string, 0, len(chunks))
	for _, row := range chunks {
		id := fmt.Sprint(row["id"])
		copied := make(map[string]any, len(row))
		for k, v := range row {
			copied[k] = v
		}
		if copied["kb_id"] == nil || copied["kb_id"] == "" {
			copied["kb_id"] = datasetID
		}
		e.rows[id] = copied
		ids = append(ids, id)
	}
	return ids, nil
}

func (e *rollbackTestEngine) DeleteChunks(_ context.Context, condition map[string]any, _, datasetID string) (int64, error) {
	e.deletes++
	if e.deleteFailures > 0 {
		e.deleteFailures--
		return 0, errors.New("index unavailable")
	}
	ids, _ := condition["id"].([]string)
	var deleted int64
	for _, id := range ids {
		row, ok := e.rows[id]
		if ok && fmt.Sprint(row["kb_id"]) == datasetID {
			delete(e.rows, id)
			deleted++
		}
	}
	return deleted, nil
}

func rollbackTestKV(t *testing.T) *kvrocks.Client {
	t.Helper()
	redis := miniredis.RunT(t)
	port, err := strconv.Atoi(redis.Port())
	if err != nil {
		t.Fatal(err)
	}
	kv, err := kvrocks.Dial(t.Context(), config.KvrocksConfig{Host: redis.Host(), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kv.GetClient().Close() })
	return kv
}

func rollbackTestExecutor(t *testing.T, eng *rollbackTestEngine, kv *kvrocks.Client) *PipelineExecutor {
	t.Helper()
	return rollbackTestExecutorWithBulk(t, eng, kv, 0)
}

func rollbackTestExecutorWithBulk(t *testing.T, eng *rollbackTestEngine, kv *kvrocks.Client, docBulkSize int) *PipelineExecutor {
	t.Helper()
	exec, err := NewPipelineExecutor(makeTaskCtx(), "flow-1", docBulkSize, &ingestion.Deps{Engine: eng, KV: kv})
	if err != nil {
		t.Fatalf("NewPipelineExecutor: %v", err)
	}
	return exec
}

func rollbackTestOutput(chunks ...string) map[string]any {
	rows := make([]map[string]any, 0, len(chunks))
	for _, text := range chunks {
		rows = append(rows, map[string]any{"text": text})
	}
	return map[string]any{
		"chunks": rows,
		"wiki_active_map_states": []map[string]any{{
			"key": "wiki-active-doc-1", "tenant_id": "tenant-1", "dataset_id": "kb-1",
			"document_id": "doc-1", "payload": "{}",
		}},
	}
}

func rollbackSeedChunk(eng *rollbackTestEngine, text string) string {
	id := common.ChunkID("doc-1", text)
	eng.rows[id] = map[string]any{
		"id": id, "doc_id": "doc-1", "kb_id": "kb-1", "content_with_weight": text,
		"available_int": 1,
	}
	return id
}

func rollbackContainsChunk(eng *rollbackTestEngine, text string) bool {
	_, ok := eng.rows[common.ChunkID("doc-1", text)]
	return ok
}

func rollbackPendingKeys(t *testing.T, kv *kvrocks.Client) []string {
	t.Helper()
	keys, err := kv.GetClient().Keys(t.Context(), indexRollbackKeyPrefix+"*").Result()
	if err != nil {
		t.Fatalf("list pending rollback keys: %v", err)
	}
	return keys
}

func TestPipelineExecutorPostIndexFailureRollsBackOnlyChunksAddedByAttempt(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	rollbackSeedChunk(eng, "old content")

	first := rollbackTestExecutor(t, eng, kv)
	eng.failWikiState = true
	if _, err := first.processOutput(t.Context(), rollbackTestOutput("old content", "stale first attempt"), time.Now()); err == nil {
		t.Fatal("processOutput succeeded after the wiki state write failed")
	}
	if !rollbackContainsChunk(eng, "old content") {
		t.Fatal("rollback removed a chunk that existed before the failed attempt")
	}
	if rollbackContainsChunk(eng, "stale first attempt") {
		t.Fatal("chunk introduced by the failed attempt stayed searchable after its state write failed")
	}
	if len(rollbackPendingKeys(t, kv)) != 0 {
		t.Fatal("a completed rollback left a pending cleanup record")
	}

	eng.failWikiState = false
	retry := rollbackTestExecutor(t, eng, kv)
	if _, err := retry.processOutput(t.Context(), rollbackTestOutput("old content", "fresh retry"), time.Now()); err != nil {
		t.Fatalf("retry processOutput: %v", err)
	}
	if !rollbackContainsChunk(eng, "old content") || !rollbackContainsChunk(eng, "fresh retry") {
		t.Fatalf("retry did not leave the expected chunk set: %v", rollbackChunkTexts(eng))
	}
	if rollbackContainsChunk(eng, "stale first attempt") {
		t.Fatal("stale chunk reappeared or survived into the completed retry")
	}
}

func TestPipelineExecutorWikiStateDecodeFailureRollsBackNewChunks(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	rollbackSeedChunk(eng, "old content")

	exec := rollbackTestExecutor(t, eng, kv)
	output := rollbackTestOutput("old content", "new chunk")
	output[wikiActiveStatesKey] = 42
	if _, err := exec.processOutput(t.Context(), output, time.Now()); err == nil || !strings.Contains(err.Error(), "unsupported type int") {
		t.Fatalf("processOutput error = %v, want the Wiki-state decode error", err)
	}
	if !rollbackContainsChunk(eng, "old content") {
		t.Fatal("rollback after a Wiki-state decode failure removed a pre-existing chunk")
	}
	if rollbackContainsChunk(eng, "new chunk") {
		t.Fatal("rollback after a Wiki-state decode failure left the new chunk searchable")
	}
	if len(rollbackPendingKeys(t, kv)) != 0 {
		t.Fatal("completed rollback left a pending cleanup record")
	}
}

func TestPipelineExecutorRetriesPendingRollbackBeforeWriting(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	rollbackSeedChunk(eng, "old content")

	eng.failWikiState = true
	eng.deleteFailures = 1
	first := rollbackTestExecutor(t, eng, kv)
	if _, err := first.processOutput(t.Context(), rollbackTestOutput("old content", "stale first attempt"), time.Now()); err == nil {
		t.Fatal("processOutput succeeded after both the state write and rollback failed")
	}
	if !rollbackContainsChunk(eng, "stale first attempt") {
		t.Fatal("test setup expected the failed rollback to leave the stale chunk")
	}
	if len(rollbackPendingKeys(t, kv)) == 0 {
		t.Fatal("failed rollback did not persist its cleanup record")
	}

	// The next delivery must not write over an uncleaned failed attempt: it
	// retries the recorded removal first and stops when that still fails.
	eng.failWikiState = false
	eng.deleteFailures = 1
	blocked := rollbackTestExecutor(t, eng, kv)
	if _, err := blocked.processOutput(t.Context(), rollbackTestOutput("old content", "fresh retry"), time.Now()); err == nil {
		t.Fatal("retry completed before its pending rollback was resolved")
	}
	if rollbackContainsChunk(eng, "fresh retry") {
		t.Fatal("retry wrote a new chunk set while the failed attempt's cleanup was still pending")
	}

	eng.deleteFailures = 0
	retry := rollbackTestExecutor(t, eng, kv)
	if _, err := retry.processOutput(t.Context(), rollbackTestOutput("old content", "fresh retry"), time.Now()); err != nil {
		t.Fatalf("retry processOutput after pending cleanup: %v", err)
	}
	if rollbackContainsChunk(eng, "stale first attempt") {
		t.Fatal("pending rollback did not remove the failed attempt's stale chunk before the successful write")
	}
	if !rollbackContainsChunk(eng, "old content") || !rollbackContainsChunk(eng, "fresh retry") {
		t.Fatalf("pending cleanup lost a previously existing chunk: %v", rollbackChunkTexts(eng))
	}
	if len(rollbackPendingKeys(t, kv)) != 0 {
		t.Fatal("successful pending rollback left its cleanup record behind")
	}
}

func TestPipelineExecutorIndexWriteFailurePreservesPreExistingChunk(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	rollbackSeedChunk(eng, "old content")
	eng.failChunkWrite = true

	exec := rollbackTestExecutor(t, eng, kv)
	if _, err := exec.processOutput(t.Context(), rollbackTestOutput("old content", "new batch"), time.Now()); err == nil {
		t.Fatal("processOutput succeeded after every index write failed")
	}
	if !rollbackContainsChunk(eng, "old content") {
		t.Fatal("index-write compensation removed a pre-existing chunk whose ID the failed write reused")
	}
	if rollbackContainsChunk(eng, "new batch") {
		t.Fatal("index-write compensation left a chunk from the failed write")
	}
	if got := strings.Join(rollbackChunkTexts(eng), ","); !strings.Contains(got, "old content") {
		t.Fatalf("unexpected chunks after failed index write: %s", got)
	}
}

func TestPipelineExecutorIndexWriteFailureRollsBackEarlierBatchOnly(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	rollbackSeedChunk(eng, "old content")
	eng.failOnText = "failing batch"

	// Two chunks are stored by the first batch; the second batch fails after
	// the writer exhausts its retries. The rollback has to remove the first
	// batch's new row without touching the pre-existing row it reused.
	exec := rollbackTestExecutorWithBulk(t, eng, kv, 2)
	if _, err := exec.processOutput(t.Context(), rollbackTestOutput("old content", "stored earlier batch", "failing batch"), time.Now()); err == nil {
		t.Fatal("processOutput succeeded when the second batch failed")
	}
	if !rollbackContainsChunk(eng, "old content") {
		t.Fatal("rollback removed a chunk stored before the failed attempt")
	}
	if rollbackContainsChunk(eng, "stored earlier batch") {
		t.Fatal("rollback left a chunk stored by the successful first batch")
	}
	if rollbackContainsChunk(eng, "failing batch") {
		t.Fatal("a chunk from the failed batch is present")
	}
	if len(rollbackPendingKeys(t, kv)) != 0 {
		t.Fatal("completed rollback left a pending cleanup record")
	}
}

func TestPipelineExecutorPriorChunkSnapshotPinsStableOrder(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	rollbackSeedChunk(eng, "old content")

	exec := rollbackTestExecutor(t, eng, kv)
	if _, err := exec.processOutput(t.Context(), rollbackTestOutput("old content"), time.Now()); err != nil {
		t.Fatalf("processOutput: %v", err)
	}
	var snapshot *types.SearchRequest
	for _, req := range eng.searchRequests {
		if len(req.SelectFields) == 1 && req.SelectFields[0] == "id" {
			snapshot = req
			break
		}
	}
	if snapshot == nil {
		t.Fatal("processOutput did not request the prior chunk ID snapshot")
	}
	if snapshot.OrderBy == nil || len(snapshot.OrderBy.Fields) != 1 ||
		snapshot.OrderBy.Fields[0].Field != "id" || snapshot.OrderBy.Fields[0].Type != types.SortAsc {
		t.Fatalf("snapshot OrderBy = %#v, want a single ascending id sort so OpenSearch's offset/search_after handoff keeps one order", snapshot.OrderBy)
	}
}

func TestPipelineExecutorCommittedRollbackReplayKeepsReplacement(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	oldID := rollbackSeedChunk(eng, "old content")
	exec := rollbackTestExecutor(t, eng, kv)

	record := pendingIndexRollback{
		TenantID:   "tenant-1",
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkIDs:   []string{oldID},
		Committed:  true,
	}
	if err := exec.savePendingIndexRollback(t.Context(), record); err != nil {
		t.Fatalf("save committed rollback record: %v", err)
	}
	if err := exec.replayPendingIndexRollback(t.Context()); err != nil {
		t.Fatalf("replay committed rollback: %v", err)
	}
	if !rollbackContainsChunk(eng, "old content") {
		t.Fatal("replay of a committed record deleted the published replacement")
	}
	if len(rollbackPendingKeys(t, kv)) != 0 {
		t.Fatal("replay of a committed record left its pending key behind")
	}
}

func TestPipelineExecutorMarkIndexWriteRollbackCommittedPersistsFlag(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	exec := rollbackTestExecutor(t, eng, kv)

	intent, err := exec.beginIndexWriteRollback(t.Context(), []map[string]any{{"id": "new-chunk"}}, nil)
	if err != nil {
		t.Fatalf("beginIndexWriteRollback: %v", err)
	}
	if err := exec.markIndexWriteRollbackCommitted(t.Context(), intent); err != nil {
		t.Fatalf("markIndexWriteRollbackCommitted: %v", err)
	}
	persisted, err := exec.loadPendingIndexRollback(t.Context())
	if err != nil {
		t.Fatalf("loadPendingIndexRollback: %v", err)
	}
	if persisted == nil || !persisted.Committed {
		t.Fatalf("persisted intent = %#v, want the committed flag", persisted)
	}
}

func TestPipelineExecutorReconcileFailureKeepsCommittedReplacement(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	rollbackSeedChunk(eng, "old content")
	eng.rows["old-compiled"] = map[string]any{
		"id": "old-compiled", "doc_id": "doc-1", "kb_id": "kb-1",
		"compile_kwd": "tree", "available_int": 1,
	}
	eng.deleteFailures = 1

	exec := rollbackTestExecutor(t, eng, kv)
	if _, err := exec.processOutput(t.Context(), rollbackTestOutput("old content", "new chunk"), time.Now()); err == nil ||
		!strings.Contains(err.Error(), "delete stale document compiler products") {
		t.Fatalf("processOutput error = %v, want the compiled-product retirement error", err)
	}
	if !rollbackContainsChunk(eng, "new chunk") {
		t.Fatal("a failure retiring old compiled products rolled back the committed replacement")
	}
	if len(rollbackPendingKeys(t, kv)) != 0 {
		t.Fatal("reconcile failure left a pending rollback for a committed replacement")
	}
}

func TestPipelineExecutorStopsBeforeWriteWhenPendingRollbackIsUnreadable(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	exec := rollbackTestExecutor(t, eng, kv)
	// A pending-rollback key of the wrong type fails the initial replay GET.
	// The attempt must stop before it writes any chunk.
	if err := kv.GetClient().SAdd(t.Context(), exec.pendingIndexRollbackKey(), "occupied").Err(); err != nil {
		t.Fatalf("occupy rollback key: %v", err)
	}
	if _, err := exec.processOutput(t.Context(), rollbackTestOutput("new chunk"), time.Now()); err == nil {
		t.Fatal("processOutput succeeded when its rollback intent could not be persisted")
	}
	if len(eng.rows) != 0 {
		t.Fatalf("index write ran before the rollback intent was stored: %v", rollbackChunkTexts(eng))
	}
}

func TestPipelineExecutorBeginIndexWriteRollbackFailsWhenIntentCannotBePersisted(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	exec := rollbackTestExecutor(t, eng, kv)
	if err := kv.GetClient().Close(); err != nil {
		t.Fatalf("close rollback KV: %v", err)
	}
	_, err := exec.beginIndexWriteRollback(t.Context(), []map[string]any{{"id": "new-chunk"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "persist rollback intent before indexing") {
		t.Fatalf("beginIndexWriteRollback() = %v, want the intent-persistence error", err)
	}
}

func TestPipelineExecutorRefreshesBeforeEmptyRollbackReturn(t *testing.T) {
	eng := newRollbackTestEngine()
	kv := rollbackTestKV(t)
	rollbackSeedChunk(eng, "old content")
	eng.failWikiState = true

	exec := rollbackTestExecutor(t, eng, kv)
	if _, err := exec.processOutput(t.Context(), rollbackTestOutput("old content"), time.Now()); err == nil {
		t.Fatal("processOutput succeeded after the wiki state write failed")
	}
	if eng.refreshCalls == 0 {
		t.Fatal("rollback did not refresh the index before its empty-ID return")
	}
	if !rollbackContainsChunk(eng, "old content") {
		t.Fatal("empty-ID rollback removed the pre-existing chunk")
	}
}

func rollbackChunkTexts(eng *rollbackTestEngine) []string {
	texts := make([]string, 0, len(eng.rows))
	for _, row := range eng.rows {
		if text, ok := row["content_with_weight"].(string); ok {
			texts = append(texts, text)
		}
	}
	sort.Strings(texts)
	return texts
}

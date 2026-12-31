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

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/permission"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

// asyncRecorder is a test dispatcher that records whether work was dispatched
// and lets the test decide when/how to run it, so assertions are deterministic.
type asyncRecorder struct {
	mu         sync.Mutex
	dispatched int
	work       func(context.Context)
	runInline  bool
}

func (r *asyncRecorder) dispatch(ctx context.Context, work func(context.Context)) {
	r.mu.Lock()
	r.dispatched++
	r.work = work
	run := r.runInline
	r.mu.Unlock()
	if run {
		work(ctx)
	}
}

func (r *asyncRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dispatched
}

func asyncTestHandler(svc chunkService, rec *asyncRecorder) *ChunkHandler {
	return &ChunkHandler{chunkService: svc, dispatchAsync: rec.dispatch}
}

func asyncPatchReq(body string) *http.Request {
	req, _ := http.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func asyncPostReq(body string) *http.Request {
	req, _ := http.NewRequest(http.MethodPost, "/api/v1/datasets/kb-1/documents/doc-1/chunks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func serveAsyncPatch(t *testing.T, h *ChunkHandler, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
	})
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, asyncPatchReq(body))
	return w
}

func serveAsyncPost(t *testing.T, h *ChunkHandler, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
	})
	r.POST("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.AddChunk)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, asyncPostReq(body))
	return w
}

// TestUpdateChunkAsync_DispatchesAndReturnsProcessing verifies the handler
// dispatches the service call and immediately answers "processing" WITHOUT
// running the service inline.
func TestUpdateChunkAsync_DispatchesAndReturnsProcessing(t *testing.T) {
	svc := &mockChunkSvc{
		updateChunkFn: func(context.Context, *service.UpdateChunkRequest) error {
			t.Fatal("service must not run inline in handler")
			return nil
		},
	}
	rec := &asyncRecorder{runInline: false}
	h := asyncTestHandler(svc, rec)

	w := serveAsyncPatch(t, h, `{"content":"updated"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if rec.count() != 1 {
		t.Fatalf("dispatch count = %d, want 1", rec.count())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("code = %v, want success", resp["code"])
	}
	msg, _ := resp["message"].(string)
	if msg != "Processing, please check the chunk content later" {
		t.Fatalf("message = %q, want neutral processing message", msg)
	}
	data, ok := resp["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("data missing in ack: %s", w.Body.String())
	}
	if got := data["status"]; got != "processing" {
		t.Fatalf("data.status = %v, want processing", got)
	}
}

// Hold the first worker until two more edits have been accepted. An
// unordered dispatcher lets both overtake the first, even with a service lock.
func TestUpdateChunkAsync_AcceptanceOrder(t *testing.T) {
	var first func()
	var edits []string
	h := &ChunkHandler{
		chunkService: &mockChunkSvc{
			updateChunkFn: func(_ context.Context, req *service.UpdateChunkRequest) error {
				if req.Content != nil {
					edits = append(edits, *req.Content)
				} else {
					edits = append(edits, req.TagKwd...)
				}
				return nil
			},
		},
		dispatchAsync: func(ctx context.Context, work func(context.Context)) {
			if first == nil {
				first = func() { work(ctx) }
				return
			}
			work(ctx)
		},
	}
	for _, body := range []string{`{"content":"first"}`, `{"tag_kwd":["tag"]}`, `{"content":"last"}`} {
		w := serveAsyncPatch(t, h, body)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"processing"`) {
			t.Fatalf("PATCH %s was not acknowledged: %s", body, w.Body.String())
		}
	}
	if first == nil {
		t.Fatal("no worker dispatched")
	}
	first()
	if want := []string{"first", "tag", "last"}; !slices.Equal(edits, want) {
		t.Fatalf("applied edits = %v, want %v", edits, want)
	}
}

// TestAddChunkAsync_DispatchesAndReturnsProcessing: same for add.
func TestAddChunkAsync_DispatchesAndReturnsProcessing(t *testing.T) {
	svc := &mockChunkSvc{
		addChunkFn: func(context.Context, *service.AddChunkRequest) (*service.AddChunkResponse, error) {
			t.Fatal("service must not run inline in handler")
			return nil, nil
		},
	}
	rec := &asyncRecorder{runInline: false}
	h := asyncTestHandler(svc, rec)

	w := serveAsyncPost(t, h, `{"content":"new chunk"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if rec.count() != 1 {
		t.Fatalf("dispatch count = %d, want 1", rec.count())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	msg, _ := resp["message"].(string)
	if msg != "Processing, please check the chunk content later" {
		t.Fatalf("message = %q, want neutral processing message", msg)
	}
	data, ok := resp["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("data missing in ack: %s", w.Body.String())
	}
	if got := data["status"]; got != "processing" {
		t.Fatalf("data.status = %v, want processing", got)
	}
}

// TestUpdateChunkAsync_ValidationStillSynchronous: field validation errors must
// still be returned synchronously, BEFORE dispatch, so the user gets immediate
// feedback on a malformed request.
func TestUpdateChunkAsync_ValidationStillSynchronous(t *testing.T) {
	svc := &mockChunkSvc{}
	rec := &asyncRecorder{runInline: false}
	h := asyncTestHandler(svc, rec)

	w := serveAsyncPatch(t, h, `{"doc_type_kwd":"image"}`) // unknown field

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if rec.count() != 0 {
		t.Fatalf("dispatch count = %d, want 0 (validation must precede dispatch)", rec.count())
	}
}

// TestUpdateChunkAsync_ContextDetachedFromRequest: the work function must
// receive a context that survives cancellation of the HTTP request.
func TestUpdateChunkAsync_ContextDetachedFromRequest(t *testing.T) {
	h := NewChunkHandler(&mockChunkSvc{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	h.dispatchChunkWork(ctx, "chunk-1", func(asyncCtx context.Context) {
		// wait briefly, then report whether the async context was cancelled
		time.Sleep(20 * time.Millisecond)
		done <- asyncCtx.Err()
	})
	cancel() // cancel the parent request context
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("async context cancelled by parent request: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dispatched work never ran")
	}
}

func TestChunkDispatch_IndependentKeysAndPanicRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		h := NewChunkHandler(&mockChunkSvc{
			addChunkFn: func(context.Context, *service.AddChunkRequest) (*service.AddChunkResponse, error) {
				<-release
				panic("failed add")
			},
		}, nil)
		w := serveAsyncPost(t, h, `{"content":"new chunk"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("add failed: %s", w.Body.String())
		}

		ctx, cancel := context.WithCancel(permission.WithIdentity(t.Context(), "second", ""))
		var user string
		h.dispatchChunkWork(ctx, common.ChunkID("doc-1", "new chunk"), func(ctx context.Context) {
			user = permission.UserIDFromContext(ctx)
		})
		cancel()
		var other bool
		h.dispatchChunkWork(t.Context(), "other", func(context.Context) { other = true })
		synctest.Wait()
		if !other || user != "" {
			t.Errorf("while add is blocked: other chunk ran = %v, next user = %q", other, user)
		}

		close(release)
		synctest.Wait()
		if user != "second" || len(h.writes) != 0 {
			t.Fatalf("after panic: next user = %q, active queues = %d", user, len(h.writes))
		}
	})
}

func TestChunkDispatch_QueueTimeCountsTowardsTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := NewChunkHandler(&mockChunkSvc{}, nil)
		release := make(chan struct{})
		h.dispatchChunkWork(t.Context(), "a", func(context.Context) { <-release })
		synctest.Wait()
		h.dispatchChunkWork(t.Context(), "a", func(context.Context) {
			t.Error("expired edit reached the service")
		})
		time.Sleep(chunkAsyncTimeout + time.Second)
		synctest.Wait()

		if q := h.writes["a"]; q == nil || q.Len() != 0 {
			t.Error("timeout should remove only the waiting edit")
		}

		var ran bool
		h.dispatchChunkWork(t.Context(), "a", func(context.Context) { ran = true })
		synctest.Wait()
		if ran {
			t.Error("fresh edit overtook the still-running write")
		}
		close(release)
		synctest.Wait()
		if !ran || len(h.writes) != 0 {
			t.Fatalf("fresh edit ran = %v, active queues = %d", ran, len(h.writes))
		}
	})
}

// TestNewChunkHandler_ConfiguresAsyncDispatch verifies production construction
// wires the real goroutine dispatcher, so the "processing" response is honest.
func TestNewChunkHandler_ConfiguresAsyncDispatch(t *testing.T) {
	h := NewChunkHandler(&mockChunkSvc{}, nil)
	if h.dispatchAsync == nil {
		t.Fatal("NewChunkHandler did not configure async dispatch; edits would run inline")
	}
}

// TestDefaultChunkDispatch_RecoversPanic verifies a panic in background work
// does not crash the process (B2). The dispatcher must recover and the test
// itself must complete normally.
func TestDefaultChunkDispatch_RecoversPanic(t *testing.T) {
	done := make(chan struct{})
	defaultChunkDispatch(context.Background(), func(context.Context) {
		defer close(done)
		panic("simulated component panic")
	})
	select {
	case <-done:
		// work ran; recover() in dispatcher prevented process crash
	case <-time.After(2 * time.Second):
		t.Fatal("dispatched work did not run")
	}
}

// TestAddChunkAsync_ReturnsPreallocatedChunk pins the client contract: even
// though the derived write is queued, the caller must receive a chunk identity
// in data.chunk so SDK/HTTP clients can track the pending chunk by id. The id
// is deterministic (common.ChunkID), so the handler can produce it before
// dispatch without waiting for the background task.
func TestAddChunkAsync_ReturnsPreallocatedChunk(t *testing.T) {
	svc := &mockChunkSvc{
		addChunkFn: func(context.Context, *service.AddChunkRequest) (*service.AddChunkResponse, error) {
			t.Fatal("service must not run inline in handler")
			return nil, nil
		},
	}
	rec := &asyncRecorder{runInline: false}
	h := asyncTestHandler(svc, rec)

	w := serveAsyncPost(t, h, `{"content":"new chunk","important_keywords":["k1"],"questions":["q1"],"tag_kwd":["t1"]}`)
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	data, ok := resp["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("data missing in response: %s", w.Body.String())
	}
	if got := data["status"]; got != "processing" {
		t.Fatalf("data.status = %v, want processing; ack: %s", got, w.Body.String())
	}
	chunk, ok := data["chunk"].(map[string]interface{})
	if !ok {
		t.Fatalf("data.chunk missing in response: %s", w.Body.String())
	}
	if got, want := chunk["id"], common.ChunkID("doc-1", "new chunk"); got != want {
		t.Fatalf("chunk id = %v, want %v", got, want)
	}
	if got := chunk["content"]; got != "new chunk" {
		t.Fatalf("chunk content = %v, want new chunk", got)
	}
	for field, want := range map[string]string{
		"dataset_id": "kb-1", "document_id": "doc-1",
	} {
		if got := chunk[field]; got != want {
			t.Fatalf("chunk %s = %v, want %v", field, got, want)
		}
	}
	for field, want := range map[string][]interface{}{
		"important_keywords": {"k1"}, "tag_kwd": {"t1"},
	} {
		got, ok := chunk[field].([]interface{})
		if !ok || len(got) != len(want) || got[0] != want[0] {
			t.Fatalf("chunk %s = %v, want %v", field, got, want)
		}
	}
}

// TestAddChunkAsync_AckHasNoImageID pins that the async ack does NOT promise an
// image_id. The real id embeds a hash of the uploaded image bytes and is only
// known after the background task stores the image; returning a fabricated
// "<dataset>-<chunkID>" would give clients a key that never matches storage.
// Clients must GET the chunk later to obtain the real, hash-bearing image_id.
func TestAddChunkAsync_AckHasNoImageID(t *testing.T) {
	svc := &mockChunkSvc{
		addChunkFn: func(context.Context, *service.AddChunkRequest) (*service.AddChunkResponse, error) {
			t.Fatal("service must not run inline in handler")
			return nil, nil
		},
	}
	h := asyncTestHandler(svc, &asyncRecorder{runInline: false})

	w := serveAsyncPost(t, h, `{"content":"image chunk","image_base64":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFAAH/q842iQAAAABJRU5ErkJggg=="}`)
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	chunk := resp["data"].(map[string]interface{})["chunk"].(map[string]interface{})
	if value, ok := chunk["image_id"]; ok {
		t.Fatalf("ack must not contain a fabricated image_id, got %v", value)
	}
	if got := chunk["id"]; got != common.ChunkID("doc-1", "image chunk") {
		t.Fatalf("chunk id = %v, want deterministic id", got)
	}
}

// TestUpdateChunkAsync_RejectedRequestHasNoProcessingStatus is the adversarial
// counterpart of the acknowledgement contract: a request that fails the
// synchronous precheck must NOT be told it was accepted for background work.
func TestUpdateChunkAsync_RejectedRequestHasNoProcessingStatus(t *testing.T) {
	svc := &mockChunkSvc{}
	rec := &asyncRecorder{runInline: false}
	h := asyncTestHandler(svc, rec)

	w := serveAsyncPatch(t, h, `{"unsupported_field":1}`)

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] == float64(common.CodeSuccess) {
		t.Fatalf("rejected request returned success code: %s", w.Body.String())
	}
	if data, ok := resp["data"].(map[string]interface{}); ok {
		if _, present := data["status"]; present {
			t.Fatalf("rejected request must not carry processing status: %s", w.Body.String())
		}
	}
	if rec.count() != 0 {
		t.Fatalf("dispatch count = %d, want 0", rec.count())
	}
}

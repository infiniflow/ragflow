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
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/compliance"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"ragflow/internal/service"
)

// chunkService is the consumer-side interface for ChunkHandler's service dependency.
type chunkService interface {
	Get(ctx context.Context, req *service.GetChunkRequest) (*service.GetChunkResponse, error)
	List(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error)
	SwitchChunks(ctx context.Context, datasetID, documentID string, availableInt int, chunkIDs []string) error
	UpdateChunk(ctx context.Context, req *service.UpdateChunkRequest) error
	PrecheckAddChunk(ctx context.Context, req *service.AddChunkRequest) error
	PrecheckUpdateChunk(ctx context.Context, req *service.UpdateChunkRequest) error
	RemoveChunks(ctx context.Context, req *service.RemoveChunksRequest) (int64, error)
	Parse(ctx context.Context, datasetID string, req *service.ParseFileRequest) (map[string]interface{}, common.ErrorCode, error)
	AddChunk(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error)
	StopParsing(ctx context.Context, datasetID string, req service.StopParsingRequest) (*service.StopParsingResponse, common.ErrorCode, error)
}

// ChunkHandler chunk handler
type ChunkHandler struct {
	chunkService chunkService
	userService  *service.UserService
	// dispatchAsync runs the heavy service call off the request goroutine.
	// Handlers must be constructed with a dispatcher; there is no inline fallback.
	dispatchAsync func(ctx context.Context, work func(context.Context))

	// Each key has one active write. The list holds only waiting writes.
	writesMu sync.Mutex
	writes   map[string]*list.List
}

type pendingChunkWrite struct {
	start      func()
	stopExpiry func() bool
}

func defaultChunkDispatch(ctx context.Context, work func(context.Context)) {
	go func() {
		// Work runs off the request goroutine, outside gin's Recovery. A panic
		// here would otherwise take down the whole process.
		defer func() {
			if r := recover(); r != nil {
				common.Error("async chunk work panic", fmt.Errorf("%v", r))
			}
		}()
		work(ctx)
	}()
}

const chunkAsyncTimeout = 30 * time.Minute

// chunkAsyncMessage is returned once validation passes; the actual write runs
// in the background and the user is asked to check the chunk content later.
const chunkAsyncMessage = "Processing, please check the chunk content later"

// Register the write before acknowledging it. The service lock serializes
// writers, but workers started independently can take that lock in any order.
func (h *ChunkHandler) dispatchChunkWork(ctx context.Context, chunkID string, work func(context.Context)) {
	// Each write retains its own identity and timeout, including time in the queue.
	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), chunkAsyncTimeout)
	start := func() {
		h.dispatchAsync(bgCtx, func(ctx context.Context) {
			defer h.finishChunkWork(chunkID)
			defer cancel()
			if err := ctx.Err(); err != nil {
				common.Error("async chunk write expired in queue", err, zap.String("chunk_id", chunkID))
				return
			}
			work(ctx)
		})
	}

	h.writesMu.Lock()
	if h.writes == nil {
		h.writes = make(map[string]*list.List)
	}
	if waiting := h.writes[chunkID]; waiting != nil {
		// Release queued payloads even if the running write ignores cancellation.
		pending := &pendingChunkWrite{start: start}
		elem := waiting.PushBack(pending)
		pending.stopExpiry = context.AfterFunc(bgCtx, func() {
			h.writesMu.Lock()
			waiting.Remove(elem)
			h.writesMu.Unlock()
			common.Error("async chunk write expired in queue", bgCtx.Err(), zap.String("chunk_id", chunkID))
		})
		h.writesMu.Unlock()
		return
	}
	h.writes[chunkID] = list.New()
	h.writesMu.Unlock()
	start()
}

func (h *ChunkHandler) finishChunkWork(chunkID string) {
	h.writesMu.Lock()
	waiting := h.writes[chunkID]
	for waiting.Len() > 0 {
		next := waiting.Remove(waiting.Front()).(*pendingChunkWrite)
		// A timeout callback may already be waiting for the mutex.
		if next.stopExpiry() {
			h.writesMu.Unlock()
			next.start()
			return
		}
	}
	delete(h.writes, chunkID)
	h.writesMu.Unlock()
}

// NewChunkHandler create chunk handler
func NewChunkHandler(chunkService chunkService, userService *service.UserService) *ChunkHandler {
	return &ChunkHandler{
		chunkService:  chunkService,
		userService:   userService,
		dispatchAsync: defaultChunkDispatch,
	}
}

// Get retrieves a chunk by ID.
// @Summary Get Chunk
// @Description Retrieve a single chunk by its ID.
// @Tags chunks
// @Param dataset_id path string true "Dataset ID"
// @Param document_id path string true "Document ID"
// @Param chunk_id path string true "Chunk ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/datasets/{dataset_id}/documents/{document_id}/chunks/{chunk_id} [get]
func (h *ChunkHandler) Get(c *gin.Context) {

	datasetID := c.Param("dataset_id")
	documentID := c.Param("document_id")
	chunkID := c.Param("chunk_id")
	if datasetID == "" || documentID == "" || chunkID == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "dataset_id, document_id and chunk_id are required")
		return
	}

	req := &service.GetChunkRequest{
		DatasetID:  datasetID,
		DocumentID: documentID,
		ChunkID:    chunkID,
	}

	ctx := c.Request.Context()
	resp, err := h.chunkService.Get(ctx, req)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		// A chunk that is not visible to this route is a missing resource, not
		// a server fault. Carry its application code (404) so callers can tell
		// the difference; genuine uncoded failures stay a 500.
		var coded service.ErrorCoder
		if errors.As(err, &coded) {
			common.RespondError(c, coded.Code(), err.Error())
			return
		}
		common.Respond(c, http.StatusInternalServerError, 500, nil, err.Error())
		return
	}

	data, err := filterChunkResponse(ctx, resp.Chunk)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, data, "success")
}

// Parse reparse the datasets' files
func (h *ChunkHandler) Parse(c *gin.Context) {
	common.StartOperationLog(c, "start_dataset_chunk_parsing")
	defer common.FinishOperationLog(c)

	datasetId := strings.TrimSpace(c.Param("dataset_id"))
	if datasetId == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "dataset_id is required")
		return
	}

	var req service.ParseFileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "Invalid request body: "+err.Error())
		return
	}

	common.SetOperationResource(c, "document_ids", req.DocumentIDs)
	ctx := c.Request.Context()
	data, code, err := h.chunkService.Parse(ctx, datasetId, &req)
	if respondFeatureDisabled(c, err) {
		return
	}
	if code != common.CodeSuccess {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, data, "success")
}

// ListChunks retrieves chunks for a document from path/query parameters.
func (h *ChunkHandler) ListChunks(c *gin.Context) {

	datasetID := c.Param("dataset_id")
	documentID := c.Param("document_id")
	if datasetID == "" || documentID == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, "dataset_id and document_id are required")
		return
	}

	page, size, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, err.Error())
		return
	}

	chunkIDPrefix := parseChunkIDPrefix(c)

	req := service.ListChunksRequest{
		DatasetID:     datasetID,
		DocID:         documentID,
		ChunkIDs:      queryStringList(c, "chunk_ids"),
		ChunkIDPrefix: chunkIDPrefix,
		Page:          &page,
		Size:          &size,
		Keywords:      c.Query("keywords"),
	}
	if ids := queryStringList(c, "id"); len(ids) > 0 {
		req.ChunkIDs = ids
	}
	available, ok, err := parseAvailableQuery(c.Query("available"))
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, err.Error())
		return
	}
	if ok {
		req.AvailableInt = &available
	}

	ctx := c.Request.Context()
	resp, err := h.chunkService.List(ctx, &req)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, err.Error())
		return
	}
	permissionMask, permissionErr := documentOperatorPermission(ctx, documentID)
	if permissionErr != nil {
		respondPermissionError(c, permissionErr, false)
		return
	}
	if resp.Doc != nil {
		resp.Doc["operator_permission"] = permissionMask
	}

	data, err := filterChunkResponse(ctx, resp)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, data, "success")
}

func queryStringList(c *gin.Context, name string) []string {
	values := c.QueryArray(name)
	seen := make(map[string]struct{}, len(values))
	ids := make([]string, 0, len(values))
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if _, ok := seen[item]; ok {
				continue
			}
			seen[item] = struct{}{}
			ids = append(ids, item)
		}
	}
	return ids
}

// parseChunkIDPrefix reads the chunk-id prefix the list matches from the start of
// the id. Several values are joined into one string so the service sees a single
// unusable prefix: an id lookup is one prefix, and anything else matches nothing
// rather than widening to the whole document.
func parseChunkIDPrefix(c *gin.Context) string {
	values := c.QueryArray("chunk_id_prefix")
	if len(values) == 0 {
		return ""
	}
	return strings.Join(values, ",")
}

func parseAvailableQuery(raw string) (int, bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return 0, false, nil
	case "true", "1":
		return 1, true, nil
	case "false", "0":
		return 0, true, nil
	default:
		return 0, true, fmt.Errorf("available must be one of: true, false, 1, 0")
	}
}

func (h *ChunkHandler) StopParsing(c *gin.Context) {
	common.StartOperationLog(c, "stop_dataset_chunk_parsing")
	defer common.FinishOperationLog(c)

	datasetID := c.Param("dataset_id")
	if datasetID == "" {
		common.RespondError(c, common.CodeDataError, "dataset_id is required")
		return
	}

	var req service.StopParsingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if len(req.DocumentIDs) == 0 {
		common.RespondError(c, common.CodeDataError, "`document_ids` is required")
		return
	}

	common.SetOperationResource(c, "document_ids", req.DocumentIDs)
	ctx := c.Request.Context()
	resp, code, err := h.chunkService.StopParsing(ctx, datasetID, req)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	message := "success"
	var data interface{}
	if resp != nil {
		if resp.Message != "" {
			message = resp.Message
		}
		data = resp.Data
	}

	common.RespondSuccess(c, data, message)
}

// SwitchChunks enable or disable a chunk
func (h *ChunkHandler) SwitchChunks(c *gin.Context) {
	common.StartOperationLog(c, "switch_dataset_chunks")
	defer common.FinishOperationLog(c)

	// Get required ID
	datasetID := strings.TrimSpace(c.Param("dataset_id"))
	if datasetID == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, "dataset_id is required")
		return
	}

	documentID := strings.TrimSpace(c.Param("document_id"))
	if documentID == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, "document_id is required")
		return
	}

	var rawBody map[string]interface{}
	if err := json.NewDecoder(c.Request.Body).Decode(&rawBody); err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, err.Error())
		return
	}

	chunkIDs, ok := parseStringSlice(rawBody["chunk_ids"])
	if !ok || len(chunkIDs) == 0 {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "`chunk_ids` is required.")
		return
	}

	common.SetOperationResource(c, "chunk_ids", chunkIDs)
	if rawBody["available_int"] == nil && rawBody["available"] == nil {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "`available_int` or `available` is required.")
		return
	}

	availableInt, err := parseAvailableBody(rawBody)
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, err.Error())
		return
	}

	ctx := c.Request.Context()
	if err = h.chunkService.SwitchChunks(ctx, datasetID, documentID, availableInt, chunkIDs); err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func parseStringSlice(raw interface{}) ([]string, bool) {
	items, ok := raw.([]interface{})
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func parseAvailableBody(rawBody map[string]interface{}) (int, error) {
	if raw, ok := rawBody["available_int"]; ok {
		switch v := raw.(type) {
		case float64:
			return int(v), nil
		case int:
			return v, nil
		case bool:
			if v {
				return 1, nil
			}
			return 0, nil
		default:
			return 0, fmt.Errorf("available_int must be an integer")
		}
	}
	if raw, ok := rawBody["available"]; ok {
		switch v := raw.(type) {
		case bool:
			if v {
				return 1, nil
			}
			return 0, nil
		case float64:
			if v != 0 {
				return 1, nil
			}
			return 0, nil
		default:
			return 0, fmt.Errorf("available must be a boolean")
		}
	}
	return 0, fmt.Errorf("`available_int` or `available` is required")
}

// optionalBodyVersion reads the optional optimistic-lock token. Absent means
// "no lock"; anything that is not a non-negative integer is a bad request, so
// a client cannot believe it sent a lock the server dropped.
func optionalBodyVersion(rawBody map[string]interface{}) (*int, error) {
	raw, ok := rawBody["expected_version"]
	if !ok {
		return nil, nil
	}
	number, ok := raw.(float64)
	if !ok || number != math.Trunc(number) || number < 0 {
		return nil, errors.New("`expected_version` must be a non-negative integer")
	}
	version := int(number)
	return &version, nil
}

// optionalBodyString reads an optional string field. A present field of another
// JSON type is rejected instead of being silently ignored, so a client cannot
// believe it sent an image that the server dropped.
func optionalBodyString(rawBody map[string]interface{}, field, typeMessage string) (*string, error) {
	raw, ok := rawBody[field]
	if !ok {
		return nil, nil
	}
	value, ok := raw.(string)
	if !ok {
		return nil, errors.New(typeMessage)
	}
	return &value, nil
}

// UpdateChunk updates a chunk
// @Summary Update Chunk
// @Description Update chunk fields
// @Tags chunks
// @Param request body service.UpdateChunkRequest true "update chunk"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/datasets/{dataset_id}/documents/{document_id}/chunks/{chunk_id} [patch]
func (h *ChunkHandler) UpdateChunk(c *gin.Context) {
	common.StartOperationLog(c, "update_dataset_chunk")
	defer common.FinishOperationLog(c)

	// Decode the update fields.
	body, err := io.ReadAll(c.Request.Body)
	var rawBody map[string]interface{}
	if err == nil {
		err = json.Unmarshal(body, &rawBody)
	}
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, "invalid JSON body: "+err.Error())
		return
	}
	// The same body, undecoded, for the list validator shared with AddChunk.
	// It parsed above, so it cannot fail here.
	var rawFields map[string]json.RawMessage
	_ = json.Unmarshal(body, &rawFields)

	// Get required ID fields
	datasetID := strings.TrimSpace(c.Param("dataset_id"))
	if datasetID == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, "dataset_id is required")
		return
	}

	chunkID := strings.TrimSpace(c.Param("chunk_id"))
	if chunkID == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, "chunk_id is required")
		return
	}

	// Get document_id from request
	documentID := strings.TrimSpace(c.Param("document_id"))
	if documentID == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, "document_id is required")
		return
	}

	// Allowed fields for update (exclude ID fields)
	allowedFields := map[string]bool{
		"content":            true,
		"important_keywords": true,
		"questions":          true,
		"available":          true,
		"positions":          true,
		"image_base64":       true,
		"image_update_mode":  true,
		"tag_kwd":            true,
		"tag_feas":           true,
		"expected_version":   true,
	}
	for field := range rawBody {
		if field != "dataset_id" && field != "document_id" && field != "chunk_id" && !allowedFields[field] {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Update field '"+field+"' is not supported. Updatable fields: content, important_keywords, questions, available, positions, image_base64, image_update_mode, tag_kwd, tag_feas, expected_version")
			return
		}
	}

	// Build UpdateChunkRequest from rawBody
	var req service.UpdateChunkRequest
	content, err := optionalBodyString(rawBody, "content", "`content` must be a string")
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, err.Error())
		return
	}
	req.Content = content
	for _, field := range []string{"important_keywords", "questions"} {
		values, err := addChunkStringListField(rawFields, field, "`"+field+"` is required to be a list", "`"+field+"` must be a list of strings")
		if err != nil {
			common.Respond(c, http.StatusBadRequest, common.CodeDataError, nil, err.Error())
			return
		}
		if field == "important_keywords" {
			req.ImportantKwd = values
		} else {
			req.Questions = values
		}
	}
	if raw, exists := rawBody["available"]; exists {
		available, ok := raw.(bool)
		if !ok {
			common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, "`available` must be a boolean")
			return
		}
		req.Available = &available
	}
	if positions, ok := rawBody["positions"].([]interface{}); ok {
		req.Positions = positions
	}
	tagKwd, err := addChunkStringListField(rawFields, "tag_kwd", "`tag_kwd` is required to be a list", "`tag_kwd` must be a list of strings")
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeDataError, nil, err.Error())
		return
	}
	req.TagKwd = tagKwd
	req.TagFeas = rawBody["tag_feas"]
	imageBase64, err := optionalBodyString(rawBody, "image_base64", "`image_base64` must be a non-empty string")
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeDataError, nil, err.Error())
		return
	}
	imageUpdateMode, err := optionalBodyString(rawBody, "image_update_mode", "`image_update_mode` must be a string")
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeDataError, nil, err.Error())
		return
	}
	req.ImageBase64 = imageBase64
	req.ImageUpdateMode = imageUpdateMode
	expectedVersion, err := optionalBodyVersion(rawBody)
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, err.Error())
		return
	}
	req.ExpectedVersion = expectedVersion

	// Set path parameters
	req.DatasetID = datasetID
	req.DocumentID = documentID
	req.ChunkID = chunkID

	ctx := c.Request.Context()
	// Validate synchronously so input/target errors reach the caller with their
	// coded error; only a valid request is dispatched to the background.
	if err := h.chunkService.PrecheckUpdateChunk(ctx, &req); err != nil {
		respondCodedError(c, err)
		return
	}
	h.dispatchChunkWork(ctx, chunkID, func(asyncCtx context.Context) {
		if err := h.chunkService.UpdateChunk(asyncCtx, &req); err != nil {
			common.Error("async update chunk failed", err,
				zap.String("dataset_id", datasetID),
				zap.String("document_id", documentID),
				zap.String("chunk_id", chunkID))
		}
	})

	common.RespondSuccess(c, map[string]interface{}{"status": "processing"}, chunkAsyncMessage)
}

// RemoveChunks handles chunk removal requests
// @Summary Remove Chunks
// @Description Remove chunks from a document
// @Tags chunks
// @Param request body service.RemoveChunksRequest true "remove chunks request"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/datasets/{dataset_id}/documents/{document_id}/chunks [delete]
func (h *ChunkHandler) RemoveChunks(c *gin.Context) {
	common.StartOperationLog(c, "delete_dataset_chunks")
	defer common.FinishOperationLog(c)

	datasetID := c.Param("dataset_id")
	docID := c.Param("document_id")
	if datasetID == "" || docID == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "dataset_id and document_id are required")
		return
	}

	var req service.RemoveChunksRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Respond(c, http.StatusBadRequest, 400, nil, err.Error())
		return
	}

	common.SetOperationResource(c, "chunk_ids", req.ChunkIDs)
	common.SetOperationResource(c, "delete_all", req.DeleteAll)
	req.DatasetID = datasetID
	req.DocID = docID

	ctx := c.Request.Context()
	deletedCount, err := h.chunkService.RemoveChunks(ctx, &req)
	if errors.Is(err, service.ErrChunkHasChildren) {
		common.Respond(c, http.StatusConflict, common.CodeArgumentError, nil, err.Error())
		return
	}
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.Respond(c, http.StatusInternalServerError, 500, nil, err.Error())
		return
	}

	common.RespondSuccess(c, gin.H{"deleted_count": deletedCount}, "success")
}

func addChunkStringField(rawBody map[string]json.RawMessage, field string) (string, error) {
	raw, ok := rawBody[field]
	if !ok {
		return "", nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("`%s` must be a string", field)
	}
	return value, nil
}

func addChunkStringPtrField(rawBody map[string]json.RawMessage, field string) (*string, error) {
	raw, ok := rawBody[field]
	if !ok {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("`%s` must be a string", field)
	}
	return &value, nil
}

func addChunkStringListField(rawBody map[string]json.RawMessage, field, listMessage, elementMessage string) ([]string, error) {
	raw, ok := rawBody[field]
	if !ok {
		return nil, nil
	}
	if string(raw) == "null" {
		return nil, errors.New(listMessage)
	}
	var values []interface{}
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, errors.New(listMessage)
	}
	result := make([]string, len(values))
	for i, value := range values {
		str, ok := value.(string)
		if !ok {
			return nil, errors.New(elementMessage)
		}
		result[i] = str
	}
	return result, nil
}

func (h *ChunkHandler) AddChunk(c *gin.Context) {
	common.StartOperationLog(c, "add_dataset_chunk")
	defer common.FinishOperationLog(c)

	ctx := c.Request.Context()

	datasetID, documentID := strings.TrimSpace(c.Param("dataset_id")), strings.TrimSpace(c.Param("document_id"))

	var rawBody map[string]json.RawMessage
	if err := json.NewDecoder(c.Request.Body).Decode(&rawBody); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	content, err := addChunkStringField(rawBody, "content")
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	importantKeywords, err := addChunkStringListField(rawBody, "important_keywords", "`important_keywords` is required to be a list", "`important_keywords` must be a list of strings")
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	questions, err := addChunkStringListField(rawBody, "questions", "`questions` is required to be a list", "`questions` must be a list of strings")
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	tagKwd, err := addChunkStringListField(rawBody, "tag_kwd", "`tag_kwd` is required to be a list", "`tag_kwd` must be a list of strings")
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	imageBase64, err := addChunkStringPtrField(rawBody, "image_base64")
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	var tagFeas interface{}
	if raw, ok := rawBody["tag_feas"]; ok {
		if err = json.Unmarshal(raw, &tagFeas); err != nil {
			common.RespondError(c, common.CodeArgumentError, err.Error())
			return
		}
	}

	req := service.AddChunkRequest{
		DatasetID:         datasetID,
		DocumentID:        documentID,
		Content:           content,
		ImportantKeywords: importantKeywords,
		Questions:         questions,
		TagKwd:            tagKwd,
		TagFeas:           tagFeas,
		ImageBase64:       imageBase64,
	}

	// Validate synchronously so input/target errors reach the caller with their
	// coded error; only a valid request is dispatched to the background.
	if err := h.chunkService.PrecheckAddChunk(ctx, &req); err != nil {
		respondCodedError(c, err)
		return
	}

	// Pin the policy before writing so a missing dictionary cannot fail after insertion.
	ctx, err = compliance.WithOutputFilter(ctx)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}

	h.dispatchChunkWork(ctx, common.ChunkID(documentID, content), func(asyncCtx context.Context) {
		if _, err := h.chunkService.AddChunk(asyncCtx, &req); err != nil {
			common.Error("async add chunk failed", err,
				zap.String("dataset_id", datasetID),
				zap.String("document_id", documentID))
		}
	})

	// The write is queued, but the chunk identity is deterministic, so return
	// it with the acknowledgement. SDK/HTTP clients rely on data.chunk to track
	// the pending chunk by id; only the derived fields arrive later.
	common.RespondSuccess(c, map[string]interface{}{
		"status": "processing",
		"chunk":  service.PendingChunk(&req),
	}, chunkAsyncMessage)
}

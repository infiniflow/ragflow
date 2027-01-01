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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/utility"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"ragflow/internal/dao"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/service"
	"ragflow/internal/service/billing"
	"ragflow/internal/service/dataset"
	"ragflow/internal/service/document"
)

var IMG_BASE64_PREFIX = "data:image/png;base64,"

// documentServiceIface defines the DocumentService methods used by DocumentHandler.
type documentServiceIface interface {
	GetDocumentByID(ctx context.Context, id string) (*document.DocumentResponse, error)
	UpdateDocument(ctx context.Context, id string, req *document.UpdateDocumentRequest) (common.ErrorCode, error)
	DeleteDocument(ctx context.Context, id string) error
	DeleteDocuments(ctx context.Context, ids []string, deleteAll bool, datasetID string) (int, error)
	ParseDocuments(ctx context.Context, datasetID string, docIDs []string) ([]*service.ParseDocumentResponse, error)
	StopParseDocuments(ctx context.Context, datasetID string, docIDs []string) (map[string]interface{}, error)
	StopParseDocumentsAll(ctx context.Context, datasetID string, runStatuses []string) (map[string]interface{}, error)
	ListDocuments(ctx context.Context, page, pageSize int) ([]*document.DocumentResponse, int64, error)
	ListDocumentsByDatasetID(ctx context.Context, kbID, keywords string, page, pageSize int) ([]*entity.DocumentListItem, int64, error)
	ListDocumentsByDatasetIDWithOptions(ctx context.Context, opts dao.DocumentListOptions, page, pageSize int) ([]*entity.DocumentListItem, int64, error)
	ListSourceDirectories(ctx context.Context, kbID, parentPath string, accessScope *permission.QueryScope) ([]document.SourceDirectory, error)
	ListDocumentIDsByDatasetIDWithOptions(ctx context.Context, opts dao.DocumentListOptions) ([]string, error)
	GetDocumentFiltersByDatasetID(ctx context.Context, opts dao.DocumentListOptions) (map[string]interface{}, int64, error)
	FilterDocumentIDsByMetadataCondition(ctx context.Context, datasetID string, condition map[string]interface{}) ([]string, common.ErrorCode, error)
	GetMetadataByKBs(ctx context.Context, kbIDs []string) (map[string]interface{}, error)
	GetDocumentsByAuthorID(ctx context.Context, authorID, page, pageSize int) ([]*document.DocumentResponse, int64, error)
	GetThumbnails(ctx context.Context, docIDs []string) (map[string]string, error)
	GetDocumentImage(ctx context.Context, imageID string) ([]byte, error)
	GetDocumentImageForDocument(ctx context.Context, docID, imageID, chunkID string) ([]byte, error)
	GetDocumentThumbnail(ctx context.Context, docID string) ([]byte, error)
	GetMetadataSummary(ctx context.Context, kbID string, docIDs []string) (map[string]interface{}, error)
	GetDocumentMetadataByID(ctx context.Context, docID string) (map[string]interface{}, error)
	GetDocumentMetadataByIDs(ctx context.Context, kbID string, docIDs []string) (map[string]map[string]interface{}, error)
	GetDocumentArtifact(ctx context.Context, filename string) (*document.ArtifactResponse, error)
	GetDocumentPreview(ctx context.Context, docID string) (*document.DocumentPreview, error)
	UploadLocalDocuments(ctx context.Context, kb *entity.Knowledgebase, files []*multipart.FileHeader, parentPath string, parserConfigOverride map[string]interface{}, status string) ([]map[string]interface{}, []string)
	UploadWebDocument(ctx context.Context, kb *entity.Knowledgebase, name, url string) (map[string]interface{}, common.ErrorCode, error)
	UploadEmptyDocument(ctx context.Context, kb *entity.Knowledgebase, name string) (map[string]interface{}, common.ErrorCode, error)
	DownloadDocument(ctx context.Context, datasetID, docID string) (*document.DownloadDocumentResp, error)
	UpdateDatasetDocument(ctx context.Context, datasetID, documentID string, req *document.UpdateDatasetDocumentRequest, present map[string]bool) (*document.UpdateDatasetDocumentResponse, common.ErrorCode, error)
	ApplyDatasetParserConfig(ctx context.Context, datasetID string, parserConfigDefaults entity.JSONMap) (*document.ApplyDatasetParserConfigResponse, common.ErrorCode, error)
	BatchUpdateDocumentMetadatas(ctx context.Context, datasetID string, selector *document.MetadataSelector, updates []document.MetadataUpdate, deletes []document.MetadataDelete) (*document.BatchUpdateMetadatasResponse, common.ErrorCode, error)
	ListIngestionTasks(ctx context.Context, datasetID *string, page, pageSize int) ([]*entity.IngestionTask, error)
	IngestDocuments(ctx context.Context, datasetID string, docIDs []string) ([]*service.ParseDocumentResponse, error)
	StopIngestionTasks(ctx context.Context, tasks []string) ([]*entity.IngestionTask, error)
	Ingest(ctx context.Context, req *document.IngestDocumentRequest) (common.ErrorCode, error)
	RemoveIngestionTasks(ctx context.Context, tasks []string) ([]map[string]string, error)
	BatchUpdateDocumentStatus(ctx context.Context, datasetID, status string, DocumentIDs []string) (map[string]interface{}, common.ErrorCode, error)
	ResyncDataset(ctx context.Context, datasetID string, req *document.ResyncDatasetRequest) (*document.ResyncDatasetResponse, common.ErrorCode, error)
	HasActiveIngestionTasks(ctx context.Context, datasetID string) (bool, error)
}

type latestIngestionEventLookup interface {
	LatestIngestionEventsByPipelineLogIDs(ctx context.Context, pipelineLogIDs []string) (map[string]*service.IngestionEventItem, error)
}

// fileUploadIface defines the FileService upload methods used by DocumentHandler.
type fileUploadIface interface {
	UploadDocumentInfos(ctx context.Context, files []*multipart.FileHeader) ([]map[string]interface{}, common.ErrorCode, error)
	UploadDocumentInfoByURL(ctx context.Context, rawURL string) (map[string]interface{}, common.ErrorCode, error)
}

// DocumentHandler document handler
type DocumentHandler struct {
	documentService documentServiceIface
	datasetService  *dataset.DatasetService
	fileService     fileUploadIface
}

// NewDocumentHandler create document handler
func NewDocumentHandler(documentService documentServiceIface, datasetService *dataset.DatasetService, fileService fileUploadIface) *DocumentHandler {
	return &DocumentHandler{
		documentService: documentService,
		datasetService:  datasetService,
		fileService:     fileService,
	}
}

// GetDocumentByID get document by ID
// @Summary Get Document Info
// @Description Get document details by ID
// @Tags documents
// @Param id path int true "document ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/documents/{id} [get]
func (h *DocumentHandler) GetDocumentByID(c *gin.Context) {

	id := c.Param("id")
	if id == "" {
		common.RespondError(c, common.CodeBadRequest, "invalid document id")
		return
	}

	ctx := c.Request.Context()
	doc, err := h.documentService.GetDocumentByID(ctx, id)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			common.RespondError(c, common.CodeNotFound, "document not found")
		} else {
			jsonInternalError(c, err)
		}
		return
	}

	if err := service.CheckDocumentAccess(ctx, doc.ID, doc.KbID, permission.OperationRead); err != nil {
		respondPermissionError(c, err, false)
		return
	}

	common.RespondSuccess(c, doc, "")
}

// GetThumbnail Get thumbnails for documents.
func (h *DocumentHandler) GetThumbnail(c *gin.Context) {
	_, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}

	docIDs := parseThumbnailDocIDs(c)
	if len(docIDs) == 0 {
		common.RespondError(c, common.CodeArgumentError, `Lack of "Document ID"`)
		return
	}

	ctx := c.Request.Context()
	result, err := h.documentService.GetThumbnails(ctx, docIDs)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}

	common.RespondSuccess(c, result, "success")
}

func parseThumbnailDocIDs(c *gin.Context) []string {
	rawValues := c.QueryArray("doc_ids")
	seen := make(map[string]struct{}, len(rawValues))
	docIDs := make([]string, 0, len(rawValues))

	for _, raw := range rawValues {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		docIDs = append(docIDs, id)
	}

	return docIDs
}

// GetDocumentImage returns a document image from object storage.
func (h *DocumentHandler) GetDocumentImage(c *gin.Context) {
	_, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	imageID := c.Param("image_id")
	ctx := c.Request.Context()
	data, err := h.documentService.GetDocumentImage(ctx, imageID)
	if err != nil {
		common.RespondError(c, common.CodeDataError, "Image not found: "+err.Error())
		return
	}
	h.writeDocumentImage(c, data)
}

// GetDocumentImageForDocument serves image bytes only after checking the document's ownership of the image.
func (h *DocumentHandler) GetDocumentImageForDocument(c *gin.Context) {
	_, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	chunkID, scoped := c.GetQuery("chunk_id")
	if scoped && strings.TrimSpace(chunkID) == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, "chunk_id cannot be empty")
		return
	}
	data, err := h.documentService.GetDocumentImageForDocument(c.Request.Context(), c.Param("id"), c.Param("image_id"), chunkID)
	if scoped {
		if errors.Is(err, document.ErrDocumentImageNotFound) || err == nil && documentImageContentType(data) == "" {
			common.Respond(c, http.StatusNotFound, common.CodeNotFound, nil, "Image not found")
			return
		}
		if err != nil {
			common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, "Could not read image")
			return
		}
	}
	if err != nil {
		common.RespondError(c, common.CodeDataError, "Image not found: "+err.Error())
		return
	}
	h.writeDocumentImage(c, data)
}

// GetDocumentThumbnail resolves the thumbnail through authorized document metadata.
func (h *DocumentHandler) GetDocumentThumbnail(c *gin.Context) {
	data, err := h.documentService.GetDocumentThumbnail(c.Request.Context(), c.Param("id"))
	if err != nil {
		common.RespondError(c, common.CodeDataError, "Image not found: "+err.Error())
		return
	}
	h.writeDocumentImage(c, data)
}

func (h *DocumentHandler) writeDocumentImage(c *gin.Context, data []byte) {
	contentType := documentImageContentType(data)
	if contentType == "" {
		common.RespondError(c, common.CodeDataError, "Image not found.")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, contentType, data)
}

func documentImageContentType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(data) >= 3 && bytes.Equal(data[:3], []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	case bytes.HasPrefix(data, []byte("BM")):
		return "image/bmp"
	default:
		return ""
	}
}

func (h *DocumentHandler) GetDocumentArtifact(c *gin.Context) {
	_, code, msg := GetUser(c)
	if code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return
	}
	filename := c.Param("filename")
	ctx := c.Request.Context()
	artifact, err := h.documentService.GetDocumentArtifact(ctx, filename)
	if err != nil {
		switch {
		case errors.Is(err, document.ErrArtifactInvalidFilename),
			errors.Is(err, document.ErrArtifactInvalidFileType),
			errors.Is(err, document.ErrArtifactNotFound):
			common.RespondError(c, common.CodeDataError, err.Error())

		default:
			common.RespondError(c, common.CodeExceptionError, err.Error())
		}
		return
	}

	c.Header("Content-Type", artifact.ContentType)
	if artifact.ForceAttachment {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Disposition", "attachment")
	} else {
		c.Header("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, artifact.SafeFilename))
	}
	c.Data(http.StatusOK, artifact.ContentType, artifact.Data)
}

// GetDocumentPreview distinguishes missing and empty documents from backend failures
// and forces downloads for content that cannot be safely previewed inline.
func (h *DocumentHandler) GetDocumentPreview(c *gin.Context) {

	docID := c.Param("id")

	if docID == "" {
		common.RespondError(c, common.CodeParamError, "id is required")
		return
	}

	ctx := c.Request.Context()
	preview, err := h.documentService.GetDocumentPreview(ctx, docID)
	if err != nil {
		if respondFeatureDisabled(c, err) {
			return
		}
		switch {
		case errors.Is(err, document.ErrPreviewDocumentNotFound):
			common.RespondError(c, common.CodeDataError, "document not found")
		case errors.Is(err, document.ErrPreviewFileEmpty):
			common.RespondError(c, common.CodeDataError, "This file is empty.")
		default:
			// Surface storage failures as server errors with their cause.
			common.Error("GetDocumentPreview failed", err,
				zap.String("doc_id", docID), zap.String("user_id", permission.UserIDFromContext(ctx)))
			common.RespondError(c, common.CodeServerError, "Failed to load document preview: "+err.Error())
		}
		return
	}

	ext := utility.GetFileExtension(preview.FileName)
	// Use the shared preview-headers helper so that safe types get
	// Content-Disposition: inline with filename, while dangerous
	// types (HTML, SVG, XML) fall back to forced attachment with
	// nosniff.
	utility.SetPreviewFileResponseHeaders(c.Writer.Header(), preview.ContentType, ext, preview.FileName)

	c.Data(http.StatusOK, preview.ContentType, preview.Data)
}

// UpdateDocument update document
// @Summary Update Document
// @Description Update document info
// @Tags documents
// @Accept json
// @Produce json
// @Param id path int true "document ID"
// @Param request body document.UpdateDocumentRequest true "update info"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/documents/{id} [put]
func (h *DocumentHandler) UpdateDocument(c *gin.Context) {
	common.StartOperationLog(c, "update_dataset_document")
	defer common.FinishOperationLog(c)

	common.SetOperationResource(c, "document_id", c.Param("id"))
	id := c.Param("id")
	if id == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeParamError, nil, "invalid document id")
		return
	}

	ctx := c.Request.Context()
	doc, err := h.documentService.GetDocumentByID(ctx, id)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			common.Respond(c, http.StatusBadRequest, 1, nil, "document not found!")
		} else {
			jsonInternalError(c, err)
		}
		return
	}
	if err := service.CheckDocumentManage(ctx, doc.ID, doc.KbID, permission.OperationUpdate, permission.OperationUpdate); err != nil {
		respondPermissionError(c, err, false)
		return
	}

	var req document.UpdateDocumentRequest
	if err = c.ShouldBindJSON(&req); err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeDataError, nil, err.Error())
		return
	}

	if errorCode, err := h.documentService.UpdateDocument(ctx, id, &req); err != nil {
		if errorCode == common.CodeServerError {
			common.Respond(c, http.StatusInternalServerError, errorCode, nil, err.Error())
		} else {
			common.RespondError(c, errorCode, err.Error())
		}
		return
	}

	common.RespondSuccess(c, nil, "updated successfully")
}

// DeleteDocument delete document
// @Summary Delete Document
// @Description Delete specified document
// @Tags documents
// @Accept json
// @Produce json
// @Param id path int true "document ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/documents/{id} [delete]
func (h *DocumentHandler) DeleteDocument(c *gin.Context) {
	common.StartOperationLog(c, "delete_dataset_document")
	defer common.FinishOperationLog(c)

	common.SetOperationResource(c, "document_id", c.Param("id"))
	id := c.Param("id")
	if id == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeParamError, nil, "invalid document id")
		return
	}

	ctx := c.Request.Context()
	doc, err := h.documentService.GetDocumentByID(ctx, id)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			common.Respond(c, http.StatusBadRequest, 1, nil, "document not found!")
		} else {
			jsonInternalError(c, err)
		}
		return
	}
	if err := service.CheckDocumentAccess(ctx, doc.ID, doc.KbID, permission.OperationDeleteContent); err != nil {
		respondPermissionError(c, err, false)
		return
	}

	if err = h.documentService.DeleteDocument(ctx, id); err != nil {
		common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "deleted successfully")
}

// DeleteDocuments handles DELETE /api/v1/datasets/:dataset_id/documents
func (h *DocumentHandler) DeleteDocuments(c *gin.Context) {
	common.StartOperationLog(c, "delete_dataset_documents")
	defer common.FinishOperationLog(c)

	_, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}

	datasetID := c.Param("dataset_id")
	if datasetID == "" {
		common.RespondError(c, common.CodeArgumentError, "dataset_id is required")
		return
	}

	bodyBytes, _, err := parseJSONRequestObject(c)
	if err != nil {
		return
	}

	var req struct {
		IDs       *[]string `json:"ids"`
		DeleteAll bool      `json:"delete_all,omitempty"`
	}
	if err = json.Unmarshal(bodyBytes, &req); err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}

	// Mirror pydantic's DeleteDocumentReq duplicate detection.
	common.SetOperationResource(c, "delete_all", req.DeleteAll)
	if req.IDs != nil {
		common.SetOperationResource(c, "ids", *req.IDs)

		seen := make(map[string]int, len(*req.IDs))
		duplicates := make([]string, 0)
		for _, id := range *req.IDs {
			seen[id]++
			if seen[id] == 2 {
				duplicates = append(duplicates, id)
			}
		}
		if len(duplicates) > 0 {
			common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("field: <ids> - message: <duplicate ids: '%s'> - value: <%s>", strings.Join(duplicates, ", "), string(bodyBytes)))
			return
		}
	}

	var ids []string
	if req.IDs != nil {
		ids = *req.IDs
	}
	if len(ids) > 0 && req.DeleteAll {
		common.RespondError(c, common.CodeDataError, "should not provide both ids and delete_all")
		return
	}
	if len(ids) == 0 && !req.DeleteAll {
		common.RespondError(c, common.CodeDataError, "should either provide doc ids or set delete_all(true)")
		return
	}

	ctx := c.Request.Context()
	deleted, err := h.documentService.DeleteDocuments(ctx, ids, req.DeleteAll, datasetID)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}

	common.RespondSuccess(c, map[string]interface{}{"deleted": deleted}, "success")
}

// BatchUpdateDocumentStatus Batch update status of documents within a dataset.
func (h *DocumentHandler) BatchUpdateDocumentStatus(c *gin.Context) {
	common.StartOperationLog(c, "update_dataset_document_status")
	defer common.FinishOperationLog(c)

	_, code, errorMessage := GetUser(c)
	if code != common.CodeSuccess {
		common.RespondError(c, code, errorMessage)
		return
	}

	ctx := c.Request.Context()
	if permission.UserIDFromContext(ctx) == "" {
		common.RespondError(c, common.CodeArgumentError, "invalid user id")
		return
	}

	datasetID := strings.TrimSpace(c.Param("dataset_id"))
	if datasetID == "" {
		common.RespondError(c, common.CodeArgumentError, "dataset_id is required")
		return
	}

	var req struct {
		DocumentIDs []interface{} `json:"doc_ids"`
		Status      interface{}   `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}

	if req.DocumentIDs == nil || len(req.DocumentIDs) == 0 {
		common.RespondError(c, common.CodeArgumentError, `"doc_ids" must be a non-empty list.`)
		return
	}
	documentIDs := make([]string, 0, len(req.DocumentIDs))
	for _, rawDocID := range req.DocumentIDs {
		docID, ok := rawDocID.(string)
		if !ok || strings.TrimSpace(docID) == "" {
			common.RespondError(c, common.CodeArgumentError, `"doc_ids" must contain non-empty document IDs.`)
			return
		}
		documentIDs = append(documentIDs, docID)
	}

	common.SetOperationResource(c, "doc_ids", documentIDs)
	status := "-1"
	if req.Status != nil {
		status = fmt.Sprint(req.Status)
	}
	if status != "0" && status != "1" {
		common.RespondError(c, common.CodeArgumentError, fmt.Sprintf(`"Status" must be either 0 or 1:%s!`, status))
		return
	}

	result, code, err := h.documentService.BatchUpdateDocumentStatus(ctx, datasetID, status, documentIDs)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, result, "success")
}

// ResyncDataset re-runs ingestion for every document of a dataset, rebuilding
// its chunks in the document engine.
func (h *DocumentHandler) ResyncDataset(c *gin.Context) {
	common.StartOperationLog(c, "resync_dataset_index")
	defer common.FinishOperationLog(c)

	_, code, errorMessage := GetUser(c)
	if code != common.CodeSuccess {
		common.RespondError(c, code, errorMessage)
		return
	}

	ctx := c.Request.Context()
	if permission.UserIDFromContext(ctx) == "" {
		common.RespondError(c, common.CodeArgumentError, "invalid user id")
		return
	}

	datasetID := strings.TrimSpace(c.Param("dataset_id"))
	if datasetID == "" {
		common.RespondError(c, common.CodeArgumentError, "dataset_id is required")
		return
	}
	common.SetOperationResource(c, "dataset_id", datasetID)

	var req document.ResyncDatasetRequest
	// Bind unconditionally: a chunked request reports ContentLength -1, and
	// skipping the body there would turn a dry run into a real rebuild.
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}

	result, code, err := h.documentService.ResyncDataset(ctx, datasetID, &req)
	if err != nil {
		// A rebuild that enqueued nothing still read the dataset and counted
		// what it authorized and failed; the error envelope carries those counts
		// in detail so the caller can see how far it got.
		if result != nil {
			common.RespondError(c, code, err.Error(), common.ResponseOptions{Detail: result})
			return
		}
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, result, "success")
}

// ListDocuments document list
// ListDatasetDirectories lists the source folders directly under parent_path, so
// the dataset page can browse a zero-copy source's structure.
func (h *DocumentHandler) ListDatasetDirectories(c *gin.Context) {
	datasetID := c.Param("dataset_id")
	ctx := c.Request.Context()
	accessScope, err := documentReadAccessScope(ctx, datasetID)
	if err != nil {
		respondPermissionError(c, err, false)
		return
	}
	folders, err := h.documentService.ListSourceDirectories(ctx, datasetID, c.Query("parent_path"), &accessScope)
	if err != nil {
		common.RespondError(c, common.CodeServerError, "failed to list source folders: "+err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"folders": folders}, "success")
}

func (h *DocumentHandler) ListDocuments(c *gin.Context) {

	datasetID := c.Param("dataset_id")
	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	if orderby := c.Query("orderby"); orderby != "" {
		switch orderby {
		case "create_time", "update_time", "name":
		default:
			common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("invalid orderby field: %s", orderby))
			return
		}
	}

	ctx := c.Request.Context()
	accessScope, invalidPermissionFilter, err := documentReadAccessScopeForRequest(ctx, c, datasetID)
	if err != nil {
		if invalidPermissionFilter {
			common.RespondError(c, common.CodeArgumentError, err.Error())
			return
		}
		respondPermissionError(c, err, false)
		return
	}

	opts, errMsg := parseDocumentListOptions(c, datasetID)
	if errMsg != "" {
		common.RespondError(c, common.CodeDataError, errMsg)
		return
	}

	if c.Query("type") == "filter" {
		filterScope, err := documentReadAccessScope(ctx, datasetID)
		if err != nil {
			respondPermissionError(c, err, false)
			return
		}
		filterOpts := opts
		filterOpts.AccessScope = &filterScope
		filterOpts, errMsg = h.applyDocumentMetadataFilter(c, filterOpts)
		if errMsg != "" {
			common.RespondError(c, common.CodeDataError, errMsg)
			return
		}
		filters, total, err := h.documentService.GetDocumentFiltersByDatasetID(ctx, filterOpts)
		if err != nil {
			common.RespondError(c, common.CodeExceptionError, "failed to get document filters: "+err.Error())
			return
		}
		common.RespondSuccess(c, gin.H{"total": total, "filter": filters}, "success")
		return
	}
	opts.AccessScope = &accessScope
	opts, errMsg = h.applyDocumentMetadataFilter(c, opts)
	if errMsg != "" {
		common.RespondError(c, common.CodeDataError, errMsg)
		return
	}

	// Use kbID to filter documents.
	// Note: create_time_from / create_time_to are applied post-query (not at DB level)
	// so that total reflects the unfiltered count.
	documents, total, err := h.documentService.ListDocumentsByDatasetIDWithOptions(ctx, opts, page, pageSize)
	if err != nil {
		common.RespondError(c, 1, "failed to get documents: "+err.Error())
		return
	}

	ownershipError, err := h.documentListOwnershipError(ctx, c, opts)
	if err != nil {
		respondPermissionError(c, err, false)
		return
	}
	if ownershipError != "" {
		common.RespondError(c, common.CodeDataError, ownershipError)
		return
	}

	docs := make([]map[string]interface{}, 0, len(documents))
	operatorPermissions, permissionErr := documentOperatorPermissions(ctx, documents)
	if permissionErr != nil {
		common.RespondError(c, common.CodeServerError, "failed to resolve document permissions: "+permissionErr.Error())
		return
	}
	runIDs := make([]string, 0, len(documents))
	for _, doc := range documents {
		if doc != nil && doc.PipelineLogID != nil && *doc.PipelineLogID != "" {
			runIDs = append(runIDs, *doc.PipelineLogID)
		}
	}
	latestEventsByRun := map[string]*service.IngestionEventItem{}
	if lookup, ok := h.documentService.(latestIngestionEventLookup); ok && len(runIDs) > 0 {
		var lookupErr error
		latestEventsByRun, lookupErr = lookup.LatestIngestionEventsByPipelineLogIDs(ctx, runIDs)
		if lookupErr != nil {
			common.Warn("failed to load latest ingestion events for document list", zap.Error(lookupErr))
			latestEventsByRun = map[string]*service.IngestionEventItem{}
		}
	}
	// Apply the post-query time filters first, then read metadata for the
	// surviving documents in a single batch instead of one query per document.
	eligibleDocs := make([]*entity.DocumentListItem, 0, len(documents))
	docIDs := make([]string, 0, len(documents))
	for _, doc := range documents {
		if opts.CreateTimeFrom > 0 && doc.CreateTime != nil && *doc.CreateTime < opts.CreateTimeFrom {
			continue
		}
		if opts.CreateTimeTo > 0 && doc.CreateTime != nil && *doc.CreateTime > opts.CreateTimeTo {
			continue
		}
		eligibleDocs = append(eligibleDocs, doc)
		if doc != nil {
			docIDs = append(docIDs, doc.ID)
		}
	}
	var metaByDoc map[string]map[string]interface{}
	if len(docIDs) > 0 {
		metaByDoc, _ = h.documentService.GetDocumentMetadataByIDs(ctx, datasetID, docIDs)
	}
	for _, doc := range eligibleDocs {
		metaFields := metaByDoc[doc.ID]
		if metaFields == nil {
			metaFields = make(map[string]interface{})
		}

		var latestEvent *service.IngestionEventItem
		if doc.PipelineLogID != nil {
			latestEvent = latestEventsByRun[*doc.PipelineLogID]
		}
		item := mapDocumentListItem(doc, metaFields, latestEvent)
		item["operator_permission"] = operatorPermissions[doc.ID]
		docs = append(docs, item)
	}

	hasActiveTasks, err := h.documentService.HasActiveIngestionTasks(ctx, datasetID)
	if err != nil {
		common.Warn("failed to check active ingestion tasks", zap.Error(err))
		// Keep polling when the authoritative dataset-wide check is unavailable;
		// otherwise an active task on another page could be missed.
		hasActiveTasks = true
	}
	common.RespondSuccess(c, gin.H{"total": total, "docs": docs, "has_active_tasks": hasActiveTasks}, "success")
}

func documentReadAccessScopeForRequest(ctx context.Context, c *gin.Context, datasetID string) (permission.QueryScope, bool, error) {
	permissionFilter, err := parsePermissionFilter(c)
	if err != nil {
		return permission.QueryScope{}, true, err
	}
	scope, err := documentReadAccessScopeWithPermissionFilter(ctx, datasetID, permissionFilter)
	return scope, false, err
}

func (h *DocumentHandler) documentListOwnershipError(ctx context.Context, c *gin.Context, opts dao.DocumentListOptions) (string, error) {
	if c.Query("id") == "" && opts.Name == "" {
		return "", nil
	}
	readScope, err := documentReadAccessScope(ctx, opts.KbID)
	if err != nil {
		return "", err
	}
	opts.AccessScope = &readScope

	if docID := c.Query("id"); docID != "" {
		idOpts := opts
		idOpts.DocIDs = []string{docID}
		idOpts.Name = ""
		_, total, err := h.documentService.ListDocumentsByDatasetIDWithOptions(ctx, idOpts, 1, 1)
		if err == nil && total == 0 {
			return fmt.Sprintf("you don't own the document %s", docID), nil
		}
	}
	if opts.Name != "" {
		nameOpts := opts
		nameOpts.DocIDs = nil
		nameOpts.DocIDFilterApplied = false
		_, total, err := h.documentService.ListDocumentsByDatasetIDWithOptions(ctx, nameOpts, 1, 1)
		if err == nil && total == 0 {
			return fmt.Sprintf("you don't own the document %s", opts.Name), nil
		}
	}
	return "", nil
}

func documentReadAccessScope(ctx context.Context, datasetID string) (permission.QueryScope, error) {
	return documentReadAccessScopeWithPermissionFilter(ctx, datasetID, 0)
}

func documentReadAccessScopeWithPermissionFilter(ctx context.Context, datasetID string, permissionFilter int32) (permission.QueryScope, error) {
	checker := permission.NewDatabaseChecker(dao.DB)
	datasetRef := permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}
	if err := checker.CheckResource(ctx, datasetRef, permission.OperationRead); err != nil {
		return permission.QueryScope{}, err
	}
	return checker.QueryScope(ctx, permission.ScopeQuery{
		Kind:             permission.ResourceKindDocument,
		Parent:           datasetRef,
		Operation:        permission.OperationRead,
		PermissionFilter: permissionFilter,
	})
}

func parseDocumentListOptions(c *gin.Context, datasetID string) (dao.DocumentListOptions, string) {
	opts := dao.DocumentListOptions{
		KbID:     datasetID,
		Keywords: c.Query("keywords"),
		OrderBy:  c.DefaultQuery("orderby", "create_time"),
		Desc:     strings.ToLower(strings.TrimSpace(c.DefaultQuery("desc", "true"))) != "false",
		Suffixes: queryValues(c, "suffix"),
		Types:    queryValues(c, "types"),
	}

	opts.RunStatuses = normalizeRunStatusFilter(queryValues(c, "run", "run_status", "ingestion_status"))
	if len(queryValues(c, "run", "run_status", "ingestion_status")) > 0 && len(opts.RunStatuses) == 0 {
		return opts, fmt.Sprintf("Invalid filter run status conditions: %s", strings.Join(invalidRunStatuses(queryValues(c, "run", "run_status", "ingestion_status")), ", "))
	}

	if parentPath, ok := c.GetQuery("parent_path"); ok {
		trimmed := strings.Trim(strings.TrimSpace(parentPath), "/")
		opts.ParentPath = &trimmed
	}
	opts.Name = c.Query("name")
	docID := c.Query("id")
	docIDs := queryValues(c, "ids")
	if docID != "" && len(docIDs) > 0 {
		return opts, fmt.Sprintf("should not provide both 'id':%s and 'ids'%v", docID, docIDs)
	}
	if docID != "" {
		opts.DocIDs = []string{docID}
		opts.DocIDFilterApplied = true
	} else if len(docIDs) > 0 {
		opts.DocIDs = docIDs
		opts.DocIDFilterApplied = true
	}

	if v := c.Query("create_time_from"); v != "" {
		createTimeFrom, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return opts, "create_time_from must be an integer"
		}
		opts.CreateTimeFrom = createTimeFrom
	}
	if v := c.Query("create_time_to"); v != "" {
		createTimeTo, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return opts, "create_time_to must be an integer"
		}
		opts.CreateTimeTo = createTimeTo
	}

	return opts, ""
}

// applyDocumentMetadataFilter intersects metadata matches with the existing document scope.
func (h *DocumentHandler) applyDocumentMetadataFilter(c *gin.Context, opts dao.DocumentListOptions) (dao.DocumentListOptions, string) {
	condition, errMsg := parseMetadataCondition(c.Query("metadata_condition"))
	if errMsg != "" {
		return opts, errMsg
	}

	metadata, err := parseMetadataQuery(c.Request.URL.Query())
	if err != nil {
		return opts, err.Error()
	}
	returnEmptyMetadata := strings.ToLower(strings.TrimSpace(c.Query("return_empty_metadata"))) == "true"
	ctx := c.Request.Context()

	if condition != nil && !returnEmptyMetadata {
		if opts, errMsg = h.narrowByMetadataCondition(ctx, opts, condition); errMsg != "" {
			return opts, errMsg
		}
	}
	if !returnEmptyMetadata && len(metadata) == 0 {
		return opts, ""
	}

	candidateIDs, err := h.documentService.ListDocumentIDsByDatasetIDWithOptions(ctx, opts)
	if err != nil {
		return opts, "failed to get documents: " + err.Error()
	}

	metadataByKey, err := h.documentService.GetMetadataByKBs(ctx, []string{opts.KbID})
	if err != nil {
		return opts, err.Error()
	}

	opts.DocIDs = matchDocumentIDsByMetadata(candidateIDs, metadataByKey, metadata, returnEmptyMetadata)
	opts.DocIDFilterApplied = true
	return opts, ""
}

// parseMetadataCondition validates that metadata_condition, when provided, is a
// JSON object. It returns nil when the request does not filter by a condition.
func parseMetadataCondition(raw string) (map[string]interface{}, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ""
	}
	var mc interface{}
	if err := json.Unmarshal([]byte(raw), &mc); err != nil {
		return nil, fmt.Sprintf("metadata_condition must be valid JSON: %s.", raw)
	}
	condition, ok := mc.(map[string]interface{})
	if !ok {
		return nil, "metadata_condition must be an object."
	}

	// Only {} and a null or empty conditions list mean no filter. The service
	// rejects a condition that has nothing to evaluate.
	conditions, hasConditions := condition["conditions"]
	list, isList := conditions.([]interface{})
	if len(condition) == 0 || (hasConditions && conditions == nil) || (isList && len(list) == 0) {
		return nil, ""
	}
	return condition, ""
}

// narrowByMetadataCondition intersects the documents that match condition with
// the requested IDs.
func (h *DocumentHandler) narrowByMetadataCondition(ctx context.Context, opts dao.DocumentListOptions, condition map[string]interface{}) (dao.DocumentListOptions, string) {
	conditionIDs, _, err := h.documentService.FilterDocumentIDsByMetadataCondition(ctx, opts.KbID, condition)
	if err != nil {
		return opts, err.Error()
	}
	// nil means that every document matches, an empty list that none does.
	if conditionIDs == nil {
		return opts, ""
	}
	if opts.DocIDFilterApplied {
		requestedIDs := stringSet(opts.DocIDs)
		conditionIDs = slices.DeleteFunc(conditionIDs, func(id string) bool { return !requestedIDs[id] })
	}
	opts.DocIDs = conditionIDs
	opts.DocIDFilterApplied = true
	return opts, ""
}

// matchDocumentIDsByMetadata returns the candidates that have one of the wanted
// values for every key, or those without metadata when returnEmptyMetadata is set.
func matchDocumentIDsByMetadata(candidateIDs []string, metadataByKey map[string]interface{}, metadata map[string][]string, returnEmptyMetadata bool) []string {
	candidateSet := stringSet(candidateIDs)
	docIDsWithMetadata := map[string]bool{}
	matchedIDs := map[string]bool{}
	firstMetadataKey := true
	for key, values := range metadata {
		valueMatches := map[string]bool{}
		rawValues, _ := metadataByKey[key].(map[string][]string)
		for _, value := range values {
			for _, docID := range rawValues[value] {
				valueMatches[docID] = true
				docIDsWithMetadata[docID] = true
			}
		}
		if firstMetadataKey {
			matchedIDs = valueMatches
			firstMetadataKey = false
		} else {
			matchedIDs = intersectStringSets(matchedIDs, valueMatches)
		}
	}
	if returnEmptyMetadata {
		for _, rawValue := range metadataByKey {
			values, _ := rawValue.(map[string][]string)
			for _, docIDs := range values {
				for _, docID := range docIDs {
					docIDsWithMetadata[docID] = true
				}
			}
		}
	}

	filteredIDs := make([]string, 0)
	if returnEmptyMetadata {
		for _, docID := range candidateIDs {
			if !docIDsWithMetadata[docID] {
				filteredIDs = append(filteredIDs, docID)
			}
		}
	} else {
		for docID := range matchedIDs {
			if candidateSet[docID] {
				filteredIDs = append(filteredIDs, docID)
			}
		}
	}

	return filteredIDs
}

func parseMetadataQuery(values url.Values) (map[string][]string, error) {
	metadata := map[string][]string{}
	if raw := strings.TrimSpace(values.Get("metadata")); raw != "" {
		var parsed map[string]interface{}
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			return nil, fmt.Errorf("metadata must be valid JSON")
		}
		for key, value := range parsed {
			for _, item := range interfaceToStringSlice(value) {
				metadata[key] = append(metadata[key], item)
			}
		}
	}

	for key, vals := range values {
		if !strings.HasPrefix(key, "metadata[") || !strings.HasSuffix(key, "]") {
			continue
		}
		name := strings.TrimPrefix(key, "metadata[")
		if end := strings.Index(name, "]"); end >= 0 {
			name = name[:end]
		}
		if name == "" || name == "empty_metadata" {
			continue
		}
		for _, value := range vals {
			for _, item := range interfaceToStringSlice(value) {
				metadata[name] = append(metadata[name], item)
			}
		}
	}
	return metadata, nil
}

func interfaceToStringSlice(value interface{}) []string {
	switch typed := value.(type) {
	case []interface{}:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if item == nil {
				continue
			}
			if s := strings.TrimSpace(fmt.Sprintf("%v", item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		return []string{strings.TrimSpace(typed)}
	default:
		if value == nil {
			return nil
		}
		return []string{fmt.Sprintf("%v", value)}
	}
}

func stringSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		out[value] = true
	}
	return out
}

func intersectStringSets(left, right map[string]bool) map[string]bool {
	out := make(map[string]bool)
	for value := range left {
		if right[value] {
			out[value] = true
		}
	}
	return out
}

func queryValues(c *gin.Context, names ...string) []string {
	values := make([]string, 0)
	for _, name := range names {
		values = append(values, c.QueryArray(name)...)
		values = append(values, c.QueryArray(name+"[]")...)
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

var runStatusMap = map[string]string{
	"UNSTART":   "UNSTART",
	"CREATED":   common.CREATED,
	"SCHEDULED": common.SCHEDULED,
	"RUNNING":   common.RUNNING,
	"STOPPING":  common.STOPPING,
	"STOPPED":   common.STOPPED,
	"COMPLETED": common.COMPLETED,
	"FAILED":    common.FAILED,
}

func normalizeRunStatusFilter(statuses []string) []string {
	if len(statuses) == 0 {
		return nil
	}
	out := make([]string, 0, len(statuses))
	for _, status := range statuses {
		normalized, ok := runStatusMap[strings.ToUpper(strings.TrimSpace(status))]
		if !ok {
			return nil
		}
		out = append(out, normalized)
	}
	return out
}

// invalidRunStatuses returns the raw filter values that do not map to a valid
// run status.
func invalidRunStatuses(statuses []string) []string {
	invalid := make([]string, 0)
	for _, status := range statuses {
		if _, ok := runStatusMap[strings.ToUpper(strings.TrimSpace(status))]; !ok {
			invalid = append(invalid, status)
		}
	}
	return invalid
}

func (h *DocumentHandler) UploadDocuments(c *gin.Context) {
	common.StartOperationLog(c, "upload_dataset_documents")
	defer common.FinishOperationLog(c)
	defer cleanupMultipartForm(c)

	ctx := c.Request.Context()
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		common.RespondError(c, common.CodeUnauthorized, permission.ErrUnauthenticated.Error())
		return
	}
	datasetID := c.Param("dataset_id")
	uploadType := strings.ToLower(c.DefaultQuery("type", "local"))

	kb, err := h.datasetService.GetKnowledgebaseByID(ctx, datasetID)
	if err != nil || kb == nil {
		common.RespondError(c, common.CodeDataError, fmt.Sprintf("Can't find the dataset with ID %s!", datasetID))
		return
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: kb.ID}, permission.OperationUpdate); err != nil {
		respondPermissionError(c, err, false)
		return
	}

	switch uploadType {
	case "web":
		h.uploadWebDocument(c, kb)
	case "empty":
		h.uploadEmptyDocument(c, kb)
	case "local":
		h.uploadLocalDocuments(c, kb)
	default:
		common.RespondError(c, common.CodeArgumentError, `"type" must be one of "local", "web", or "empty".`)
	}
}

func (h *DocumentHandler) uploadLocalDocuments(c *gin.Context, kb *entity.Knowledgebase) {
	defer cleanupMultipartForm(c)

	userID := permission.UserIDFromContext(c.Request.Context())
	if userID == "" {
		common.RespondError(c, common.CodeUnauthorized, permission.ErrUnauthenticated.Error())
		return
	}
	form, err := c.MultipartForm()
	if err != nil || form == nil || len(form.File["file"]) == 0 {
		common.RespondError(c, common.CodeArgumentError, "No file part!")
		return
	}
	files := form.File["file"]
	var totalSize int64
	for _, fh := range files {
		if fh != nil {
			totalSize += fh.Size
		}
	}
	if !billingEnforceStorage(c, activeRequestTenantID(c, userID), totalSize) {
		return
	}
	for _, fh := range files {
		if fh == nil || fh.Filename == "" {
			common.RespondError(c, common.CodeArgumentError, "No file selected!")
			return
		}
		if err := common.ValidateNameRunes(fh.Filename, common.NameLimit255); err != nil {
			common.RespondError(c, common.CodeArgumentError, "File name must be at most 255 characters.")
			return
		}
	}

	// Optional parser_config override — only the allow-listed table column keys.
	// Ignore malformed or non-object input here instead of failing the whole upload.
	var override map[string]interface{}
	if raw := strings.TrimSpace(c.PostForm("parser_config")); raw != "" {
		var parsed map[string]interface{}
		if err = json.Unmarshal([]byte(raw), &parsed); err == nil && parsed != nil {
			override = map[string]interface{}{}
			for _, k := range []string{"table_column_mode", "table_column_roles"} {
				if v, ok := parsed[k]; ok {
					override[k] = v
				}
			}
			if len(override) == 0 {
				override = nil
			}
		}
	}
	// Optional creation status: "0" (disabled) or "1" (enabled, the default). A
	// caller that never sets it keeps the old behaviour; a caller that sets it to
	// anything else is refused here rather than stored, because the column is a flag
	// other components read, and a third value would be treated as "enabled" by every
	// existing comparison while looking disabled in the row. GetPostForm
	// distinguishes an omitted field (defaults to enabled) from an explicitly
	// blank one: a staging caller that sends status= should not silently get an
	// enabled upload it asked to keep quarantined.
	status := ""
	if raw, ok := c.GetPostForm("status"); ok {
		switch strings.TrimSpace(raw) {
		case "0", "1":
			status = strings.TrimSpace(raw)
		default:
			common.RespondError(c, common.CodeArgumentError, `"status" must be "0" or "1".`)
			return
		}
	}
	autoParse, ok := parseAutoParseFlag(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	data, errMsgs := h.documentService.UploadLocalDocuments(ctx, kb, files, c.PostForm("parent_path"), override, status)
	if len(data) == 0 {
		if len(errMsgs) > 0 {
			common.RespondError(c, common.CodeServerError, strings.Join(errMsgs, "\n"))
		} else {
			common.RespondError(c, common.CodeDataError, "There seems to be an issue with your file format. please verify it is correct and not corrupted.")
		}
		return
	}

	ids := make([]string, 0, len(data))
	for _, record := range data {
		if id, ok := record["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	common.SetOperationResource(c, "result_ids", ids)
	if autoParse && len(ids) > 0 {
		errMsgs = append(errMsgs, h.triggerAutoParse(ctx, kb.ID, ids, data)...)
	}
	if !strings.EqualFold(c.Query("return_raw_files"), "true") {
		mapped := make([]map[string]interface{}, len(data))
		for i, d := range data {
			mapped[i] = mapDocKeysWithRunStatus(d)
		}
		data = mapped
	}
	if len(errMsgs) > 0 {
		common.Respond(c, http.StatusOK, common.CodeServerError, data, strings.Join(errMsgs, "\n"))
		return
	}
	common.RespondSuccessList(c, data, "success")
}

func (h *DocumentHandler) uploadEmptyDocument(c *gin.Context, kb *entity.Knowledgebase) {
	var req struct {
		Name string `json:"name"`
	}
	// An empty body is valid (falls through to the name-required check below);
	// a non-empty but malformed body should report the syntax error, not a
	// misleading "File name can't be empty."
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid JSON body: "+err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		common.RespondError(c, common.CodeArgumentError, "File name can't be empty.")
		return
	}
	if err := common.ValidateNameRunes(name, common.NameLimit255); err != nil {
		common.RespondError(c, common.CodeArgumentError, "File name must be at most 255 characters.")
		return
	}
	ctx := c.Request.Context()
	data, code, err := h.documentService.UploadEmptyDocument(ctx, kb, name)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	if id, ok := data["id"].(string); ok {
		common.SetOperationResource(c, "document_id", id)
	}
	common.RespondSuccess(c, mapDocKeysWithRunStatus(data), "success")
}

func parseAutoParseFlag(c *gin.Context) (bool, bool) {
	raw, ok := c.GetPostForm("auto_parse")
	if !ok {
		raw, ok = c.GetQuery("auto_parse")
	}
	if !ok {
		return false, true
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, `"auto_parse" must be a boolean.`)
		return false, false
	}
	return parsed, true
}

func (h *DocumentHandler) triggerAutoParse(ctx context.Context, kbID string, ids []string, records []map[string]interface{}) []string {
	parseResults, parseErr := h.documentService.IngestDocuments(ctx, kbID, ids)
	if parseErr != nil {
		return []string{"auto_parse failed: " + parseErr.Error()}
	}
	var errMsgs []string
	queuedIDs := make(map[string]bool, len(ids))
	if len(parseResults) == 0 {
		for _, id := range ids {
			queuedIDs[id] = true
		}
	} else {
		for _, r := range parseResults {
			if r == nil {
				continue
			}
			if strings.HasPrefix(r.Result, "task_id:") {
				queuedIDs[r.DocumentID] = true
			} else if r.Result != "" {
				errMsgs = append(errMsgs, fmt.Sprintf("auto_parse failed for %s: %s", r.DocumentID, r.Result))
			}
		}
	}
	for _, record := range records {
		id, ok := record["id"].(string)
		if !ok || !queuedIDs[id] {
			continue
		}
		if doc, err := h.documentService.GetDocumentByID(ctx, id); err == nil && doc != nil && doc.IngestionStatus != "" {
			record["ingestion_status"] = doc.IngestionStatus
			continue
		}
		curStatus, _ := record["ingestion_status"].(string)
		if curStatus == "" || curStatus == "UNSTART" {
			record["ingestion_status"] = "RUNNING"
		}
	}
	return errMsgs
}

func (h *DocumentHandler) uploadWebDocument(c *gin.Context, kb *entity.Knowledgebase) {
	autoParse, ok := parseAutoParseFlag(c)
	if !ok {
		return
	}
	name := strings.TrimSpace(c.PostForm("name"))
	rawURL := c.PostForm("url")
	if name == "" {
		common.RespondError(c, common.CodeArgumentError, `Lack of "name"`)
		return
	}
	if rawURL == "" {
		common.RespondError(c, common.CodeArgumentError, `Lack of "url"`)
		return
	}
	if err := common.ValidateNameRunes(name, common.NameLimit255); err != nil {
		common.RespondError(c, common.CodeArgumentError, "File name must be at most 255 characters.")
		return
	}
	if !isValidHTTPURL(rawURL) {
		common.RespondError(c, common.CodeArgumentError, "The URL format is invalid")
		return
	}
	ctx := c.Request.Context()
	data, code, err := h.documentService.UploadWebDocument(ctx, kb, name, rawURL)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	if id, ok := data["id"].(string); ok {
		common.SetOperationResource(c, "document_id", id)
		if autoParse && id != "" {
			if parseErrs := h.triggerAutoParse(ctx, kb.ID, []string{id}, []map[string]interface{}{data}); len(parseErrs) > 0 {
				common.Respond(c, http.StatusOK, common.CodeServerError, mapDocKeysWithRunStatus(data), strings.Join(parseErrs, "\n"))
				return
			}
		}
	}
	common.RespondSuccess(c, mapDocKeysWithRunStatus(data), "success")
}

// mapDocKeysWithRunStatus renames a freshly-created document's raw keys to the
// public response shape (chunk_num→chunk_count, token_num→token_count,
// kb_id→dataset_id) and sets ingestion_status to UNSTART.
func mapDocKeysWithRunStatus(raw map[string]interface{}) map[string]interface{} {
	ingestionStatus := "UNSTART"
	if s, ok := raw["ingestion_status"].(string); ok && s != "" {
		ingestionStatus = s
	}
	out := map[string]interface{}{
		"chunk_count":      raw["chunk_num"],
		"token_count":      raw["token_num"],
		"dataset_id":       raw["kb_id"],
		"parser_id":        raw["parser_id"],
		"ingestion_status": ingestionStatus,
	}
	for _, k := range []string{"id", "name", "type", "size", "suffix", "source_type", "created_by", "parser_config", "location", "pipeline_id", "content_hash"} {
		if v, ok := raw[k]; ok {
			out[k] = v
		}
	}
	return out
}

// isValidHTTPURL reports whether raw is a valid http or https URL with a non-empty host.
func isValidHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// DownloadDocument checks dataset ownership and read access before fetching file bytes,
// keeping inaccessible documents indistinguishable from missing ones.
func (h *DocumentHandler) DownloadDocument(c *gin.Context) {
	user, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}

	datasetID := c.Param("dataset_id")
	docID := c.Param("document_id")

	if docID == "" {
		common.RespondError(c, common.CodeDataError, "Specify document_id please.")
		return
	}
	if datasetID == "" {
		common.RespondError(c, common.CodeDataError, fmt.Sprintf("The dataset not own the document %s.", docID))
		return
	}
	ctx := c.Request.Context()
	// Authorize the caller before serving file bytes. Answer exactly like the
	// missing-document case so document existence is not leaked.
	doc, err := h.documentService.GetDocumentByID(ctx, docID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			common.RespondError(c, common.CodeNotFound, "Resource not found")
			return
		}
		common.Error("DownloadDocument failed to load document", err,
			zap.String("dataset_id", datasetID), zap.String("document_id", docID), zap.String("user_id", user.ID))
		common.RespondError(c, common.CodeServerError, "Failed to download document")
		return
	}
	if doc == nil || doc.KbID != datasetID {
		common.RespondError(c, common.CodeNotFound, "Resource not found")
		return
	}
	if err := service.CheckDocumentAccess(ctx, doc.ID, doc.KbID, permission.OperationRead); err != nil {
		respondPermissionError(c, err, true)
		return
	}
	res, err := h.documentService.DownloadDocument(ctx, datasetID, docID)

	if err != nil {
		if errors.Is(err, document.ErrDocumentNotFound) {
			common.RespondError(c, common.CodeNotFound, "Resource not found")
			return
		}
		common.Error("DownloadDocument failed", err,
			zap.String("dataset_id", datasetID), zap.String("document_id", docID), zap.String("user_id", user.ID))
		common.RespondError(c, common.CodeServerError, "Failed to download document: "+err.Error())
		return
	}

	c.Header("Content-Type", res.ContentType)
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, res.FileName))
	c.Data(http.StatusOK, res.ContentType, res.Data)
}

func mapDocumentListItem(doc *entity.DocumentListItem, metaFields map[string]interface{}, latestEvent *service.IngestionEventItem) map[string]interface{} {
	processDuration := doc.ProcessDuration
	if doc.IngestionStatus != nil && *doc.IngestionStatus == common.RUNNING && doc.ProcessBeginAt != nil {
		processDuration = time.Since(*doc.ProcessBeginAt).Seconds()
		if processDuration < 0 {
			processDuration = 0
		}
	}
	ingestionStatus := "UNSTART"
	if doc.IngestionStatus != nil && *doc.IngestionStatus != "" {
		ingestionStatus = *doc.IngestionStatus
	}
	item := map[string]interface{}{
		"id":                     doc.ID,
		"dataset_id":             doc.KbID,
		"user_id":                doc.UserID,
		"name":                   stringValue(doc.Name),
		"thumbnail":              stringValue(doc.Thumbnail),
		"size":                   doc.Size,
		"type":                   doc.Type,
		"created_by":             doc.CreatedBy,
		"location":               stringValue(doc.Location),
		"token_count":            doc.TokenNum,
		"chunk_count":            doc.ChunkNum,
		"progress":               doc.Progress,
		"progress_msg":           stringValue(doc.ProgressMsg),
		"latest_ingestion_event": latestEvent,
		"process_begin_at":       formatTimePtr(doc.ProcessBeginAt),
		"process_begin_time":     int64(0),
		"process_duration":       processDuration,
		"suffix":                 doc.Suffix,
		"ingestion_status":       ingestionStatus,
		"status":                 stringValue(doc.Status),
		"parser_id":              doc.ParserID,
		"chunk_method":           doc.ParserID,
		"pipeline_id":            stringValue(doc.PipelineID),
		"pipeline_version_id":    stringValue(doc.PipelineVersionID),
		"pipeline_name":          stringValue(doc.PipelineName),
		"nickname":               stringValue(doc.Nickname),
		"parser_config":          map[string]interface{}(pipelinepkg.NormalizeBuiltinParserConfig(doc.ParserID, doc.PipelineID, entity.JSONMap(decodeJSONMap(string(doc.ParserConfig))))),
		"meta_fields":            metaFields,
		"create_time":            int64(0),
		"create_date":            "",
		"update_time":            int64(0),
		"update_date":            "",
	}

	if doc.CreateTime != nil {
		item["create_time"] = *doc.CreateTime
	}
	if doc.ProcessBeginAt != nil {
		item["process_begin_time"] = doc.ProcessBeginAt.UnixMilli()
	}
	if doc.CreateDate != nil {
		item["create_date"] = doc.CreateDate.Format(time.RFC3339)
	}
	if doc.UpdateTime != nil {
		item["update_time"] = *doc.UpdateTime
	}
	if doc.UpdateDate != nil {
		item["update_date"] = doc.UpdateDate.Format(time.RFC3339)
	}

	return item
}

func decodeJSONMap(raw string) map[string]interface{} {
	if strings.TrimSpace(raw) == "" {
		return map[string]interface{}{}
	}

	var data map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return map[string]interface{}{}
	}

	return data
}

func formatTimePtr(value *time.Time) string {
	if value == nil {
		return ""
	}

	return value.Format(time.RFC3339)
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// Ingest handles document ingestion
// @Summary Ingest Document
// @Description Ingest a document for processing
// @Tags documents
// @Security ApiKeyAuth
// @Param request body document.IngestDocumentRequest true "ingestion info"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/documents/ingest [post]
func (h *DocumentHandler) Ingest(c *gin.Context) {
	common.StartOperationLog(c, "request_dataset_ingestion")
	defer common.FinishOperationLog(c)

	_, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}

	ctx := c.Request.Context()
	if permission.UserIDFromContext(ctx) == "" {
		common.RespondError(c, common.CodeAuthenticationError, "no authentication")
		return
	}

	var req document.IngestDocumentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}
	common.SetOperationResource(c, "doc_ids", req.DocIDs)
	common.SetOperationResource(c, "delete", req.Delete)
	switch run := req.Run.(type) {
	case string:
		if run == "1" || run == "2" {
			common.SetOperationResource(c, "run", run)
		}
	case float64:
		if run == 1 || run == 2 {
			common.SetOperationResource(c, "run", fmt.Sprint(run))
		}
	}
	if code, err := h.documentService.Ingest(ctx, &req); err != nil {
		if respondFeatureDisabled(c, err) {
			return
		}
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

type ListIngestionsRequest struct {
	DatasetID *string `json:"dataset_id"`
}

func (h *DocumentHandler) ListIngestionTasks(c *gin.Context) {
	var req ListIngestionsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	var parseResult []*entity.IngestionTask
	var err error
	ctx := c.Request.Context()
	if req.DatasetID != nil {
		if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: *req.DatasetID}, permission.OperationRead); err != nil {
			respondPermissionError(c, err, false)
			return
		}
	}
	parseResult, err = h.documentService.ListIngestionTasks(ctx, req.DatasetID, 0, 0)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.RespondError(c, IngestionTaskErrorCode(err), err.Error())
		return
	}

	common.RespondSuccessList(c, parseResult, "success")
}

type StartParseDocumentsRequest struct {
	DocumentIDs []string `json:"document_ids" binding:"required"`
}

func (h *DocumentHandler) StartIngestionTask(c *gin.Context) {
	common.StartOperationLog(c, "start_ingestion_task")
	defer common.FinishOperationLog(c)

	datasetID := c.Param("dataset_id")

	var req StartParseDocumentsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeDataError, "`document_ids` is required")
		return
	}
	common.SetOperationResource(c, "document_ids", req.DocumentIDs)
	// Gin's `required` accepts an empty non-nil slice; reject it explicitly.
	if len(req.DocumentIDs) == 0 {
		common.RespondError(c, common.CodeDataError, "`document_ids` is required")
		return
	}

	if orderby := c.Query("orderby"); orderby != "" {
		switch orderby {
		case "create_time", "update_time", "name":
		default:
			common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("invalid orderby field: %s", orderby))
			return
		}
	}

	ctx := c.Request.Context()

	parseResult, err := h.documentService.IngestDocuments(ctx, datasetID, req.DocumentIDs)
	if err != nil {
		if respondFeatureDisabled(c, err) {
			return
		}
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.RespondError(c, common.CodeExceptionError, err.Error())
		return
	}

	successCount := 0
	for _, r := range parseResult {
		if strings.HasPrefix(r.Result, "task_id:") {
			successCount++
		}
	}
	common.RespondSuccess(c, map[string]interface{}{"success_count": successCount}, "success")
}

type StopIngestionsRequest struct {
	Tasks []string `json:"tasks" binding:"required"`
}

func (h *DocumentHandler) StopIngestionTasks(c *gin.Context) {
	common.StartOperationLog(c, "stop_dataset_ingestion_tasks")
	defer common.FinishOperationLog(c)

	var req StopIngestionsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	common.SetOperationResource(c, "task_ids", req.Tasks)
	ctx := c.Request.Context()
	parseResult, err := h.documentService.StopIngestionTasks(ctx, req.Tasks)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.RespondError(c, IngestionTaskErrorCode(err), err.Error())
		return
	}
	common.RespondSuccessList(c, parseResult, "success")
}

type RemoveIngestionsRequest struct {
	Tasks []string `json:"tasks" binding:"required"`
}

func (h *DocumentHandler) RemoveIngestionTasks(c *gin.Context) {
	common.StartOperationLog(c, "remove_dataset_ingestion_tasks")
	defer common.FinishOperationLog(c)

	var req RemoveIngestionsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	if req.Tasks == nil || len(req.Tasks) == 0 {
		common.RespondError(c, common.CodeLackResources, "task_ids is required")
		return
	}

	common.SetOperationResource(c, "task_ids", req.Tasks)
	ctx := c.Request.Context()

	deletedTasks, err := h.documentService.RemoveIngestionTasks(ctx, req.Tasks)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.RespondError(c, IngestionTaskErrorCode(err), err.Error())
		return
	}
	common.RespondSuccessList(c, deletedTasks, "success")
}

type ParseDocumentRequest struct {
	Documents []string `json:"documents" binding:"required"`
}

func (h *DocumentHandler) ParseDocuments(c *gin.Context) {
	datasetID := c.Param("dataset_id")

	var req ParseDocumentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	ctx := c.Request.Context()
	parseResult, err := h.documentService.ParseDocuments(ctx, datasetID, req.Documents)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.RespondError(c, common.CodeExceptionError, err.Error())
		return
	}
	common.RespondSuccessList(c, parseResult, "success")
}

type StopParseDocumentRequest struct {
	DocumentIDs []string `json:"document_ids"`
	CancelAll   bool     `json:"cancel_all"`
	RunStatuses []string `json:"run_statuses"`
}

func (h *DocumentHandler) StopParseDocuments(c *gin.Context) {
	common.StartOperationLog(c, "stop_dataset_parsing")
	defer common.FinishOperationLog(c)

	datasetID := c.Param("dataset_id")

	var req StopParseDocumentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeDataError, "`document_ids` is required")
		return
	}

	common.SetOperationResource(c, "document_ids", req.DocumentIDs)
	common.SetOperationResource(c, "cancel_all", req.CancelAll)
	if !req.CancelAll && len(req.DocumentIDs) == 0 {
		common.RespondError(c, common.CodeDataError, "`document_ids` is required")
		return
	}

	// cancel_all and an explicit document list are mutually exclusive. Use a nil
	// check rather than len > 0 so that an explicit empty array
	// (`document_ids: []`) is still rejected instead of silently falling through
	// to a full-dataset cancel.
	if req.CancelAll && req.DocumentIDs != nil {
		common.RespondError(c, common.CodeArgumentError, "`cancel_all` and `document_ids` are mutually exclusive")
		return
	}

	if orderby := c.Query("orderby"); orderby != "" {
		switch orderby {
		case "create_time", "update_time", "name":
		default:
			common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("invalid orderby field: %s", orderby))
			return
		}
	}

	ctx := c.Request.Context()

	if req.CancelAll {
		for _, s := range req.RunStatuses {
			if !common.IsValidRunStatus(s) {
				common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("invalid run_status: %s", s))
				return
			}
		}
		result, err := h.documentService.StopParseDocumentsAll(ctx, datasetID, req.RunStatuses)
		if err != nil {
			if respondPermissionErrorIf(c, err, false) {
				return
			}
			common.RespondError(c, common.CodeExceptionError, err.Error())
			return
		}
		common.RespondSuccess(c, result, "success")
		return
	}

	if len(req.DocumentIDs) == 0 {
		common.RespondError(c, common.CodeDataError, "`document_ids` is required")
		return
	}

	result, err := h.documentService.StopParseDocuments(ctx, datasetID, req.DocumentIDs)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		common.RespondError(c, common.CodeExceptionError, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

func (h *DocumentHandler) MetadataSummaryByDataset(c *gin.Context) {

	datasetID := c.Param("dataset_id")
	if datasetID == "" {
		common.RespondError(c, common.CodeServerError, "dataset_id is required")
		return
	}
	ctx := c.Request.Context()
	accessScope, err := documentReadAccessScope(ctx, datasetID)
	if err != nil {
		respondPermissionError(c, err, false)
		return
	}

	var docIDS []string
	if docIDsParam := c.Query("doc_ids"); docIDsParam != "" {
		docIDS = strings.Split(docIDsParam, ",")
	}
	query := accessScope.Apply(dao.DB.WithContext(ctx).Table("document")).Where("document.kb_id = ?", datasetID)
	if len(docIDS) > 0 {
		query = query.Where("document.id IN ?", docIDS)
	}
	var accessibleDocIDs []string
	if err := query.Pluck("document.id", &accessibleDocIDs).Error; err != nil {
		common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, "Failed to get metadata summary"+err.Error())
		return
	}
	if len(accessibleDocIDs) == 0 {
		common.RespondSuccess(c, gin.H{"summary": map[string]interface{}{}}, "success")
		return
	}

	summary, err := h.documentService.GetMetadataSummary(ctx, datasetID, accessibleDocIDs)
	if err != nil {
		common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, "Failed to get metadata summary"+err.Error())
		return
	}

	common.RespondSuccess(c, gin.H{"summary": summary}, "success")
}

func (h *DocumentHandler) UpdateDatasetDocument(c *gin.Context) {
	common.StartOperationLog(c, "update_dataset_document")
	defer common.FinishOperationLog(c)

	user, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}

	datasetID := strings.TrimSpace(c.Param("dataset_id"))
	if datasetID == "" {
		common.RespondError(c, common.CodeArgumentError, "dataset_id is required")
		return
	}
	documentID := strings.TrimSpace(c.Param("document_id"))
	if documentID == "" {
		common.RespondError(c, common.CodeArgumentError, "document_id is required")
		return
	}

	body, err := c.GetRawData()
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	present := make(map[string]bool, len(raw))
	for key := range raw {
		present[key] = true
	}
	var req document.UpdateDatasetDocumentRequest
	if err = json.Unmarshal(body, &req); err != nil {
		// Format type errors as "Field: <f> - Message: <m> - Value: <v>".
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			value := typeErr.Value
			if rawValue, ok := raw[typeErr.Field]; ok {
				// Render strings unquoted and other JSON scalars verbatim.
				var scalar interface{}
				if jsonErr := json.Unmarshal(rawValue, &scalar); jsonErr == nil {
					if str, isStr := scalar.(string); isStr {
						value = str
					} else {
						value = string(rawValue)
					}
				}
			}
			common.RespondError(c, common.CodeDataError, fmt.Sprintf("Field: <%s> - Message: <Input should be a valid %s> - Value: <%s>", typeErr.Field, pythonJSONKindName(typeErr), value))
			return
		}
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if present["parser_config"] && req.ParserConfig != nil {
		dropped, err := dataset.ValidateDocumentParserConfig(req.ParserConfig)
		if len(dropped) > 0 {
			common.Warn("dropping unscoped (flat) parser_config keys; keys must be component-scoped (contain ':')",
				zap.Strings("keys", dropped),
				zap.String("user_id", user.ID),
				zap.String("dataset_id", datasetID),
				zap.String("document_id", documentID),
			)
		}
		if err != nil {
			common.RespondError(c, common.CodeDataError, err.Error())
			return
		}
	}
	ctx := c.Request.Context()
	data, code, err := h.documentService.UpdateDatasetDocument(ctx, datasetID, documentID, &req, present)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, data, "success")
}

func (h *DocumentHandler) UploadInfo(c *gin.Context) {
	common.StartOperationLog(c, "upload_dataset_document_files")
	defer common.FinishOperationLog(c)
	defer cleanupMultipartForm(c)

	user, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}

	form, err := c.MultipartForm()
	if err != nil && !strings.Contains(err.Error(), "request Content-Type isn't multipart/form-data") {
		common.RespondError(c, common.CodeArgumentError, "Failed to parse multipart form: "+err.Error())
		return
	}

	var fileHeaders []*multipart.FileHeader
	if form != nil && form.File != nil {
		fileHeaders = form.File["file"]
	}
	rawURL := strings.TrimSpace(c.Query("url"))

	if len(fileHeaders) > 0 && rawURL != "" {
		common.RespondError(c, common.CodeArgumentError, "Provide either multipart file(s) or ?url=..., not both.")
		return
	}
	if len(fileHeaders) == 0 && rawURL == "" {
		common.RespondError(c, common.CodeArgumentError, "Missing input: provide multipart file(s) or url")
		return
	}

	ctx := c.Request.Context()

	// Storage quota: reject the whole upload before any file is persisted.
	if len(fileHeaders) > 0 {
		var totalSize int64
		for _, header := range fileHeaders {
			totalSize += header.Size
		}
		if totalSize > 0 {
			if billingService := billing.Get(); billingService != nil && billingService.Enabled() {
				if quotaErr := billingService.CheckResources(ctx, activeRequestTenantID(c, user.ID), billing.ResourceDelta{Storage: totalSize}); quotaErr != nil {
					var insufficient *billing.InsufficientResourceError
					if errors.As(quotaErr, &insufficient) {
						common.RespondError(c, common.CodeBillingStorageInsufficient, quotaErr.Error(), common.ResponseOptions{Detail: gin.H{
							"resource": "storage",
							"current":  insufficient.Current,
							"limit":    insufficient.Limit,
							"filename": fileHeaders[0].Filename,
						}})
						return
					}
					common.RespondError(c, common.CodeServerError, quotaErr.Error())
					return
				}
			}
		}
	}

	if rawURL != "" {
		data, code, err := h.fileService.UploadDocumentInfoByURL(ctx, rawURL)
		if err != nil {
			common.RespondError(c, code, err.Error())
			return
		}
		if id, ok := data["id"].(string); ok {
			common.SetOperationResource(c, "result_ids", []string{id})
		}
		common.RespondSuccess(c, data, "success")
		return
	}

	data, code, err := h.fileService.UploadDocumentInfos(ctx, fileHeaders)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	ids := make([]string, 0, len(data))
	for _, record := range data {
		if id, ok := record["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	common.SetOperationResource(c, "result_ids", ids)
	var payload interface{}
	if len(data) == 1 {
		payload = data[0]
	} else {
		payload = data
	}
	common.RespondSuccess(c, payload, "success")
}

type documentMetadataBatchRequest struct {
	Selector *document.MetadataSelector `json:"selector"`
	Updates  []document.MetadataUpdate  `json:"updates"`
	Deletes  []document.MetadataDelete  `json:"deletes"`
}

func (h *DocumentHandler) MetadataBatchUpdate(c *gin.Context) {
	common.StartOperationLog(c, "update_dataset_document_metadata")
	defer common.FinishOperationLog(c)

	h.handleBatchUpdateDocumentMetadatas(c)
}

func (h *DocumentHandler) UpdateDocumentMetadatas(c *gin.Context) {
	common.StartOperationLog(c, "update_dataset_document_metadata")
	defer common.FinishOperationLog(c)

	h.handleBatchUpdateDocumentMetadatas(c)
}

func (h *DocumentHandler) handleBatchUpdateDocumentMetadatas(c *gin.Context) {

	datasetID := strings.TrimSpace(c.Param("dataset_id"))
	if datasetID == "" {
		common.RespondError(c, common.CodeArgumentError, "dataset_id is required")
		return
	}
	ctx := c.Request.Context()

	var rawBody map[string]interface{}
	if err := c.ShouldBindJSON(&rawBody); err != nil {
		common.RespondError(c, common.CodeDataError, "Invalid request payload: expected object, got "+inferJSONType(err))
		return
	}

	selector, errMsg := parseMetadataSelector(rawBody["selector"])
	if errMsg != "" {
		common.RespondError(c, common.CodeDataError, errMsg)
		return
	}
	if selector != nil {
		common.SetOperationResource(c, "selector_document_ids", selector.DocumentIDs)
	}
	updates, errMsg := parseMetadataUpdates(rawBody["updates"])
	if errMsg != "" {
		common.RespondError(c, common.CodeDataError, errMsg)
		return
	}
	deletes, errMsg := parseMetadataDeletes(rawBody["deletes"])
	if errMsg != "" {
		common.RespondError(c, common.CodeDataError, errMsg)
		return
	}

	req := documentMetadataBatchRequest{
		Selector: selector,
		Updates:  updates,
		Deletes:  deletes,
	}

	resp, code, err := h.documentService.BatchUpdateDocumentMetadatas(ctx, datasetID, req.Selector, req.Updates, req.Deletes)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, resp, "success")
}

func inferJSONType(err error) string {
	s := err.Error()
	if strings.Contains(s, "array") {
		return "array"
	}
	if strings.Contains(s, "number") {
		return "number"
	}
	if strings.Contains(s, "string") {
		return "string"
	}
	if strings.Contains(s, "bool") {
		return "bool"
	}
	return "unknown"
}

func parseMetadataSelector(raw interface{}) (*document.MetadataSelector, string) {
	if raw == nil {
		return &document.MetadataSelector{}, ""
	}
	m, ok := raw.(map[string]interface{})
	if !ok {
		return nil, "selector must be an object."
	}
	selector := &document.MetadataSelector{}
	if v, ok := m["document_ids"]; ok && v != nil {
		ids, ok := v.([]interface{})
		if !ok {
			return nil, "document_ids must be a list."
		}
		for _, id := range ids {
			docID, ok := id.(string)
			if !ok {
				return nil, "document_ids must contain only strings."
			}
			selector.DocumentIDs = append(selector.DocumentIDs, docID)
		}
	}
	if v, ok := m["metadata_condition"]; ok && v != nil {
		mc, ok := v.(map[string]interface{})
		if !ok {
			return nil, "metadata_condition must be an object."
		}
		selector.MetadataCondition = mc
	}
	return selector, ""
}

func parseMetadataUpdates(raw interface{}) ([]document.MetadataUpdate, string) {
	if raw == nil {
		return []document.MetadataUpdate{}, ""
	}
	arr, ok := raw.([]interface{})
	if !ok {
		return nil, "updates and deletes must be lists."
	}
	updates := make([]document.MetadataUpdate, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]interface{})
		if !ok {
			return nil, "Each update requires key and value."
		}
		key, _ := m["key"].(string)
		if key == "" {
			return nil, "Each update requires key and value."
		}
		// An explicit null clears the field; a missing "value" is a malformed
		// update, not a clear. The two arrive as the same nil here, so the
		// presence of the key is what tells them apart.
		value, hasValue := m["value"]
		if !hasValue {
			return nil, `Each update requires key and value; send "value": null to clear the field.`
		}
		valueType, _ := m["value_type"].(string)
		updates = append(updates, document.MetadataUpdate{
			Key:       key,
			Value:     value,
			Match:     m["match"],
			ValueType: valueType,
		})
	}
	return updates, ""
}

func parseMetadataDeletes(raw interface{}) ([]document.MetadataDelete, string) {
	if raw == nil {
		return []document.MetadataDelete{}, ""
	}
	arr, ok := raw.([]interface{})
	if !ok {
		return nil, "updates and deletes must be lists."
	}
	deletes := make([]document.MetadataDelete, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]interface{})
		if !ok {
			return nil, "Each delete requires key."
		}
		key, _ := m["key"].(string)
		if key == "" {
			return nil, "Each delete requires key."
		}
		deletes = append(deletes, document.MetadataDelete{Key: key, Value: m["value"]})
	}
	return deletes, ""
}

// pythonJSONKindName maps a JSON unmarshal type error to the pydantic type
// name used in the "Input should be a valid ..." contract message.
func pythonJSONKindName(typeErr *json.UnmarshalTypeError) string {
	if typeErr.Type == nil {
		return "value"
	}
	switch typeErr.Type.Kind() {
	case reflect.String:
		return "string"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Bool:
		return "boolean"
	case reflect.Slice, reflect.Array:
		return "list"
	case reflect.Map:
		return "dictionary"
	}
	return "value"
}

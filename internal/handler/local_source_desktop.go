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

//go:build desktop

package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	fsconnector "ragflow/internal/syncer/connector/filesystem"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/dao/localsource"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"
	"ragflow/internal/service/document"
	"ragflow/internal/syncer"
	"ragflow/internal/transaction"
)

// localSourceTypePrefix names the documents a local folder source produces.
const localSourceTypePrefix = "filesystem/"

// LocalSourceHandler exposes the desktop-only local folder source.
//
// The routes exist only in the desktop build. A deployed cluster does not
// register them, because a path on the browser's machine is not a path on the
// host that parses the document.
type LocalSourceHandler struct {
	documents *document.DocumentService
}

// NewLocalSourceHandler creates the handler.
func NewLocalSourceHandler() *LocalSourceHandler {
	return &LocalSourceHandler{documents: document.NewDocumentService()}
}

type createLocalSourceRequest struct {
	Path                string   `json:"path"`
	Recursive           *bool    `json:"recursive"`
	Ignore              []string `json:"ignore"`
	ImportMode          string   `json:"import_mode"`
	AutoParse           *bool    `json:"auto_parse"`
	ScanIntervalMinutes int      `json:"scan_interval_minutes"`
	AllowHidden         bool     `json:"allow_hidden"`
	RespectGitignore    *bool    `json:"respect_gitignore"`
	// DatasetID is optional on Preview so an existing source's preview can
	// estimate how many already-indexed documents the rules would remove.
	DatasetID string `json:"dataset_id"`
}

type updateLocalSourceRequest struct {
	Recursive           *bool    `json:"recursive"`
	Ignore              []string `json:"ignore"`
	ScanIntervalMinutes *int     `json:"scan_interval_minutes"`
	AutoParse           *bool    `json:"auto_parse"`
	ConfirmRemove       bool     `json:"confirm_remove"`
}

type rebuildLocalSourceRequest struct {
	Path string `json:"path"`
}

func (h *LocalSourceHandler) datasetID(c *gin.Context) string {
	return c.Param("dataset_id")
}

// Create attaches one folder to one dataset.
func (h *LocalSourceHandler) Create(c *gin.Context) {
	ctx := c.Request.Context()
	user, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	datasetID := h.datasetID(c)
	var req createLocalSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		// An empty body means the caller sent no path at all; say that, rather
		// than surfacing a parser-level "EOF".
		if errors.Is(err, io.EOF) {
			common.RespondError(c, common.CodeArgumentError, "path is required")
			return
		}
		common.RespondError(c, common.CodeArgumentError, "invalid request body: "+err.Error())
		return
	}
	root, err := normalizeLocalSourceRoot(req.Path)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if fsconnector.FilesystemPathIsDataDir(root) {
		common.RespondError(c, common.CodeDataError, "the RAGFlow data directory itself cannot be attached as a folder source")
		return
	}
	if err := checkDatasetWriteAccess(ctx, datasetID); err != nil {
		code, message := permissionResponse(err)
		common.RespondError(c, code, message)
		return
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, dao.DB, datasetID)
	if err != nil || kb == nil {
		common.RespondError(c, common.CodeDataError, "dataset not found")
		return
	}

	importMode := strings.TrimSpace(req.ImportMode)
	if importMode == "" {
		importMode = entity.ImportModeReference
	}
	if importMode != entity.ImportModeCopy && importMode != entity.ImportModeReference {
		common.RespondError(c, common.CodeArgumentError, "import_mode must be copy or reference")
		return
	}

	connectors := dao.NewConnectorDAO()
	linked, err := connectors.ListByDatasetID(ctx, dao.DB, datasetID)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	for _, item := range linked {
		if item.Source == "filesystem" {
			common.RespondError(c, common.CodeDataError, "this dataset already has a local folder source; remove it before adding another")
			return
		}
	}
	if err := ensureNoOverlappingRootExcept(ctx, kb.TenantID, kb.UserID, root, ""); err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}

	recursive := true
	if req.Recursive != nil {
		recursive = *req.Recursive
	}
	ignore := req.Ignore
	if len(ignore) == 0 {
		ignore = fsconnector.DefaultFilesystemIgnore()
	}
	interval := req.ScanIntervalMinutes
	if interval <= 0 {
		// Near-realtime updates come from the debounced filesystem watcher; the
		// periodic scan is a 5-minute safety net for missed notifications.
		interval = 5
	}
	autoParse := "1"
	if req.AutoParse != nil && !*req.AutoParse {
		autoParse = "0"
	}
	respectGitignore := true
	if req.RespectGitignore != nil {
		respectGitignore = *req.RespectGitignore
	}

	// The owner must be a real user: the sync sink re-authenticates as the
	// connector owner to queue parsing, and an empty owner fails every document.
	ownerID := kb.UserID
	if ownerID == "" {
		ownerID = kb.CreatedBy
	}
	if user != nil && user.ID != "" {
		ownerID = user.ID
	}
	rootIdentity := fsconnector.RootIdentity(root)
	if rootIdentity == "" {
		common.RespondError(c, common.CodeDataError, "cannot identify the volume holding "+root+"; only local drives and UNC shares are supported")
		return
	}
	connector := &entity.Connector{
		ID:           common.GenerateUUID(),
		UserID:       ownerID,
		TenantID:     kb.TenantID,
		Name:         filepath.Base(root),
		Source:       "filesystem",
		InputType:    "local",
		RefreshFreq:  int64(interval),
		PruneFreq:    int64(interval),
		Status:       "schedule",
		RootIdentity: rootIdentity,
		Config: entity.ConnectorConfig{
			"root":               root,
			"recursive":          recursive,
			"ignore":             ignore,
			"respect_gitignore":  respectGitignore,
			"allow_hidden":       req.AllowHidden,
			"size_threshold":     32 << 20,
			"max_document_bytes": 128 << 20,
			// Documents that leave the disk (or change identity) are removed
			// by PRUNE; see dao.SyncDeletedFilesEnabled.
			"sync_deleted_files": true,
		},
	}
	if err := connectors.Create(ctx, dao.DB, connector); err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}

	taskIDs, err := transaction.LinkDatasetConnector(ctx, dao.DB, datasetID, dao.DatasetConnectorLink{
		ID:         connector.ID,
		AutoParse:  autoParse,
		ImportMode: importMode,
	})
	if err != nil {
		_ = connectors.DeleteByID(ctx, dao.DB, connector.ID)
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	// The task row alone is only picked up at the next process start; publish it
	// so the first scan begins immediately.
	service.PublishSyncerTasks(taskIDs)
	// Hand the new root to the desktop watcher now: otherwise changes made in the
	// first minutes (before the periodic re-check) are not seen at all.
	fsconnector.InvalidateFilesystemConnectorCache("filesystem/" + connector.ID)
	service.NotifyLocalSourceChanged()

	common.RespondSuccess(c, gin.H{
		"connector_id":  connector.ID,
		"root":          root,
		"root_identity": rootIdentity,
		"import_mode":   importMode,
		"task_ids":      taskIDs,
	}, "")
}

// Preview scans a candidate folder without indexing anything and returns the
// format distribution, skipped reasons and heaviest subdirectories so the user
// can confirm or narrow scope before paying the parse/embedding cost.
func (h *LocalSourceHandler) Preview(c *gin.Context) {
	if !hostLocalOnly(c) {
		return
	}
	ctx := c.Request.Context()
	var req createLocalSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeArgumentError, "invalid request body: "+err.Error())
		return
	}
	root, err := normalizeLocalSourceRoot(req.Path)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	recursive := true
	if req.Recursive != nil {
		recursive = *req.Recursive
	}
	importMode := strings.TrimSpace(req.ImportMode)
	if importMode == "" {
		importMode = entity.ImportModeReference
	}
	if importMode != entity.ImportModeCopy && importMode != entity.ImportModeReference {
		common.RespondError(c, common.CodeArgumentError, "import_mode must be copy or reference")
		return
	}
	if fsconnector.FilesystemPathIsDataDir(root) {
		common.RespondError(c, common.CodeDataError, "the RAGFlow data directory itself cannot be previewed as a folder source")
		return
	}
	ignore := req.Ignore
	if len(ignore) == 0 {
		ignore = fsconnector.DefaultFilesystemIgnore()
	}
	respectGitignore := true
	if req.RespectGitignore != nil {
		respectGitignore = *req.RespectGitignore
	}
	conn, err := fsconnector.NewFilesystemConnector(map[string]any{
		"root":               root,
		"root_identity":      fsconnector.RootIdentity(root),
		"recursive":          recursive,
		"ignore":             ignore,
		"respect_gitignore":  respectGitignore,
		"allow_hidden":       req.AllowHidden,
		"max_document_bytes": 128 << 20,
	})
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	preview, err := conn.PreviewScan(ctx)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	resp := gin.H{
		"preview":     preview,
		"import_mode": importMode,
	}
	if req.DatasetID != "" {
		if existingConn, _, loadErr := loadDatasetLocalSource(ctx, req.DatasetID); loadErr == nil {
			if oldCfg, decErr := common.DecryptConnectorCredentials(existingConn.Config); decErr == nil {
				if oldRoot, _ := oldCfg["root"].(string); oldRoot == root {
					removed, examples, total, estErr := estimateRuleRemoval(ctx, req.DatasetID, existingConn.ID, root, ignore, recursive, respectGitignore, req.AllowHidden)
					if estErr != nil {
						// Omit estimate counts (never present failure as zero removals)
						// and flag unavailability explicitly for callers/UI.
						resp["removal_estimate_unavailable"] = true
						preview.Warnings = append(preview.Warnings, "Removal estimate unavailable: "+estErr.Error())
						resp["preview"] = preview
					} else {
						resp["removed_indexed_count"] = removed
						resp["removed_indexed_examples"] = examples
						resp["total_indexed"] = total
					}
				}
			}
		}
	}
	common.RespondSuccess(c, resp, "")
}

// Update changes ignore rules, recursion, scan interval or auto_parse on an
// existing local folder source.
func (h *LocalSourceHandler) Update(c *gin.Context) {
	ctx := c.Request.Context()
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	datasetID := h.datasetID(c)
	if err := checkDatasetWriteAccess(ctx, datasetID); err != nil {
		code, message := permissionResponse(err)
		common.RespondError(c, code, message)
		return
	}
	var req updateLocalSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeArgumentError, "invalid request body: "+err.Error())
		return
	}
	connector, _, err := loadDatasetLocalSource(ctx, datasetID)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	config, err := common.DecryptConnectorCredentials(connector.Config)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	updates := map[string]interface{}{}
	if req.Recursive != nil {
		config["recursive"] = *req.Recursive
	}
	if req.Ignore != nil {
		ignore := req.Ignore
		if len(ignore) == 0 {
			ignore = fsconnector.DefaultFilesystemIgnore()
		}
		config["ignore"] = ignore
	}
	if req.ScanIntervalMinutes != nil {
		if *req.ScanIntervalMinutes <= 0 || *req.ScanIntervalMinutes > 1440 {
			common.RespondError(c, common.CodeArgumentError, "scan_interval_minutes must be between 1 and 1440")
			return
		}
		updates["refresh_freq"] = int64(*req.ScanIntervalMinutes)
		updates["prune_freq"] = int64(*req.ScanIntervalMinutes)
	}
	updates["config"] = entity.ConnectorConfig(config)

	// Shrink guard: a rule change that would unindex many already-indexed
	// documents requires explicit confirmation. Files on disk stay untouched.
	effectiveRecursive, effectiveIgnore, respectGitignore, allowHidden := fsconnector.SourceRules(config)
	oldRoot, _ := config["root"].(string)
	if !req.ConfirmRemove {
		removed, examples, total, estErr := estimateRuleRemoval(ctx, datasetID, connector.ID, oldRoot, effectiveIgnore, effectiveRecursive, respectGitignore, allowHidden)
		if estErr != nil {
			// Never fall through to saving rules when removal estimation failed.
			common.RespondError(c, common.CodeServerError, "could not estimate removal impact of this rule change: "+estErr.Error())
			return
		}
		if removed > 0 && (removed >= 10 || removed*5 > total) {
			common.Respond(c, http.StatusOK, common.CodeDataError, gin.H{
				"confirm_required":         true,
				"removed_indexed_count":    removed,
				"removed_indexed_examples": examples,
				"total_indexed":            total,
			}, fmt.Sprintf("this rule change would remove %d of %d indexed documents from the dataset (files on disk stay untouched); confirm to proceed", removed, total))
			return
		}
	}

	if err := transaction.UpdateConnectorByID(ctx, dao.DB, connector.ID, updates); err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	if req.AutoParse != nil {
		ap := "1"
		if !*req.AutoParse {
			ap = "0"
		}
		if err := dao.DB.WithContext(ctx).Model(&entity.Connector2Kb{}).
			Where("connector_id = ? AND kb_id = ?", connector.ID, datasetID).
			Update("auto_parse", ap).Error; err != nil {
			common.RespondError(c, common.CodeServerError, err.Error())
			return
		}
	}
	fsconnector.InvalidateFilesystemConnectorCache("filesystem/" + connector.ID)
	service.NotifyLocalSourceChanged()
	common.RespondSuccess(c, gin.H{"connector_id": connector.ID}, "")
}

// Rebuild confirms a replaced or remounted volume (or a new root path) and
// schedules a fresh scan. Unchanged content still reuses its indexed documents
// via content-hash matching; stale locator links are updated without duplicating.
func (h *LocalSourceHandler) Rebuild(c *gin.Context) {
	ctx := c.Request.Context()
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	datasetID := h.datasetID(c)
	if err := checkDatasetWriteAccess(ctx, datasetID); err != nil {
		code, message := permissionResponse(err)
		common.RespondError(c, code, message)
		return
	}
	var req rebuildLocalSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "invalid request body: "+err.Error())
		return
	}
	connector, _, err := loadDatasetLocalSource(ctx, datasetID)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	config, err := common.DecryptConnectorCredentials(connector.Config)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	rawPath := strings.TrimSpace(req.Path)
	if rawPath == "" {
		rawPath, _ = config["root"].(string)
	}
	root, err := normalizeLocalSourceRoot(rawPath)
	if err != nil {
		common.RespondError(c, common.CodeDataError, "folder is not accessible: "+err.Error())
		return
	}
	if fsconnector.FilesystemPathIsDataDir(root) {
		common.RespondError(c, common.CodeDataError, "the RAGFlow data directory itself cannot be attached as a folder source")
		return
	}
	ownerUser := connector.UserID
	if ownerUser == "" {
		ownerUser = connector.TenantID
	}
	if err := ensureNoOverlappingRootExcept(ctx, connector.TenantID, ownerUser, root, connector.ID); err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	rootIdentity := fsconnector.RootIdentity(root)
	if rootIdentity == "" {
		common.RespondError(c, common.CodeDataError, "cannot identify the volume holding "+root)
		return
	}
	config["root"] = root
	if err := transaction.UpdateConnectorByID(ctx, dao.DB, connector.ID, map[string]interface{}{
		"config":        entity.ConnectorConfig(config),
		"root_identity": rootIdentity,
		"source_state":  "",
		"status":        string(entity.TaskStatusSchedule),
	}); err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	// Reset journal states (and, if the embedding model changed, re-pin to the
	// new model and clear content_hash on existing rows so the user-confirmed
	// rebuild actually re-embeds them instead of failing on the old model pin).
	storedEmbd, metaErr := localsource.GetMeta(ctx, dao.DB, "embd:"+connector.ID)
	if metaErr != nil {
		common.RespondError(c, common.CodeServerError, metaErr.Error())
		return
	}
	var kb entity.Knowledgebase
	if err := dao.DB.WithContext(ctx).Select("embd_id").First(&kb, "id = ?", datasetID).Error; err != nil {
		common.RespondError(c, common.CodeServerError, "load dataset embedding model: "+err.Error())
		return
	}
	embdChanged := kb.EmbdID != "" && storedEmbd != kb.EmbdID
	sourceType := localSourceTypePrefix + connector.ID
	if err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("connector_id = ?", connector.ID).Delete(&localsource.FileState{}).Error; err != nil {
			return err
		}
		if embdChanged {
			if err := localsource.SetMetaInTx(ctx, tx, "embd:"+connector.ID, kb.EmbdID); err != nil {
				return err
			}
			if err := tx.Model(&entity.Document{}).
				Where("kb_id = ? AND source_type = ?", datasetID, sourceType).
				Update("content_hash", "").Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		common.RespondError(c, common.CodeServerError, "reset local source state: "+err.Error())
		return
	}
	taskIDs, err := transaction.ScheduleLocalSourceTasks(ctx, dao.DB, connector.ID)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	service.PublishSyncerTasks(taskIDs)
	fsconnector.InvalidateFilesystemConnectorCache("filesystem/" + connector.ID)
	service.NotifyLocalSourceChanged()
	common.RespondSuccess(c, gin.H{
		"connector_id": connector.ID,
		"root":         root,
		"task_ids":     taskIDs,
	}, "")
}

// Get reports the dataset's local folder source, if it has one.
func (h *LocalSourceHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	datasetID := h.datasetID(c)
	if err := checkDatasetReadAccess(ctx, datasetID); err != nil {
		code, message := permissionResponse(err)
		common.RespondError(c, code, message)
		return
	}
	connector, mode, err := loadDatasetLocalSource(ctx, datasetID)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	config, err := common.DecryptConnectorCredentials(connector.Config)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	root, _ := config["root"].(string)
	recursive, ignore, _, _ := fsconnector.SourceRules(config)
	pathExists := false
	if info, statErr := os.Stat(root); statErr == nil && info.IsDir() {
		pathExists = true
	}
	skippedTotal, skippedByReason, skippedExamples, err := localsource.SkipSummary(ctx, dao.DB, connector.ID)
	if err != nil {
		common.Warn("local source: read skip summary failed: " + err.Error())
	}
	watchDegraded, watchReason := syncer.LocalSourceWatchDegradedStatus(connector.ID)
	common.RespondSuccess(c, gin.H{
		"connector_id":            connector.ID,
		"root":                    root,
		"root_identity":           connector.RootIdentity,
		"import_mode":             mode,
		"status":                  connector.Status,
		"source_state":            connector.SourceState,
		"scan_interval_minutes":   connector.RefreshFreq,
		"recursive":               recursive,
		"ignore":                  ignore,
		"path_exists":             pathExists,
		"skipped_total":           skippedTotal,
		"skipped_by_reason":       skippedByReason,
		"skipped_examples":        skippedExamples,
		"watcher_degraded":        watchDegraded,
		"watcher_degraded_reason": watchReason,
		"progress":                syncer.SnapshotLocalSourceProgress(connector.ID),
	}, "")
}

// Scan schedules one immediate sync.
func (h *LocalSourceHandler) Scan(c *gin.Context) {
	ctx := c.Request.Context()
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	datasetID := h.datasetID(c)
	if err := checkDatasetWriteAccess(ctx, datasetID); err != nil {
		code, message := permissionResponse(err)
		common.RespondError(c, code, message)
		return
	}
	connector, _, err := loadDatasetLocalSource(ctx, datasetID)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if err := checkLocalSourceVolume(ctx, connector); err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	taskIDs, err := transaction.ScheduleConnectorTasks(ctx, dao.DB, connector.ID)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	service.PublishSyncerTasks(taskIDs)
	common.RespondSuccess(c, gin.H{"task_ids": taskIDs}, "")
}

// Delete unbinds the folder and removes the index it produced. It never touches
// the files on disk.
func (h *LocalSourceHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	datasetID := h.datasetID(c)
	if err := checkDatasetWriteAccess(ctx, datasetID); err != nil {
		code, message := permissionResponse(err)
		common.RespondError(c, code, message)
		return
	}
	connector, _, err := loadDatasetLocalSource(ctx, datasetID)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}

	connectors := dao.NewConnectorDAO()
	// Stop this source's tasks and park the connector before touching its
	// documents, so a scan running in parallel cannot put back what the cleanup
	// removes. The connector and its binding stay until every document is gone:
	// a failed removal has to remain visible and retryable.
	if err := connectors.UpdateByID(ctx, dao.DB, connector.ID, map[string]interface{}{
		"status": string(entity.TaskStatusCancel),
	}); err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	if err := connectors.CancelConnectorTasks(ctx, dao.DB, connector.ID, datasetID); err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}

	sourceType := localSourceTypePrefix + connector.ID
	documents, err := connectors.ListDocumentsBySourceType(ctx, dao.DB, sourceType)
	if err != nil {
		common.RespondError(c, common.CodeServerError, "list the source documents: "+err.Error())
		return
	}
	if len(documents) > 0 && h.documents == nil {
		common.RespondError(c, common.CodeServerError, "document service is not configured")
		return
	}
	for _, doc := range documents {
		if doc == nil {
			continue
		}
		if delErr := h.documents.DeleteDocument(ctx, doc.ID); delErr != nil {
			common.Warn(fmt.Sprintf("local source: delete document %s failed: %v", doc.ID, delErr))
			common.RespondError(c, common.CodeServerError, fmt.Sprintf("delete document %s: %v", doc.ID, delErr))
			return
		}
	}

	if err := transaction.RemoveDatasetConnector(ctx, dao.DB, datasetID, connector.ID); err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	if err := localsource.DeleteForConnector(ctx, dao.DB, connector.ID); err != nil {
		common.Warn("local source: clean local state rows failed: " + err.Error())
	}
	fsconnector.InvalidateFilesystemConnectorCache("filesystem/" + connector.ID)
	service.NotifyLocalSourceChanged()
	common.RespondSuccess(c, gin.H{"connector_id": connector.ID}, "")
}

// loadDatasetLocalSource returns the dataset's filesystem connector and the
// import mode its binding carries.
func loadDatasetLocalSource(ctx context.Context, datasetID string) (*entity.Connector, string, error) {
	linked, err := dao.NewConnectorDAO().ListByDatasetID(ctx, dao.DB, datasetID)
	if err != nil {
		return nil, "", err
	}
	for _, item := range linked {
		if item.Source != "filesystem" {
			continue
		}
		connector, err := dao.NewConnectorDAO().GetByID(ctx, dao.DB, item.ID)
		if err != nil || connector == nil {
			return nil, "", fmt.Errorf("local folder source %s not found", item.ID)
		}
		var binding entity.Connector2Kb
		if err := dao.DB.WithContext(ctx).
			Where("connector_id = ? AND kb_id = ?", item.ID, datasetID).
			First(&binding).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", err
		}
		return connector, binding.ImportMode, nil
	}
	return nil, "", fmt.Errorf("this dataset has no local folder source")
}

// checkLocalSourceVolume refuses to scan a path whose volume changed since the
// source was created.
func checkLocalSourceVolume(ctx context.Context, connector *entity.Connector) error {
	config, err := common.DecryptConnectorCredentials(connector.Config)
	if err != nil {
		return err
	}
	root, _ := config["root"].(string)
	stored := connector.RootIdentity
	current := fsconnector.RootIdentity(root)
	if stored == "" {
		return fmt.Errorf("the source %s has no recorded volume identity; remove and re-add the folder", root)
	}
	if current == "" {
		return fmt.Errorf("cannot identify the volume holding %s", root)
	}
	if stored == current {
		if connector.SourceState == "replaced" {
			if err := dao.NewConnectorDAO().UpdateByID(ctx, dao.DB, connector.ID, map[string]interface{}{"source_state": ""}); err != nil {
				return err
			}
		}
		return nil
	}
	// Record the mismatch so the UI can explain why scanning stops.
	if err := dao.NewConnectorDAO().UpdateByID(ctx, dao.DB, connector.ID, map[string]interface{}{"source_state": "replaced"}); err != nil {
		common.Warn("local source: record replaced state failed: " + err.Error())
	}
	return fmt.Errorf("the volume at %s changed since this source was indexed; rebuild the source before scanning", root)
}

// checkDatasetWriteAccess enforces the same permission the dataset update
// endpoint uses.
func checkDatasetWriteAccess(ctx context.Context, datasetID string) error {
	return permission.NewDatabaseChecker(dao.DB).CheckResource(ctx,
		permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID},
		permission.OperationUpdate)
}

func checkDatasetReadAccess(ctx context.Context, datasetID string) error {
	return permission.NewDatabaseChecker(dao.DB).CheckResource(ctx,
		permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID},
		permission.OperationRead)
}

// normalizeLocalSourceRoot expands "~", makes the path absolute and checks that
// it is a readable directory.
func normalizeLocalSourceRoot(raw string) (string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		return "", fmt.Errorf("path is required")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		path = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", path, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return "", fmt.Errorf("access %s: %w", absolute, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", absolute)
	}
	// Store the target, not a symlink to it: WalkDir does not descend into a
	// symlinked root, and the volume guard should compare the real directory.
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("resolve path %s: %w", absolute, err)
	}
	if _, err := os.ReadDir(resolved); err != nil {
		return "", fmt.Errorf("read %s: %w", resolved, err)
	}
	return resolved, nil
}

// ensureNoOverlappingRoot refuses a folder that overlaps one another dataset
// already indexes: the same file would otherwise appear in two trees and be
// parsed twice.
func ensureNoOverlappingRootExcept(ctx context.Context, tenantID, userID, root, excludeConnectorID string) error {
	rows, err := dao.NewConnectorDAO().ListByTenantIDAndUserID(ctx, dao.DB, tenantID, userID)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Source != "filesystem" || (excludeConnectorID != "" && row.ID == excludeConnectorID) {
			continue
		}
		// Only a live binding reserves the folder. A connector left over from a
		// deleted dataset must not block the same folder from being used again.
		var liveBindings int64
		if err := dao.DB.WithContext(ctx).Model(&entity.Connector2Kb{}).
			Joins("JOIN knowledgebase AS kb ON kb.id = connector2kb.kb_id").
			Where("connector2kb.connector_id = ? AND kb.status = ?", row.ID, string(entity.StatusValid)).
			Count(&liveBindings).Error; err != nil {
			return err
		}
		if liveBindings == 0 {
			continue
		}
		connector, err := dao.NewConnectorDAO().GetByID(ctx, dao.DB, row.ID)
		if err != nil || connector == nil {
			continue
		}
		config, err := common.DecryptConnectorCredentials(connector.Config)
		if err != nil {
			continue
		}
		existing, _ := config["root"].(string)
		if existing == "" {
			continue
		}
		if overlaps(existing, root) {
			return fmt.Errorf("%s overlaps the folder already indexed as %q (%s)", root, existing, liveBindingDatasetName(ctx, row.ID))
		}
	}
	return nil
}

// liveBindingDatasetName names the dataset that holds the binding, so the error
// tells the user which dataset to detach instead of only a path.
func liveBindingDatasetName(ctx context.Context, connectorID string) string {
	var name string
	err := dao.DB.WithContext(ctx).Model(&entity.Connector2Kb{}).
		Select("kb.name").
		Joins("JOIN knowledgebase AS kb ON kb.id = connector2kb.kb_id").
		Where("connector2kb.connector_id = ? AND kb.status = ?", connectorID, string(entity.StatusValid)).
		Limit(1).Scan(&name).Error
	if err != nil || name == "" {
		return "another dataset"
	}
	return "dataset " + name
}

// overlaps reports whether two absolute paths contain one another.
func overlaps(a, b string) bool {
	return within(a, b) || within(b, a)
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// permissionResponse maps a permission error to the response envelope.
func permissionResponse(err error) (common.ErrorCode, string) {
	code, normalized := permissionresponse.Normalize(err)
	if normalized != nil {
		return code, normalized.Error()
	}
	return common.CodeServerError, err.Error()
}

// estimateRuleRemoval counts how many already-indexed documents under root
// would cease to match the source rules (ignore patterns, non-recursive flag).
// It never touches files on disk and never writes to the database.
func estimateRuleRemoval(ctx context.Context, datasetID, connectorID, root string, ignore []string, recursive, respectGitignore, allowHidden bool) (removed int, examples []string, total int, err error) {
	if len(ignore) == 0 {
		ignore = fsconnector.DefaultFilesystemIgnore()
	}
	if err = localsource.EnsureSchema(ctx, dao.DB); err != nil {
		return 0, nil, 0, err
	}
	m := fsconnector.CompileFilesystemIgnore(ignore, respectGitignore, allowHidden, root)

	// Copy-mode documents carry no source_locator; their root-relative path is
	// recorded in the FileState journal. Reference-mode documents use
	// source_locator (and fall back to FileState.Rel when blank).
	var fsRows []localsource.FileState
	if err = dao.DB.WithContext(ctx).Where("connector_id = ?", connectorID).
		Order("updated_at asc").Find(&fsRows).Error; err != nil {
		return 0, nil, 0, err
	}
	relByDoc := make(map[string]string, len(fsRows))
	for _, row := range fsRows {
		if row.DocID != "" && strings.TrimSpace(row.Rel) != "" {
			relByDoc[row.DocID] = row.Rel
		}
	}

	var docs []entity.Document
	if err = dao.DB.WithContext(ctx).Select("id", "source_locator").
		Where("kb_id = ? AND source_type = ?", datasetID, localSourceTypePrefix+connectorID).
		Find(&docs).Error; err != nil {
		return 0, nil, 0, err
	}
	examples = []string{}
	for _, doc := range docs {
		loc := ""
		if doc.SourceLocator != nil {
			loc = strings.TrimSpace(*doc.SourceLocator)
		}
		if loc == "" {
			loc = strings.TrimSpace(relByDoc[doc.ID])
		}
		rel := filepath.ToSlash(loc)
		if rel == "" || rel == "." {
			continue
		}
		total++
		// Mirror walk pruning: a directory ignore rule (e.g. "sub/") prunes the
		// whole subtree at its parent directory, so check ancestor dirs with
		// isDir=true as well as the file entry itself.
		excluded := !recursive && strings.Contains(rel, "/")
		if !excluded {
			for i := 0; i < len(rel); i++ {
				if rel[i] != '/' {
					continue
				}
				dirRel := rel[:i]
				if ignored, _ := m.Ignored(dirRel, path.Base(dirRel), true); ignored {
					excluded = true
					break
				}
			}
		}
		if !excluded {
			excluded, _ = m.Ignored(rel, path.Base(rel), false)
		}
		if excluded {
			removed++
			if len(examples) < 5 {
				examples = append(examples, rel)
			}
		}
	}
	return removed, examples, total, nil
}

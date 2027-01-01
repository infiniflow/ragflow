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

package dataset

import (
	"context"
	"errors"
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"

	"go.uber.org/zap"
)

const (
	defaultIngestionMessagesLimit = 200
	maxIngestionMessagesLimit     = 500
)

type syncCheckpointLoader interface {
	LoadSyncCheckpoint(ctx context.Context, taskID string) (*syncerconnector.SyncCheckpointState, error)
}

type downloadStatus struct {
	RunningCount int64 `json:"running_count"`
	DoneCount    int64 `json:"done_count"`
	FailCount    int64 `json:"fail_count"`
}

// IngestionMessagesResponse is one immutable run's keyset-paginated event
// stream. IDs are database event IDs and must be returned unchanged by clients
// when requesting adjacent pages.
type IngestionMessagesResponse struct {
	RunCount      int                          `json:"run_count"`
	Items         []service.IngestionEventItem `json:"items"`
	OldestID      int                          `json:"oldest_id"`
	NewestID      int                          `json:"newest_id"`
	HasMoreBefore bool                         `json:"has_more_before"`
	HasMoreAfter  bool                         `json:"has_more_after"`
	Terminal      bool                         `json:"terminal"`
}

func (d *DatasetService) GetIngestionSummary(ctx context.Context, datasetID string) (map[string]interface{}, common.ErrorCode, error) {
	if datasetID == "" {
		return nil, common.CodeDataError, errors.New(`lack of "Dataset ID"`)
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	kb, err := d.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, common.CodeDataError, fmt.Errorf("invalid Dataset ID '%s'", datasetID)
		}
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}

	status, err := d.documentDAO.GetParsingStatusByKBID(ctx, dao.DB, datasetID)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}
	downloadStatus, err := d.getDownloadStatus(ctx, datasetID)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}

	return map[string]interface{}{
		"doc_num":         kb.DocNum,
		"chunk_num":       kb.ChunkNum,
		"token_num":       kb.TokenNum,
		"status":          status,
		"download_status": downloadStatus,
	}, common.CodeSuccess, nil
}

func (d *DatasetService) getDownloadStatus(ctx context.Context, datasetID string) (downloadStatus, error) {
	connectors, err := d.connectorDAO.ListByDatasetID(ctx, dao.DB, datasetID)
	if err != nil {
		return downloadStatus{}, err
	}
	if len(connectors) == 0 {
		return downloadStatus{}, nil
	}

	sourceTypes := make([]string, 0, len(connectors))
	for _, connector := range connectors {
		sourceTypes = append(sourceTypes, service.SourceType(connector.Source, connector.ID))
	}
	doneCount, err := d.documentDAO.CountByKBAndSourceTypes(ctx, dao.DB, datasetID, sourceTypes)
	if err != nil {
		return downloadStatus{}, err
	}

	tasks, err := d.syncTaskDAO.ListDatasetSyncTasks(ctx, datasetID)
	if err != nil {
		return downloadStatus{}, err
	}

	status := downloadStatus{DoneCount: doneCount}
	latestByConnector := make(map[string]entity.SyncLogs, len(connectors))
	runningErrors := make(map[string]int64)
	loadCheckpoints := d.checkpointLoader != nil
	for _, task := range tasks {
		if _, ok := latestByConnector[task.ConnectorID]; !ok {
			latestByConnector[task.ConnectorID] = task
		}
		if task.Status != dao.SyncStatusRunning {
			continue
		}

		// Go's retry path also increments error_count for source-level errors.
		// Without a checkpoint, those retries cannot be counted as file failures.
		if task.ErrorClass == "" {
			runningErrors[task.ID] = task.ErrorCount
		}
		runningCount := task.NewDocsIndexed - runningErrors[task.ID]
		if runningCount < 0 {
			runningCount = 0
		}
		if loadCheckpoints {
			checkpoint, loadErr := d.checkpointLoader.LoadSyncCheckpoint(ctx, task.ID)
			if loadErr != nil {
				common.Warn("load dataset download checkpoint failed", zap.String("task_id", task.ID), zap.Error(loadErr))
				loadCheckpoints = false
			} else if checkpoint != nil && checkpoint.TaskID == task.ID && checkpoint.ConnectorID == task.ConnectorID && checkpoint.KBID == datasetID {
				runningCount = checkpoint.Added + checkpoint.Updated
				runningErrors[task.ID] = checkpoint.ErrorCount
			}
		}
		status.RunningCount += runningCount
	}

	for _, task := range latestByConnector {
		switch task.Status {
		case dao.SyncStatusRunning:
			status.FailCount += runningErrors[task.ID]
		case dao.SyncStatusDone:
			status.FailCount += task.ErrorCount
		}
	}
	return status, nil
}

// ListIngestionMessages returns events owned by the requested immutable
// pipeline log.
func (d *DatasetService) ListIngestionMessages(ctx context.Context, datasetID, logID string, limit int, afterID, beforeID *int) (*IngestionMessagesResponse, common.ErrorCode, error) {
	if datasetID == "" {
		return nil, common.CodeArgumentError, errors.New(`lack of "Dataset ID"`)
	}
	if logID == "" {
		return nil, common.CodeArgumentError, errors.New(`lack of "Log ID"`)
	}
	if afterID != nil && beforeID != nil {
		return nil, common.CodeArgumentError, errors.New("after_id and before_id are mutually exclusive")
	}
	if afterID != nil && *afterID <= 0 {
		return nil, common.CodeArgumentError, errors.New("after_id must be a positive integer")
	}
	if beforeID != nil && *beforeID <= 0 {
		return nil, common.CodeArgumentError, errors.New("before_id must be a positive integer")
	}
	if limit == 0 {
		limit = defaultIngestionMessagesLimit
	}
	if limit < 0 || limit > maxIngestionMessagesLimit {
		return nil, common.CodeArgumentError, fmt.Errorf("limit must be between 1 and %d", maxIngestionMessagesLimit)
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	run, err := d.pipelineLogDAO.GetByIDAndKBID(ctx, dao.DB, logID, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, common.CodeDataError, errors.New("log not found")
		}
		return nil, common.CodeServerError, fmt.Errorf("get ingestion log: %w", err)
	}
	if !isReadableIngestionLog(run) {
		return nil, common.CodeDataError, errors.New("log not found")
	}
	if err := checkIngestionLogDocumentRead(ctx, run.DocumentID); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}
	response := &IngestionMessagesResponse{}
	if run.RunCount != nil {
		response.RunCount = *run.RunCount
	}
	response.Terminal = isTerminalIngestionLogStatus(run.OperationStatus)

	page, err := dao.NewIngestionTaskLogDAO().ListEventsPageByPipelineLogID(ctx, dao.DB, logID, limit, afterID, beforeID)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("list ingestion messages: %w", err)
	}
	response.Items = make([]service.IngestionEventItem, 0, len(page.Events))
	for _, event := range page.Events {
		response.Items = append(response.Items, service.IngestionEventItemFromLog(event))
	}
	if len(response.Items) > 0 {
		response.OldestID = response.Items[0].ID
		response.NewestID = response.Items[len(response.Items)-1].ID
	}
	response.HasMoreBefore = page.HasMoreBefore
	response.HasMoreAfter = page.HasMoreAfter
	return response, common.CodeSuccess, nil
}

func isTerminalIngestionLogStatus(status string) bool {
	switch status {
	case string(entity.TaskStatusDone), string(entity.TaskStatusFail), string(entity.TaskStatusCancel), "DONE", "FAIL", "CANCEL":
		return true
	default:
		return false
	}
}

func isReadableIngestionLog(log *entity.PipelineOperationLog) bool {
	if log == nil {
		return false
	}
	if log.DocumentID == entity.DatasetLogDocumentID {
		return log.RunCount == nil
	}
	return log.RunCount == nil || *log.RunCount > 0
}

// ListSyncLogs returns paginated sync logs for connectors currently linked to an accessible dataset.
func (d *DatasetService) ListSyncLogs(ctx context.Context, datasetID string, page, pageSize int) (map[string]interface{}, common.ErrorCode, error) {
	if datasetID == "" {
		return nil, common.CodeDataError, errors.New(`lack of "Dataset ID"`)
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	if page <= 0 {
		page = common.DefaultPage
	}
	if pageSize <= 0 {
		pageSize = common.DefaultPageSize
	}

	connectors, err := d.connectorDAO.ListByDatasetID(ctx, dao.DB, datasetID)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("list dataset connectors for sync logs: %w", err)
	}
	checker := permission.NewDatabaseChecker(dao.DB)
	taskIDs := make([]string, 0)
	for _, connector := range connectors {
		connectorRef := permission.ResourceRef{Kind: permission.ResourceKindConnector, ID: connector.ID}
		scope, scopeErr := checker.Scope(ctx, permission.ScopeQuery{
			Kind:      permission.ResourceKindSyncTask,
			Parent:    connectorRef,
			Operation: permission.OperationRead,
			Entry:     &connectorRef,
			EntryOp:   permission.OperationUse,
		})
		if scopeErr != nil {
			if errors.Is(scopeErr, permission.ErrPermissionDenied) ||
				errors.Is(scopeErr, permission.ErrMembershipNotFound) ||
				errors.Is(scopeErr, permission.ErrResourceNotFound) {
				continue
			}
			code, permissionErr := permissionresponse.Normalize(scopeErr)
			return nil, code, permissionErr
		}
		if scope.Mode == permission.ScopeIDs {
			taskIDs = append(taskIDs, scope.ResourceIDs...)
		}
	}
	logs, total, err := service.ListConnectorSyncLogsByTaskIDs(ctx, d.connectorDAO, taskIDs, datasetID, (page-1)*pageSize, pageSize)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("list dataset connector sync logs: %w", err)
	}
	if logs == nil {
		logs = []*entity.ConnectorSyncLog{}
	}

	return map[string]interface{}{
		"total": total,
		"logs":  logs,
	}, common.CodeSuccess, nil
}

func (d *DatasetService) ListIngestionLogs(ctx context.Context, datasetID string, page, pageSize int, terms []dao.OrderTerm, operationStatus []string, createDateFrom, createDateTo, logType, keywords, documentID string) (map[string]interface{}, common.ErrorCode, error) {
	if datasetID == "" {
		return nil, common.CodeDataError, errors.New(`lack of "Dataset ID"`)
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}
	if logType != "dataset" && logType != "file" {
		return nil, common.CodeDataError, errors.New(`Invalid "log_type", expected "dataset" or "file"`)
	}

	if page <= 0 {
		page = common.DefaultPage
	}
	if pageSize <= 0 {
		pageSize = common.DefaultPageSize
	}

	var (
		logs  []*entity.PipelineOperationLog
		total int64
		err   error
	)
	if logType == "file" {
		readableDocuments, scopeErr := readableIngestionLogDocuments(ctx, datasetID)
		if scopeErr != nil {
			code, permissionErr := permissionresponse.Normalize(scopeErr)
			return nil, code, permissionErr
		}
		logs, total, err = d.pipelineLogDAO.GetFileLogsByKBID(ctx, dao.DB, datasetID, page, pageSize, terms, keywords, documentID, operationStatus, createDateFrom, createDateTo, readableDocuments)
	} else {
		logs, total, err = d.pipelineLogDAO.GetDatasetLogsByKBID(ctx, dao.DB, datasetID, page, pageSize, terms, operationStatus, createDateFrom, createDateTo, keywords, documentID)
	}
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("list ingestion logs: %w", err)
	}
	logIDs := make([]string, 0, len(logs))
	for _, log := range logs {
		if log != nil && log.ID != "" {
			logIDs = append(logIDs, log.ID)
		}
	}
	latestEvents, err := dao.NewIngestionTaskLogDAO().LatestEventsByPipelineLogIDs(ctx, dao.DB, logIDs)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("list latest ingestion events: %w", err)
	}

	items := make([]map[string]interface{}, 0, len(logs))
	for _, log := range logs {
		if log == nil {
			continue
		}
		latestEvent := ingestionEventItem(latestEvents[log.ID])
		if logType == "file" {
			items = append(items, fileIngestionLogToMap(log, latestEvent))
		} else {
			items = append(items, datasetIngestionLogToMap(log, latestEvent))
		}
	}

	return map[string]interface{}{
		"total": total,
		"logs":  items,
	}, common.CodeSuccess, nil
}

func (d *DatasetService) GetIngestionLog(ctx context.Context, datasetID, logID string) (map[string]interface{}, common.ErrorCode, error) {
	if datasetID == "" {
		return nil, common.CodeDataError, errors.New(`lack of "Dataset ID"`)
	}
	if logID == "" {
		return nil, common.CodeDataError, errors.New(`lack of "Log ID"`)
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	log, err := d.pipelineLogDAO.GetByIDAndKBID(ctx, dao.DB, logID, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, common.CodeDataError, errors.New("log not found")
		}
		return nil, common.CodeServerError, fmt.Errorf("get ingestion log: %w", err)
	}
	if !isReadableIngestionLog(log) {
		return nil, common.CodeDataError, errors.New("log not found")
	}
	if err := checkIngestionLogDocumentRead(ctx, log.DocumentID); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	latestEvents, err := dao.NewIngestionTaskLogDAO().LatestEventsByPipelineLogIDs(ctx, dao.DB, []string{log.ID})
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("get latest ingestion event: %w", err)
	}
	latestEvent := ingestionEventItem(latestEvents[log.ID])
	if log.DocumentID == entity.DatasetLogDocumentID {
		return datasetIngestionLogToMap(log, latestEvent), common.CodeSuccess, nil
	}
	return fileIngestionLogToMap(log, latestEvent), common.CodeSuccess, nil
}

func datasetIngestionLogToMap(log *entity.PipelineOperationLog, latestEvent *service.IngestionEventItem) map[string]interface{} {
	m := map[string]interface{}{
		"id":                     log.ID,
		"dataset_id":             log.KbID,
		"tenant_id":              log.TenantID,
		"document_id":            log.DocumentID,
		"document_name":          log.DocumentName,
		"document_suffix":        log.DocumentSuffix,
		"source_from":            log.SourceFrom,
		"task_type":              log.TaskType,
		"operation_status":       log.OperationStatus,
		"progress":               log.Progress,
		"process_begin_at":       log.ProcessBeginAt,
		"process_begin_time":     timeMillisValue(log.ProcessBeginAt),
		"process_duration":       log.ProcessDuration,
		"dsl":                    log.DSL,
		"avatar":                 log.Avatar,
		"create_time":            log.CreateTime,
		"create_date":            log.CreateDate,
		"update_time":            log.UpdateTime,
		"update_date":            log.UpdateDate,
		"latest_ingestion_event": latestEvent,
	}
	addIngestionProgressFallback(m, log, latestEvent)
	if log.PipelineID != nil {
		m["pipeline_id"] = *log.PipelineID
	}
	if log.Status != nil {
		m["status"] = *log.Status
	}
	return m
}

func fileIngestionLogToMap(log *entity.PipelineOperationLog, latestEvent *service.IngestionEventItem) map[string]interface{} {
	m := map[string]interface{}{
		"id":                     log.ID,
		"document_id":            log.DocumentID,
		"tenant_id":              log.TenantID,
		"kb_id":                  log.KbID,
		"pipeline_id":            stringPointerValue(log.PipelineID),
		"pipeline_title":         stringPointerValue(log.PipelineTitle),
		"pipeline_version_id":    stringPointerValue(log.PipelineVersionID),
		"parser_id":              log.ParserID,
		"document_name":          log.DocumentName,
		"document_suffix":        log.DocumentSuffix,
		"document_type":          log.DocumentType,
		"source_from":            log.SourceFrom,
		"progress":               log.Progress,
		"process_begin_at":       timePointerValue(log.ProcessBeginAt),
		"process_begin_time":     timeMillisValue(log.ProcessBeginAt),
		"process_duration":       log.ProcessDuration,
		"dsl":                    jsonMapValue(log.DSL),
		"task_type":              log.TaskType,
		"operation_status":       log.OperationStatus,
		"avatar":                 stringPointerValue(log.Avatar),
		"status":                 stringPointerValue(log.Status),
		"create_time":            int64PointerValue(log.CreateTime),
		"create_date":            timePointerValue(log.CreateDate),
		"update_time":            int64PointerValue(log.UpdateTime),
		"update_date":            timePointerValue(log.UpdateDate),
		"latest_ingestion_event": latestEvent,
	}
	addIngestionProgressFallback(m, log, latestEvent)
	return m
}

func addIngestionProgressFallback(values map[string]interface{}, log *entity.PipelineOperationLog, latestEvent *service.IngestionEventItem) {
	if latestEvent == nil && log.ProgressMsg != nil && *log.ProgressMsg != "" {
		values["progress_msg"] = *log.ProgressMsg
	}
}

func ingestionEventItem(event *entity.IngestionTaskLog) *service.IngestionEventItem {
	if event == nil {
		return nil
	}
	item := service.IngestionEventItemFromLog(event)
	return &item
}

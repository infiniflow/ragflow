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
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/storage"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// resolvePipelineVersionID determines which canvas version to bind for a
// dataset/document in Pipeline mode. When a specific version is requested it
// must belong to the bound pipeline; otherwise the latest version of the bound
// canvas is used. BuiltIn mode (no pipelineID) yields nil.
func resolvePipelineVersionID(ctx context.Context, db *gorm.DB, pipelineID *string, requestedVersionID *string) (*string, error) {
	if pipelineID == nil || strings.TrimSpace(*pipelineID) == "" {
		return nil, nil
	}
	canvasID := strings.TrimSpace(*pipelineID)
	if requestedVersionID != nil && strings.TrimSpace(*requestedVersionID) != "" {
		v, err := dao.NewUserCanvasVersionDAO().GetByID(ctx, db, strings.TrimSpace(*requestedVersionID))
		if err != nil {
			if errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
				return nil, fmt.Errorf("pipeline version %s not found: %w", *requestedVersionID, service.ErrPipelineVersionMissing)
			}
			return nil, fmt.Errorf("load pipeline version %s: %w", *requestedVersionID, err)
		}
		if v.UserCanvasID != canvasID {
			return nil, fmt.Errorf("pipeline version %s does not belong to canvas %s: %w", *requestedVersionID, canvasID, service.ErrPipelineVersionMissing)
		}
		return requestedVersionID, nil
	}
	if v, err := dao.NewUserCanvasVersionDAO().GetLatest(ctx, db, canvasID); err == nil && v != nil {
		return &v.ID, nil
	}
	return nil, nil
}

// CreateDataset validates the caller's tenant and parser settings before persisting a dataset.
func (d *DatasetService) CreateDataset(ctx context.Context, req *service.CreateDatasetRequest) (map[string]interface{}, common.ErrorCode, error) {
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	tenantID := strings.TrimSpace(permission.TenantIDFromContext(ctx))
	if tenantID == "" {
		tenantID = userID
	}
	if tenantID == "" || userID == "" {
		return nil, common.CodeUnauthorized, errors.New("user id and tenant id are required")
	}
	if !common.IsValidString(req.Name) {
		return nil, common.CodeDataError, errors.New("dataset name must be string")
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, common.CodeDataError, errors.New("dataset name can't be empty")
	}
	if utf8.RuneCountInString(name) > entity.DatasetNameLimit {
		return nil, common.CodeDataError, fmt.Errorf("dataset name length is %d which is larger than %d", utf8.RuneCountInString(name), entity.DatasetNameLimit)
	}

	tenant, err := d.tenantDAO.GetByID(ctx, dao.DB, tenantID)
	if err != nil || tenant == nil {
		return nil, common.CodeDataError, errors.New("tenant not found")
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckTenant(ctx, tenantID, permission.TenantMember); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckFeature(ctx, "dataset", permission.ActionWrite); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	// parse_type is required on dataset creation: it explicitly selects BuiltIn
	// (1) or Pipeline (2) mode. This replaces the previous silent default to
	// BuiltIn when the field was omitted. FromRequest validates the
	// parse_type/parser_id/pipeline_id triple; Resolve enforces that a selection
	// is actually present (current is nil on create).
	sel, err := service.FromRequest(req.ParseType, req.ParserID, req.PipelineID)
	if err != nil {
		return nil, common.CodeDataError, err
	}
	if _, err = service.Resolve(nil, sel); err != nil {
		return nil, common.CodeDataError, err
	}
	if sel.IsBuiltIn() && req.PipelineID != nil {
		req.PipelineID = nil
	}
	if sel.IsPipeline() && req.ParserID != nil {
		req.ParserID = nil
	}

	parserID := string(entity.ParserTypeGeneral)
	visibility := "me"
	embeddingModel := ""
	var language *string
	pipelineID := req.PipelineID

	if req.Permission != nil {
		visibility = strings.TrimSpace(*req.Permission)
		if visibility != "me" && visibility != "team" {
			return nil, common.CodeDataError, errors.New("Input should be 'me' or 'team'")
		}
	}
	if req.ParserID != nil {
		canonicalID, err := canonicalDatasetParserID(strings.TrimSpace(*req.ParserID))
		if err != nil {
			return nil, common.CodeDataError, err
		}
		parserID = canonicalID
		pipelineID = nil
	}
	if req.PipelineID != nil {
		normalizedPipelineID, err := normalizeDatasetPipelineID(*req.PipelineID)
		if err != nil {
			return nil, common.CodeDataError, err
		}
		pipelineID = normalizedPipelineID
		if pipelineID != nil && strings.TrimSpace(*pipelineID) != "" {
			parserID = ""
		}
	}
	if req.EmbeddingModel != nil {
		embeddingModel = strings.TrimSpace(*req.EmbeddingModel)
		if err = validateDatasetEmbeddingModel(embeddingModel); err != nil {
			return nil, common.CodeDataError, err
		}
	}
	if req.Language != nil {
		normalized, err := normalizeDatasetLanguage(*req.Language)
		if err != nil {
			return nil, common.CodeDataError, err
		}
		language = &normalized
	}

	if pipelineID != nil && strings.TrimSpace(*pipelineID) != "" {
		if ok, err := canvasAccessibleForUser(ctx, strings.TrimSpace(*pipelineID)); err != nil {
			return nil, common.CodeServerError, err
		} else if !ok {
			return nil, common.CodeDataError, errors.New("canvas is not accessible")
		}
	}

	if req.ParserConfig != nil {
		dropped, err := ValidateParserConfig(req.ParserConfig)
		if len(dropped) > 0 {
			common.Warn("dropping unscoped (flat) parser_config keys; keys must be component-scoped (contain ':')",
				zap.Strings("keys", dropped),
				zap.String("tenant_id", tenantID),
			)
		}
		if err != nil {
			return nil, common.CodeArgumentError, err
		}
		if err := pipelinepkg.NormalizeParserConfigPages(req.ParserConfig); err != nil {
			return nil, common.CodeArgumentError, err
		}
		if err := validateDeclaredTimePrecisions(req.ParserConfig); err != nil {
			return nil, common.CodeDataError, err
		}
	}
	isPipeline := pipelineID != nil && strings.TrimSpace(*pipelineID) != ""
	// design C5/G3: an empty version in Pipeline mode is no longer auto-backfilled
	// to the canvas latest; the Save is rejected so the UI can show the red Missing
	// badge and surface the "版本信息缺失" error. BuiltIn mode (no canvas bound) is
	// exempt.
	if isPipeline && (req.PipelineVersionID == nil || strings.TrimSpace(*req.PipelineVersionID) == "") {
		return nil, common.CodeBadRequest, service.ErrPipelineVersionEmpty
	}
	pipelineVersionID, verr := resolvePipelineVersionID(ctx, dao.DB, pipelineID, req.PipelineVersionID)
	if verr != nil {
		return nil, common.CodeBadRequest, verr
	}
	dslJSON, dslErr := service.LoadPipelineDSL(ctx, isPipeline, parserID, pipelineID, pipelineVersionID)
	parserConfig := entity.JSONMap{}
	if dslErr != nil {
		common.Warn("failed to load pipeline DSL for building parser_config",
			zap.String("parserID", parserID), zap.Error(dslErr))
	} else {
		var buildErr error
		parserConfig, buildErr = pipelinepkg.BuildParserConfig(dslJSON, req.ParserConfig)
		if buildErr != nil {
			return nil, common.CodeArgumentError, buildErr
		}
	}

	// Preserve the public default shape without overriding pipeline delimiters
	// unless the request explicitly configures parent_child.
	parentChild := resolveParentChild(req.ParserConfig)
	parentChildConfigured := parentChild != nil
	if parentChild == nil {
		parentChild = map[string]interface{}{
			"use_parent_child":   false,
			"children_delimiter": "\n",
		}
	}
	// Scope parent_child onto every chunker node (component-scoped); no flat key.
	for componentID, value := range parserConfig {
		if !pipelinepkg.IsChunkerComponent(componentID) {
			continue
		}
		params, ok := value.(map[string]interface{})
		if !ok {
			params = map[string]interface{}{}
			parserConfig[componentID] = params
		}
		params["parent_child"] = parentChild
	}

	parentChildConfig := map[string]interface{}{}
	if req.ParserConfig != nil {
		for componentID, value := range req.ParserConfig {
			if pipelinepkg.IsChunkerComponent(componentID) {
				parentChildConfig[componentID] = value
			}
		}
	}
	if parentChildConfigured {
		pipelinepkg.ApplyParentChildChunkerConfig(parserConfig, parentChildConfig)
	}

	var parserConfigMap map[string]interface{} = parserConfig

	modelFactory := service.NewModelFactory()
	modelCtx := permission.WithTenantID(ctx, tenantID)
	embdID, tenantEmbdID := "", ""
	if embeddingModel == "" {
		// A gp- default must round-trip unchanged into both columns. Resolving
		// it here would pin the dataset to whichever member the picker chose and
		// strip the group's failover provenance.
		if defaultRef, refErr := modelFactory.DefaultModelReference(modelCtx, entity.ModelTypeEmbedding); refErr == nil {
			if _, isGroup := common.ParseGroupModelRef(defaultRef); isGroup {
				embdID = defaultRef
				tenantEmbdID = defaultRef
			}
		}
		if tenantEmbdID == "" {
			embeddingInfo, embeddingErr := modelFactory.ResolveDefaultInfo(modelCtx, entity.ModelTypeEmbedding)
			if embeddingErr == nil {
				embdID = service.ModelReference(embeddingInfo)
				tenantEmbdID = embeddingInfo.ID
			} else if !errors.Is(embeddingErr, service.ErrNoDefaultModel) {
				return nil, common.CodeServerError, embeddingErr
			}
		}
	}
	if embeddingModel != "" {
		ok, message := d.verifyEmbeddingAvailability(ctx, embeddingModel, tenantID)
		if !ok {
			return nil, common.CodeDataError, errors.New(message)
		}
		embdID = embeddingModel
		tenantEmbdID = ""
		if _, isGroup := common.ParseGroupModelRef(embeddingModel); isGroup {
			tenantEmbdID = embeddingModel
		}
	}
	if embdID != "" && tenantEmbdID == "" {
		target, err := modelFactory.ResolveInfo(modelCtx, entity.ModelTypeEmbedding, embdID)
		if err == nil {
			tenantEmbdID = target.ID
		} else {
			return nil, common.CodeDataError, err
		}
	}
	// embd_id is authoritative: persist the resolved row id / gp- reference
	// there too, keeping tenant_embd_id in sync for the dual-write window.
	embdID = service.ModelWriteRef(embdID, tenantEmbdID)

	kbID := common.GenerateToken()
	status := string(entity.StatusValid)
	// Fall back to a numbered name when the requested one is already taken.
	dedupedName, dedupeErr := d.dedupeDatasetName(ctx, name, tenantID)
	if dedupeErr != nil {
		return nil, common.CodeServerError, dedupeErr
	}
	name = dedupedName

	llmID := ""
	// A gp- default must keep its group reference: ResolveDefaultInfo picks
	// the group's first active member and stamps that member's name into the
	// extractor/compiler llm_id — the UI then echoes a member name where the
	// group name is expected, and parse time loses the group's failover
	// provenance. Same pattern as search.go's completion-plan default.
	if ref, refErr := modelFactory.DefaultModelReference(modelCtx, entity.ModelTypeChat); refErr == nil {
		if _, isGroup := common.ParseGroupModelRef(ref); isGroup {
			llmID = ref
		}
	}
	if llmID == "" {
		chatInfo, chatErr := modelFactory.ResolveDefaultInfo(modelCtx, entity.ModelTypeChat)
		if chatErr == nil {
			llmID = service.ModelReference(chatInfo)
		} else if !errors.Is(chatErr, service.ErrNoDefaultModel) {
			return nil, common.CodeServerError, chatErr
		}
	}
	parserConfig = service.ApplyComponentScopedParserConfig(parserConfig, llmID)

	kb := &entity.Knowledgebase{
		ID:                kbID,
		PipelineVersionID: pipelineVersionID,
		Name:              name,
		UserID:            userID,
		TenantID:          tenantID,
		CreatedBy:         userID,
		ParserID:          parserID,
		PipelineID:        pipelineID,
		ParserConfig:      entity.JSONMap(parserConfigMap),
		Permission:        visibility,
		Language:          language,
		EmbdID:            embdID,
		TenantEmbdID:      stringPtrIfNotEmpty(tenantEmbdID),
		Status:            &status,
	}

	if err = dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := d.kbDAO.Create(ctx, tx, kb); err != nil {
			return err
		}
		if err := permission.NewDatabaseChecker(tx).GrantResourceOwner(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: kb.ID}); err != nil {
			return err
		}
		// Version 0 describes the dataset as created, so every later change has a
		// starting point to diff against and restore to.
		return d.seedDatasetBaselineVersionTxEE(ctx, tx, kb, userID)
	}); err != nil {
		if dao.IsDuplicateKeyErr(err) {
			return nil, common.CodeDataError, fmt.Errorf("dataset name '%s' already exists", name)
		}
		// Surface the real underlying DB error instead of masking it. The
		// generic "failed to save dataset" message made schema/constraint
		// mismatches in the go scheme impossible to diagnose in CI.
		common.Error("failed to save dataset", err, zap.String("name", name), zap.String("tenant_id", tenantID))
		return nil, common.CodeServerError, fmt.Errorf("failed to save dataset: %w", err)
	}

	createdKB, err := d.kbDAO.GetByID(ctx, dao.DB, kbID)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("load created dataset: %w", err)
	}
	if createdKB == nil {
		return nil, common.CodeServerError, errors.New("dataset created failed")
	}

	return datasetToMap(ctx, createdKB), common.CodeSuccess, nil
}

// dedupeDatasetName returns a non-colliding dataset name within the tenant,
// appending (1), (2), ... when the requested name is already taken.
func (d *DatasetService) dedupeDatasetName(ctx context.Context, name, tenantID string) (string, error) {
	return common.UniqueName(name, entity.DatasetNameLimit, func(candidate string) (bool, error) {
		return d.kbDAO.NameExists(ctx, dao.DB, tenantID, candidate)
	})
}

// GetDataset hides inaccessible datasets and enriches authorized results with size and connector data.
func (d *DatasetService) GetDataset(ctx context.Context, datasetID string) (map[string]interface{}, common.ErrorCode, error) {
	datasetID = strings.TrimSpace(datasetID)
	if datasetID == "" {
		return nil, common.CodeDataError, errors.New("lack of \"Dataset ID\"")
	}

	// No UUID validation up front: any unknown or malformed id fails the
	// lookup/permission check with the normalized hidden error.
	normalizedID, err := normalizeDatasetID(datasetID)
	if err != nil {
		code, permissionErr := permissionresponse.NormalizeHidden(permission.ErrResourceNotFound)
		return nil, code, permissionErr
	}
	datasetID = normalizedID

	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		code, permissionErr := permissionresponse.NormalizeHidden(err)
		return nil, code, permissionErr
	}

	kb, err := d.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if err != nil || kb == nil {
		code, permissionErr := permissionresponse.NormalizeHidden(permission.ErrResourceNotFound)
		return nil, code, permissionErr
	}

	data := datasetToMap(ctx, kb)
	access, err := permission.NewDatabaseChecker(dao.DB).ResolveAccess(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindDataset,
		ID:   kb.ID,
	})
	if err != nil {
		code, permissionErr := permissionresponse.NormalizeHidden(err)
		return nil, code, permissionErr
	}
	data["operator_permission"] = access.PermissionMask

	size, err := d.documentDAO.SumSizeByDatasetID(ctx, dao.DB, datasetID)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}
	data["size"] = size

	connectors, err := d.connectorDAO.ListByDatasetID(ctx, dao.DB, datasetID)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}
	data["connectors"] = datasetConnectorsOrEmpty(connectors)

	return data, common.CodeSuccess, nil
}

// DeleteDatasets limits deletion to authorized resources; delete-all remains tenant-scoped and owner-only.
func (d *DatasetService) DeleteDatasets(ctx context.Context, ids []string, deleteAll bool) (map[string]interface{}, common.ErrorCode, error) {
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	tenantID := strings.TrimSpace(permission.TenantIDFromContext(ctx))
	if tenantID == "" {
		tenantID = userID
	}
	if userID == "" {
		return nil, common.CodeUnauthorized, errors.New("user id is required")
	}

	normalizedIDs := make([]string, 0, len(ids))
	seenIDs := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		normalizedID, err := normalizeDatasetID(id)
		if err != nil {
			return nil, common.CodeArgumentError, err
		}
		if _, seen := seenIDs[normalizedID]; seen {
			continue
		}
		seenIDs[normalizedID] = struct{}{}
		normalizedIDs = append(normalizedIDs, normalizedID)
	}

	checker := permission.NewDatabaseChecker(dao.DB)
	// Delete-all is tenant-scoped and remains an owner-only operation.
	if len(normalizedIDs) == 0 {
		if !deleteAll {
			return map[string]interface{}{"deleted": []string{}}, common.CodeSuccess, nil
		}
		if tenantID == "" {
			return nil, common.CodeUnauthorized, errors.New("tenant id is required to delete all datasets")
		}
		if err := service.CheckDatasetRole(ctx, permission.ActionWrite); err != nil {
			code, permissionErr := permissionresponse.Normalize(err)
			return nil, code, permissionErr
		}
		if err := checker.CheckTenant(ctx, tenantID, permission.TenantOwner); err != nil {
			code, permissionErr := permissionresponse.Normalize(err)
			return nil, code, permissionErr
		}
		kbs, err := d.kbDAO.Query(ctx, dao.DB, map[string]interface{}{"tenant_id": tenantID})
		if err != nil {
			return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
		}
		for _, kb := range kbs {
			normalizedIDs = append(normalizedIDs, kb.ID)
		}
	}

	refs := make([]permission.ResourceRef, 0, len(normalizedIDs))
	for _, id := range normalizedIDs {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: id})
	}
	accessible, err := checker.FilterResources(ctx, refs, permission.OperationDelete)
	if err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}
	accessibleIDs := make(map[string]struct{}, len(accessible))
	for _, ref := range accessible {
		accessibleIDs[ref.ID] = struct{}{}
	}

	accessibleIDsInOrder := make([]string, 0, len(accessibleIDs))
	for _, id := range normalizedIDs {
		if _, ok := accessibleIDs[id]; ok {
			accessibleIDsInOrder = append(accessibleIDsInOrder, id)
		}
	}
	loaded, loadErr := service.LoadKBsInOrder(ctx, dao.DB, d.kbDAO, accessibleIDsInOrder)
	if loadErr != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", loadErr)
	}

	kbs := make([]*entity.Knowledgebase, 0, len(accessibleIDsInOrder))
	unauthorizedIDs := make([]string, 0)
	for i, kb := range loaded {
		if kb == nil {
			unauthorizedIDs = append(unauthorizedIDs, accessibleIDsInOrder[i])
			continue
		}
		kbs = append(kbs, kb)
	}
	for _, id := range normalizedIDs {
		if _, ok := accessibleIDs[id]; !ok {
			unauthorizedIDs = append(unauthorizedIDs, id)
		}
	}
	if len(unauthorizedIDs) > 0 {
		_, permissionErr := permissionresponse.Normalize(permission.ErrPermissionDenied)
		return nil, common.CodeForbidden, permissionErr
	}

	successCount := 0
	for _, kb := range kbs {
		// Stop in-flight ingestion before removing the rows and objects it uses.
		// This waits, so it stays outside the delete transaction.
		if err := d.stopDatasetIngestionTasks(ctx, kb, datasetNameAndID(kb)); err != nil {
			return nil, common.CodeServerError, err
		}
		plan, err := d.DeleteDatasetTx(ctx, dao.DB, kb)
		if err != nil {
			common.Warn("DeleteDatasetTx failed", zap.String("dataset", datasetNameAndID(kb)), zap.String("kb_id", kb.ID), zap.Error(err))
			return nil, common.CodeServerError, err
		}
		// dao.DB is a standalone handle: DeleteDatasetTx committed on return, so
		// it is now safe to remove the non-transactional external resources.
		d.CleanupDatasetExternal(ctx, plan)
		successCount++
	}

	return map[string]interface{}{
		"success_count": successCount,
		"errors":        []string{},
	}, common.CodeSuccess, nil
}

// DatasetCleanupPlan is the immutable snapshot of the external resources that
// belong to a dataset. DeleteDatasetTx collects it inside the DB transaction;
// the caller then passes it to CleanupDatasetExternal exactly once, after the
// handle has really committed. Discard the plan if the transaction rolls back.
type DatasetCleanupPlan struct {
	KBID         string
	TenantID     string
	DatasetName  string
	DocLocations []string
	DocIDs       []string
}

// DeleteDatasetTx deletes a dataset's metadata rows through the caller-supplied
// db handle and returns a snapshot of the external resources to clean up. The
// caller must invoke CleanupDatasetExternal after db has really committed:
// pass dao.DB for a standalone delete (committed on return), or, when db is a
// transaction handle, wait for the outer transaction to commit. If the caller
// rolls back, discard the returned plan — no external cleanup will have run,
// leaving storage/index data behind but never a row pointing at deleted data.
// Only DB mutations happen here; storage and engine cleanup are intentionally
// deferred so they cannot be observed by a rolled-back transaction.
func (d *DatasetService) DeleteDatasetTx(ctx context.Context, db *gorm.DB, kb *entity.Knowledgebase) (DatasetCleanupPlan, error) {
	var plan DatasetCleanupPlan
	db = db.WithContext(ctx)
	datasetNameID := datasetNameAndID(kb)

	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := prepareDatasetDeletionTx(ctx, tx, kb.ID); err != nil {
			return err
		}
		// Match the run-identity paths: lock documents before ingestion tasks.
		// Project only the columns the external cleanup needs.
		var documents []entity.Document
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "name", "location").Where("kb_id = ?", kb.ID).Order("id").Find(&documents).Error; err != nil {
			return fmt.Errorf("lock documents for dataset %s: %w", kb.ID, err)
		}
		plan = DatasetCleanupPlan{KBID: kb.ID, TenantID: kb.TenantID, DatasetName: datasetNameID, DocIDs: extractDocIDs(documents)}
		for _, document := range documents {
			if document.Location == nil || *document.Location == "" {
				continue
			}
			plan.DocLocations = append(plan.DocLocations, *document.Location)
		}
		docIDs := plan.DocIDs

		// Serialize cleanup with event writers on the task rows before deleting logs.
		var ingestionTaskIDs []string
		if err := tx.Model(&entity.IngestionTask{}).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("dataset_id = ?", kb.ID).Order("id").Pluck("id", &ingestionTaskIDs).Error; err != nil {
			return fmt.Errorf("lock ingestion tasks for dataset %s: %w", kb.ID, err)
		}
		if len(ingestionTaskIDs) > 0 {
			if err := tx.Where("task_id IN ?", ingestionTaskIDs).Delete(&entity.IngestionTaskLog{}).Error; err != nil {
				return fmt.Errorf("delete ingestion task logs for dataset %s: %w", kb.ID, err)
			}
			if err := tx.Where("id IN ?", ingestionTaskIDs).Delete(&entity.IngestionTask{}).Error; err != nil {
				return fmt.Errorf("delete ingestion tasks for dataset %s: %w", kb.ID, err)
			}
		}

		// Delete index tasks referencing this KB.
		if taskIDs := datasetIndexTaskIDs(kb); len(taskIDs) > 0 {
			if err := tx.Where("id IN ?", taskIDs).Delete(&entity.Task{}).Error; err != nil {
				return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
			}
		}

		if len(docIDs) > 0 {
			var mappings []entity.File2Document
			if err := tx.Where("document_id IN ?", docIDs).Find(&mappings).Error; err != nil {
				return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
			}
			fileIDs := extractUniqueFileIDs(mappings)

			if err := tx.Where("doc_id IN ?", docIDs).Delete(&entity.Task{}).Error; err != nil {
				return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
			}
			if err := tx.Where("document_id IN ?", docIDs).Delete(&entity.File2Document{}).Error; err != nil {
				return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
			}
			if len(fileIDs) > 0 {
				var files []entity.File
				if err := tx.Where("id IN ?", fileIDs).Find(&files).Error; err != nil {
					return fmt.Errorf("load dataset files for %s: %w", kb.ID, err)
				}
				generatedIDs := make([]string, 0, len(files))
				for _, file := range files {
					if file.SourceType == string(entity.FileSourceKnowledgebase) || dao.IsMirrorRow(&file) {
						generatedIDs = append(generatedIDs, file.ID)
					}
				}
				if len(generatedIDs) > 0 {
					if err := tx.Unscoped().Where("id IN ?", generatedIDs).
						Where("NOT EXISTS (SELECT 1 FROM file2document WHERE file2document.file_id = file.id)").
						Delete(&entity.File{}).Error; err != nil {
						return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
					}
				}
			}
			if err := tx.Where("id IN ?", docIDs).Delete(&entity.Document{}).Error; err != nil {
				return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
			}
		}

		if err := retainDatasetFolderAncestry(tx, kb.ID, kb.TenantID); err != nil {
			return err
		}

		// Delete generated folders that no longer have surviving children.
		if err := tx.Unscoped().
			Where("type = ? AND dataset_id = ? AND tenant_id = ?",
				"folder", kb.ID, kb.TenantID).
			Delete(&entity.File{}).Error; err != nil {
			return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
		}

		// Delete first to serialize timer writes on the dataset row before cleanup.
		if err := tx.Where("id = ?", kb.ID).Delete(&entity.Knowledgebase{}).Error; err != nil {
			return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
		}
		if err := deleteDatasetAvailabilityTxEE(ctx, tx, kb.ID); err != nil {
			return fmt.Errorf("delete dataset availability: %w", err)
		}
		// The recorded metadata field types are scoped to this dataset: nothing can
		// write against them once its row is gone, and a dataset recreated under the
		// same name gets a new id.
		if err := tx.Where("kb_id = ?", kb.ID).Delete(&entity.DatasetMetadataCheck{}).Error; err != nil {
			return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
		}
		if err := tx.Where("kb_id = ?", kb.ID).Delete(&entity.DatasetMetadataField{}).Error; err != nil {
			return fmt.Errorf("delete dataset error for %s: %w", kb.ID, err)
		}
		// The history names a dataset that no longer exists, so nothing can
		// restore it; drop it in the same transaction.
		if err := d.deleteDatasetVersionsTxEE(ctx, tx, kb.ID); err != nil {
			return fmt.Errorf("delete dataset error for %s", kb.ID)
		}
		// The per-chunk history and index state of the removed documents have no
		// other collector: the removed-document cleanup only walks removal rows,
		// and a dataset delete never writes one.
		if err := deleteDatasetChunkRuntimeTxEE(ctx, tx, kb.ID); err != nil {
			return fmt.Errorf("delete dataset content history for %s: %w", kb.ID, err)
		}
		// A dataset that disappears must not leave a source binding behind: the
		// orphan binding would block re-using the same folder (it looks like an
		// overlap) and keep scheduling scans for a dataset that is gone.
		if err := deleteDatasetConnectorBindingsTx(ctx, tx, kb.ID); err != nil {
			return fmt.Errorf("delete dataset source bindings for %s: %w", kb.ID, err)
		}
		return nil
	}); err != nil {
		return plan, err
	}
	return plan, nil
}

func prepareDatasetDeletionTx(ctx context.Context, tx *gorm.DB, datasetID string) error {
	if err := service.RejectDatasetWriteDuringOwnershipTransfer(ctx, tx, datasetID); err != nil {
		return err
	}
	if err := deleteKnowledgebasePermissionConfigEE(ctx, tx, datasetID); err != nil {
		return fmt.Errorf("delete knowledgebase permission config for %s: %w", datasetID, err)
	}
	return nil
}

func retainDatasetFolderAncestry(tx *gorm.DB, datasetID, tenantID string) error {
	// Keep surviving children's ancestry: local blob buckets use the parent folder ID.
	var folders []entity.File
	if err := tx.Where("type = ? AND dataset_id = ? AND tenant_id = ?", "folder", datasetID, tenantID).Find(&folders).Error; err != nil {
		return fmt.Errorf("load dataset folders for %s: %w", datasetID, err)
	}
	if len(folders) == 0 {
		return nil
	}
	parents := make(map[string]string, len(folders))
	folderIDs := make([]string, 0, len(folders))
	for _, folder := range folders {
		parents[folder.ID] = folder.ParentID
		folderIDs = append(folderIDs, folder.ID)
	}
	var survivingParents []string
	if err := tx.Model(&entity.File{}).Where("parent_id IN ? AND id NOT IN ?", folderIDs, folderIDs).Distinct().Pluck("parent_id", &survivingParents).Error; err != nil {
		return fmt.Errorf("load surviving dataset children for %s: %w", datasetID, err)
	}
	retained := make(map[string]bool)
	for _, parentID := range survivingParents {
		for {
			next, bound := parents[parentID]
			if !bound || retained[parentID] {
				break
			}
			retained[parentID] = true
			parentID = next
		}
	}
	retainedIDs := make([]string, 0, len(retained))
	for id := range retained {
		retainedIDs = append(retainedIDs, id)
	}
	if len(retainedIDs) == 0 {
		return nil
	}
	if err := tx.Model(&entity.File{}).Where("id IN ?", retainedIDs).Updates(map[string]interface{}{
		"dataset_id": nil, "source_type": "", "source_identity": nil, "source_locator": nil,
	}).Error; err != nil {
		return fmt.Errorf("retain dataset folder ancestry for %s: %w", datasetID, err)
	}
	return nil
}

// deleteDatasetConnectorBindingsTx removes the dataset's source bindings and
// any local folder source that was theirs alone. Cloud connectors are kept even
// when unbound: they are user-configured accounts, not per-dataset resources.
func deleteDatasetConnectorBindingsTx(ctx context.Context, tx *gorm.DB, kbID string) error {
	var bindings []entity.Connector2Kb
	if err := tx.WithContext(ctx).Where("kb_id = ?", kbID).Find(&bindings).Error; err != nil {
		return err
	}
	if len(bindings) == 0 {
		return nil
	}
	connectorIDs := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		connectorIDs = append(connectorIDs, binding.ConnectorID)
	}
	if err := tx.WithContext(ctx).Where("kb_id = ?", kbID).Delete(&entity.Connector2Kb{}).Error; err != nil {
		return err
	}
	for _, connectorID := range connectorIDs {
		var remaining int64
		if err := tx.WithContext(ctx).Model(&entity.Connector2Kb{}).
			Where("connector_id = ?", connectorID).Count(&remaining).Error; err != nil {
			return err
		}
		if remaining > 0 {
			continue
		}
		var connector entity.Connector
		if err := tx.WithContext(ctx).Where("id = ?", connectorID).First(&connector).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return err
		}
		if connector.Source != "filesystem" {
			continue
		}
		// The mirrored file rows and the queue entries belong to the source, not
		// to the dataset: with the last binding gone they would be orphans that
		// the next File page listing cannot place (their parent folder is being
		// deleted) and that keep a task pointed at a dataset that no longer
		// exists.
		sourceType := "filesystem/" + connectorID
		var linkedDocuments int64
		if err := tx.Model(&entity.Document{}).Where("source_type = ?", sourceType).Count(&linkedDocuments).Error; err != nil {
			return err
		}
		if linkedDocuments > 0 {
			continue
		}
		if err := tx.WithContext(ctx).Unscoped().
			Where("source_type = ?", sourceType).
			Where("NOT EXISTS (SELECT 1 FROM file2document WHERE file2document.file_id = file.id)").
			Delete(&entity.File{}).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).
			Where("connector_id = ?", connectorID).Delete(&entity.SyncLogs{}).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Where("id = ?", connectorID).Delete(&entity.Connector{}).Error; err != nil {
			return err
		}
	}
	return nil
}

// CleanupDatasetExternal removes the non-transactional resources of a deleted
// dataset: storage objects and the dataset bucket, engine chunks/metadata, and
// EE metadata states. Call this only after the handle behind plan has really
// committed. The operation is idempotent — already-missing objects and buckets
// are WARNed and skipped — so a caller may safely replay it. Failures are
// logged, not returned: the DB delete is already committed and cannot be undone.
func (d *DatasetService) CleanupDatasetExternal(ctx context.Context, plan DatasetCleanupPlan) {
	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		common.Error("Dataset cleanup skipped: storage not initialized", nil, zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID))
		return
	}
	// Cleanup runs after the DB commit. Once the rows are gone there is no
	// retry path, so the cleanup must not be truncated by the request lifecycle:
	// a client disconnect cancels ctx, and the API write deadline (180 s) is
	// shorter than this budget. Detach from the request and give cleanup its own
	// full 5-minute window, matching the post-commit pattern in document/chunk.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	for _, location := range plan.DocLocations {
		exists, err := storageImpl.ObjectExists(cleanupCtx, plan.KBID, location)
		if err != nil {
			common.Error("Dataset cleanup could not check object", err, zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID), zap.String("location", location))
			continue
		}
		if !exists {
			common.Warn("Dataset document object already missing", zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID), zap.String("location", location))
			continue
		}
		if err := storageImpl.Remove(cleanupCtx, plan.KBID, location); err != nil {
			common.Error("Dataset cleanup could not remove object", err, zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID), zap.String("location", location))
			continue
		}
		common.Info("Removed dataset document object", zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID), zap.String("location", location))
	}
	exists, err := storageImpl.BucketExistsWithError(cleanupCtx, plan.KBID)
	if err != nil {
		common.Error("Dataset cleanup could not check bucket", err, zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID))
	} else if !exists {
		common.Warn("Dataset bucket already missing", zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID))
	} else if kept, err := storage.RemoveLogicalBucket(cleanupCtx, storageImpl, plan.KBID); err != nil {
		common.Error("Dataset cleanup could not remove bucket", err, zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID))
	} else if kept {
		// A shared physical bucket is refused, not missing. Its objects above are
		// this dataset's own and are already gone; the bucket holds other
		// datasets' objects, so keeping it is the outcome, not a failure to clean
		// up. Its chunk images still have to go with the dataset, and the chunk
		// index that names them is dropped below, so read it while it is there.
		common.Info("Kept shared dataset bucket", zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID))
		d.removeChunkImages(cleanupCtx, storageImpl, plan)
	} else {
		common.Info("Removed dataset bucket", zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID))
	}
	d.deleteDatasetEngineData(cleanupCtx, &entity.Knowledgebase{ID: plan.KBID, TenantID: plan.TenantID})
	// The metadata values of the removed documents live in the document engine,
	// which the DB transaction cannot reach: drop them once the rows that named
	// them are committed away.
	deleteDatasetMetadataStatesEE(cleanupCtx, plan.KBID)
	common.Info("Deleted dataset", zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID))
}

func datasetNameAndID(kb *entity.Knowledgebase) string {
	if kb.Name == "" {
		return kb.ID
	}
	return fmt.Sprintf("%s (%s)", kb.Name, kb.ID)
}

// ListDatasets applies resource permissions before pagination and intersects an optional access user's scope.
func (d *DatasetService) ListDatasets(ctx context.Context, id, name string, page, pageSize int, terms []dao.OrderTerm, keywords string, ownerIDs []string, accessUserID, parserID string, ids []string, permissionFilter int32) ([]map[string]interface{}, int64, common.ErrorCode, error) {
	id = strings.TrimSpace(id)
	accessUserID = strings.TrimSpace(accessUserID)
	if id != "" && len(ids) > 0 {
		return nil, 0, common.CodeDataError, fmt.Errorf("should not provide both 'id':%s and 'ids':%s", id, pythonStringListRepr(ids))
	}
	if id != "" {
		normalizedID, err := normalizeDatasetID(id)
		if err != nil {
			return nil, 0, common.CodeArgumentError, err
		}
		id = normalizedID
	}

	name = strings.TrimSpace(name)

	if page <= 0 {
		page = common.DefaultPage
	}
	if pageSize <= 0 {
		pageSize = common.DefaultPageSize
	}

	terms = keepDatasetOrderTerms(terms)

	keywords = strings.TrimSpace(keywords)
	parserID = strings.TrimSpace(parserID)

	filteredOwnerIDs := make([]string, 0, len(ownerIDs))
	seenOwnerIDs := make(map[string]struct{}, len(ownerIDs))
	for _, ownerID := range ownerIDs {
		ownerID = strings.TrimSpace(ownerID)
		if ownerID == "" {
			continue
		}
		if _, exists := seenOwnerIDs[ownerID]; exists {
			continue
		}
		seenOwnerIDs[ownerID] = struct{}{}
		filteredOwnerIDs = append(filteredOwnerIDs, ownerID)
	}

	var kbs []*entity.KnowledgebaseListItem
	var total int64
	var deniedIDs []string
	operatorPermissions := make(map[string]int32)
	err := dao.DB.Transaction(func(tx *gorm.DB) error {
		checker := permission.NewDatabaseChecker(tx)
		accessCtx, hasAccessUser := accessUserContext(ctx, accessUserID)
		checkAccessAs := func(checkCtx context.Context, datasetID string) error {
			dependency := permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}
			return checker.CheckResource(checkCtx, dependency, permission.OperationRead)
		}
		checkAccess := func(datasetID string) error {
			if err := checkAccessAs(ctx, datasetID); err != nil {
				return err
			}
			if hasAccessUser {
				return checkAccessAs(accessCtx, datasetID)
			}
			return nil
		}
		listQuery := tx.WithContext(ctx).Model(&entity.Knowledgebase{})
		var resourceIDs []string

		switch {
		case id != "":
			checkErr := checkAccess(id)
			if checkErr != nil {
				return checkErr
			}
			listQuery = listQuery.Where("knowledgebase.id = ?", id)
		case len(ids) > 0:
			refs := make([]permission.ResourceRef, 0, len(ids))
			for _, datasetID := range ids {
				refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID})
			}
			filterAs := func(checkCtx context.Context, refs []permission.ResourceRef) ([]permission.ResourceRef, error) {
				return checker.FilterResources(checkCtx, refs, permission.OperationRead)
			}
			visible, err := filterAs(ctx, refs)
			if err == nil && hasAccessUser && len(visible) > 0 {
				visible, err = filterAs(accessCtx, visible)
			}
			var allowed map[permission.ResourceRef]bool
			if err == nil {
				allowed = make(map[permission.ResourceRef]bool, len(visible))
				for _, ref := range visible {
					allowed[ref] = true
				}
			}

			resourceIDs = make([]string, 0, len(ids))
			for _, datasetID := range ids {
				var checkErr error
				if allowed == nil || strings.TrimSpace(datasetID) == "" {
					checkErr = checkAccess(datasetID)
				} else if !allowed[permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}] {
					checkErr = permission.ErrPermissionDenied
				}
				if checkErr == nil {
					resourceIDs = append(resourceIDs, datasetID)
					continue
				}
				if errors.Is(checkErr, permission.ErrPermissionDenied) ||
					errors.Is(checkErr, permission.ErrMembershipNotFound) ||
					errors.Is(checkErr, permission.ErrResourceNotFound) {
					deniedIDs = append(deniedIDs, datasetID)
					continue
				}
				return checkErr
			}
			if len(resourceIDs) == 0 {
				listQuery = listQuery.Where("1 = 0")
			} else {
				listQuery = listQuery.Where("knowledgebase.id IN ?", resourceIDs)
			}
		default:
			scopeQuery := permission.ScopeQuery{Kind: permission.ResourceKindDataset, Operation: permission.OperationRead, PermissionFilter: permissionFilter}
			scope, checkErr := checker.QueryScope(ctx, scopeQuery)
			if checkErr != nil {
				return checkErr
			}
			listQuery = scope.Apply(listQuery)
			if hasAccessUser {
				accessQuery := scopeQuery
				accessQuery.PermissionFilter = 0
				accessScope, checkErr := checker.QueryScope(accessCtx, accessQuery)
				if checkErr != nil {
					if errors.Is(checkErr, permission.ErrPermissionDenied) || errors.Is(checkErr, permission.ErrMembershipNotFound) || errors.Is(checkErr, permission.ErrResourceNotFound) {
						listQuery = listQuery.Where("1 = 0")
					} else {
						return checkErr
					}
				} else {
					listQuery = accessScope.Apply(listQuery)
				}
			}
		}
		listed, count, err := d.kbDAO.ListByQuery(ctx, listQuery, filteredOwnerIDs, page, pageSize, terms, keywords, parserID, name)
		if err != nil {
			return err
		}
		kbs, total = listed, count
		refs := make([]permission.ResourceRef, 0, len(kbs))
		for _, kb := range kbs {
			if kb != nil {
				refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: kb.ID})
			}
		}
		if len(refs) == 0 {
			return nil
		}
		accesses, err := checker.ResolveAccesses(ctx, refs)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			access, ok := accesses[ref]
			if !ok {
				// Preserve the list error when a resource changed after pagination.
				access, err = checker.ResolveAccess(ctx, ref)
				if err != nil {
					return err
				}
			}
			operatorPermissions[ref.ID] = access.PermissionMask
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, permission.ErrUnauthenticated) || errors.Is(err, permission.ErrPermissionDenied) ||
			errors.Is(err, permission.ErrMembershipNotFound) || errors.Is(err, permission.ErrResourceNotFound) {
			code, permissionErr := permissionresponse.Normalize(err)
			return nil, 0, code, permissionErr
		}
		return nil, 0, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}
	if len(deniedIDs) > 0 {
		common.Warn("User lacks permission for datasets",
			zap.String("user_id", permission.UserIDFromContext(ctx)),
			zap.Strings("dataset_ids", common.Deduplicate(deniedIDs)),
		)
	}

	data := make([]map[string]interface{}, 0, len(kbs))
	modelNameCache := make(map[string]string)
	// Resolve the latest version id per canvas once for the whole page so the
	// per-row outdated flag does not issue a GetLatest per dataset (N+1).
	latestVersionByCanvas := latestVersionIDsByCanvas(ctx, kbs)
	for _, kb := range kbs {
		if kb == nil {
			continue
		}
		item := datasetListItemToMap(latestVersionByCanvas, kb)
		item["operator_permission"] = operatorPermissions[kb.ID]
		// Mirror the memory list: surface the concrete model display name
		// (modelName@instance@provider) instead of a raw tenant_model ID.
		// embd_id is authoritative (backfilled to a tenant_model UUID or gp-
		// reference); the legacy tenant_embd_id column is no longer read.
		item["embedding_model"] = service.ResolveTenantModelDisplayName(ctx, dao.DB, kb.EmbdID, kb.EmbdID, modelNameCache)
		data = append(data, item)
	}
	return data, total, common.CodeSuccess, nil
}

// AttachParsingStatus adds the document parsing status counts (unstart_count,
// running_count, cancel_count, done_count, fail_count) to the top level of
// each listed dataset record.
func (d *DatasetService) AttachParsingStatus(ctx context.Context, datasets []map[string]interface{}) (common.ErrorCode, error) {
	kbIDs := make([]string, 0, len(datasets))
	for _, item := range datasets {
		if id, ok := item["id"].(string); ok && id != "" {
			kbIDs = append(kbIDs, id)
		}
	}
	if len(kbIDs) == 0 {
		return common.CodeSuccess, nil
	}
	statuses, err := d.documentDAO.GetParsingStatusByKBIDs(ctx, dao.DB, kbIDs)
	if err != nil {
		return common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}
	for _, item := range datasets {
		id, _ := item["id"].(string)
		for field, count := range statuses[id] {
			item[field] = count
		}
	}
	return common.CodeSuccess, nil
}

// ListDatasetFilters restricts owner choices to datasets the caller may read.
func (d *DatasetService) ListDatasetFilters(ctx context.Context) (map[string]interface{}, common.ErrorCode, error) {
	owners := make([]*entity.DatasetOwnerFilter, 0)
	permissions := make([]*entity.DatasetPermissionFilter, 0, 4)
	err := dao.DB.Transaction(func(tx *gorm.DB) error {
		cachedCtx := permission.WithRequestCache(ctx)
		checker := permission.NewDatabaseChecker(tx)
		query := permission.ScopeQuery{Kind: permission.ResourceKindDataset, Operation: permission.OperationRead}
		scope, err := checker.QueryScope(cachedCtx, query)
		if err != nil {
			return err
		}
		owners, err = d.kbDAO.GetOwnerFilterByQuery(cachedCtx, scope.Apply(tx.Model(&entity.Knowledgebase{})))
		if err != nil {
			return err
		}
		if permission.ResourcePermissionFilterEnabled() {
			permissionCounts, err := permission.CountResourcePermissionFilters(
				cachedCtx,
				query,
				checker.QueryScope,
				tx.Model(&entity.Knowledgebase{}),
			)
			if err != nil {
				return err
			}
			for _, filter := range permissionCounts {
				permissions = append(permissions, &entity.DatasetPermissionFilter{ID: filter.ID, Count: filter.Count})
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, permission.ErrUnauthenticated) || errors.Is(err, permission.ErrPermissionDenied) ||
			errors.Is(err, permission.ErrMembershipNotFound) || errors.Is(err, permission.ErrResourceNotFound) {
			code, permissionErr := permissionresponse.Normalize(err)
			return nil, code, permissionErr
		}
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}

	var total int64
	for _, owner := range owners {
		total += owner.Count
	}

	filter := map[string]interface{}{"owner": owners}
	if permission.ResourcePermissionFilterEnabled() {
		filter["permission"] = permissions
	}
	return map[string]interface{}{
		"filter": filter,
		"total":  total,
	}, common.CodeSuccess, nil
}

// ptrStringValue safely dereferences a *string.
func ptrStringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// stringPtrIfNotEmpty returns a pointer to s if s is non-empty.
func stringPtrIfNotEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// datasetIndexTaskIDs returns the deduplicated set of dataset-level index task
// ids recorded on the KB (graphrag/raptor/mindmap legacy task fields). It is
// used by deleteDataset to clear residual entity.Task rows when a KB is deleted.
// Kept here because it belongs to the dataset delete lifecycle, not the retired
// RunIndex scheduling path.
func datasetIndexTaskIDs(kb *entity.Knowledgebase) []string {
	taskIDs := make([]string, 0, 3)
	for _, taskID := range []*string{kb.GraphragTaskID, kb.RaptorTaskID, kb.MindmapTaskID} {
		if taskID != nil && *taskID != "" {
			taskIDs = append(taskIDs, *taskID)
		}
	}
	return common.Deduplicate(taskIDs)
}

// extractDocIDs returns the document IDs from a slice of documents.
func extractDocIDs(docs []entity.Document) []string {
	ids := make([]string, 0, len(docs))
	for _, doc := range docs {
		ids = append(ids, doc.ID)
	}
	return ids
}

// deleteDatasetEngineData cleans up engine-level chunks and metadata for a
// dataset being deleted, scoped by kb_id so it also runs when the last
// document was already removed. Called after the DB transaction commits
// because engine operations are not transactional.
func (d *DatasetService) deleteDatasetEngineData(ctx context.Context, kb *entity.Knowledgebase) {
	if d.docEngine == nil {
		return
	}
	indexName := fmt.Sprintf("ragflow_%s", kb.TenantID)

	// Infinity keeps one chunk table per dataset, so dropping the dataset
	// drops the table (a missing table is already success there). Other
	// engines share their store, so delete this dataset's chunks by kb_id.
	if d.docEngine.GetType() == string(engine.EngineInfinity) {
		if err := d.docEngine.DropChunkStore(ctx, indexName, kb.ID); err != nil {
			common.Logger.Warn(fmt.Sprintf("deleteDataset: failed to drop chunk table for kb %s: %v", kb.ID, err))
		}
	} else if _, err := d.docEngine.DeleteChunks(ctx, map[string]interface{}{"kb_id": kb.ID}, indexName, kb.ID); err != nil {
		common.Logger.Warn(fmt.Sprintf("deleteDataset: failed to delete chunks for kb %s: %v", kb.ID, err))
	}
	if _, err := d.docEngine.DeleteMetadata(ctx, map[string]interface{}{"kb_id": kb.ID}, kb.TenantID); err != nil {
		common.Logger.Warn(fmt.Sprintf("deleteDataset: failed to delete metadata for kb %s: %v", kb.ID, err))
	}
}

// extractUniqueFileIDs returns deduplicated, non-empty file IDs from
// file2document mappings. The extraction loop skips nil/empty FileIDs; the
// deduplication is delegated to the canonical common.Deduplicate, which preserves
// first-occurrence order and returns a non-nil empty slice for an all-skip input.
func extractUniqueFileIDs(mappings []entity.File2Document) []string {
	ids := make([]string, 0, len(mappings))
	for _, m := range mappings {
		if m.FileID == nil || *m.FileID == "" {
			continue
		}
		ids = append(ids, *m.FileID)
	}
	return common.Deduplicate(ids)
}

// defaultTaskStopWait is how long DeleteDatasets waits for ingestion workers to
// honour a stop request before deleting the dataset anyway.
const defaultTaskStopWait = 30 * time.Second

// stopDatasetIngestionTasks asks every active ingestion task of the dataset to
// stop (the worker polls the cancel flag every 500 ms) and waits up to
// taskStopWait for them to leave RUNNING/STOPPING. Tasks still active after the
// wait are marked STOPPED and a warning is logged; DeleteDatasetTx then removes
// every task row of the dataset.
func (d *DatasetService) stopDatasetIngestionTasks(ctx context.Context, kb *entity.Knowledgebase, datasetNameID string) error {
	db := dao.DB.WithContext(ctx)
	var tasks []entity.IngestionTask
	if err := db.Where("dataset_id = ? AND status IN ?", kb.ID, common.ActiveTaskStatuses).Find(&tasks).Error; err != nil {
		return fmt.Errorf("list active ingestion tasks for dataset %s: %w", kb.ID, err)
	}
	if len(tasks) == 0 {
		return ctx.Err()
	}
	svc := d.ingestionTaskSvc
	if svc == nil {
		svc = service.NewIngestionTaskService()
	}
	for _, task := range tasks {
		if _, err := svc.RequestStop(ctx, task.ID); err != nil {
			common.Warn("Failed to request stop of ingestion task", zap.String("dataset", datasetNameID), zap.String("task", task.ID), zap.Error(err))
		}
	}
	wait := d.taskStopWait
	if wait <= 0 {
		wait = defaultTaskStopWait
	}
	deadline := time.Now().Add(wait)
	for {
		var running int64
		if err := db.Model(&entity.IngestionTask{}).
			Where("dataset_id = ? AND status IN ?", kb.ID, []string{common.RUNNING, common.STOPPING}).
			Count(&running).Error; err != nil {
			return fmt.Errorf("poll ingestion tasks for dataset %s: %w", kb.ID, err)
		}
		if running == 0 {
			return ctx.Err()
		}
		if !time.Now().Before(deadline) {
			common.Warn("Ingestion tasks did not stop in time; marking them stopped before dataset cleanup",
				zap.String("dataset", datasetNameID), zap.Int64("active_tasks", running), zap.Duration("waited", wait))
			if err := db.Model(&entity.IngestionTask{}).
				Where("dataset_id = ? AND status IN ?", kb.ID, []string{common.RUNNING, common.STOPPING}).
				Update("status", common.STOPPED).Error; err != nil {
				return fmt.Errorf("mark ingestion tasks stopped for dataset %s: %w", kb.ID, err)
			}
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// chunkImageBatchSize bounds one page of the chunk walk below. The walk itself
// carries no offset, so this is a bound on one response, not on the scan: a
// document whose chunks exceed the engine's result window is still walked to
// the end.
const chunkImageBatchSize = 1000

// removeChunkImages deletes the images the dataset's documents stored in its
// bucket. Only a kept (shared) bucket needs this: an ordinary bucket takes the
// images with it when it is removed. The chunk index is the only record of an
// img_id, so the caller runs this before the engine cleanup drops it.
//
// The walk mirrors the document service's chunk-image cleanup: a filter-only
// walk per document with hidden and unavailable rows included, compiled rows
// skipped (a product keeps its picture with the product), and the object key
// decoded by the same chunkversion.ImageObjectName / common.FirstEngineString
// rule.
func (d *DatasetService) removeChunkImages(ctx context.Context, storageImpl storage.Storage, plan DatasetCleanupPlan) {
	if d.docEngine == nil || len(plan.DocIDs) == 0 {
		return
	}
	indexName := fmt.Sprintf("ragflow_%s", plan.TenantID)
	keys := make([]string, 0, len(plan.DocIDs))
	seen := make(map[string]struct{}, len(plan.DocIDs))
	for _, docID := range plan.DocIDs {
		err := engine.WalkRows(ctx, d.docEngine, &enginetypes.SearchRequest{
			IndexNames:         []string{indexName},
			KbIDs:              []string{plan.KBID},
			IncludeUnavailable: true,
			Limit:              chunkImageBatchSize,
			SelectFields:       []string{"id", "img_id", "compile_kwd", "type_kwd"},
			Filter:             map[string]any{"doc_id": []string{docID}},
		}, func(rows []map[string]any) error {
			for _, row := range rows {
				// A compiled product keeps its picture with the product row; a
				// navigation row owns no image.
				if enginetypes.IsNavigationRow(row) || strings.TrimSpace(common.FirstEngineString(row["compile_kwd"])) != "" {
					continue
				}
				imgID := common.FirstEngineString(row["img_id"])
				if imgID == "" {
					continue
				}
				key := chunkversion.ImageObjectName(plan.KBID, imgID)
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
				keys = append(keys, key)
			}
			return nil
		})
		if err != nil {
			common.Error("Dataset cleanup could not find chunk images", err, zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID), zap.String("doc_id", docID))
		}
	}
	if len(keys) == 0 {
		return
	}
	if err := storage.RemoveMany(ctx, storageImpl, plan.KBID, keys); err != nil {
		common.Error("Dataset cleanup could not remove chunk images", err, zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID), zap.Int("images", len(keys)))
		return
	}
	common.Info("Removed dataset chunk images", zap.String("dataset", plan.DatasetName), zap.String("kb_id", plan.KBID), zap.Int("images", len(keys)))
}

package dataset

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"
)

// UpdateDocumentMetadataConfig updates the metadata config for a document in a dataset.
func (d *DatasetService) UpdateDocumentMetadataConfig(ctx context.Context, datasetID, documentID string, req map[string]interface{}) (*entity.Document, common.ErrorCode, error) {
	datasetID = strings.TrimSpace(datasetID)
	if err := service.CheckDatasetRole(ctx, permission.ActionWrite); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	doc, err := d.documentDAO.GetByDocumentIDAndDatasetID(ctx, dao.DB, documentID, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, common.CodeDataError, fmt.Errorf("document %s not found in dataset %s", documentID, datasetID)
		}
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}
	if err := service.CheckDocumentManage(ctx, documentID, datasetID, permission.OperationUpdate, ""); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	metadata, ok := req["metadata"]
	if !ok {
		return nil, common.CodeArgumentError, errors.New("metadata is required")
	}

	parserConfig := doc.ParserConfig
	if parserConfig == nil {
		parserConfig = entity.JSONMap{}
	}
	parserConfig["metadata"] = metadata
	kb, kbErr := d.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if kbErr != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", kbErr)
	}
	if kb == nil {
		return nil, common.CodeServerError, errors.New("dataset not found")
	}
	if _, tenantErr := d.tenantDAO.GetByID(ctx, dao.DB, kb.TenantID); tenantErr != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", tenantErr)
	}
	llmID := ""
	if modelInfo, modelErr := service.NewModelFactory().DefaultModelRefPreservingGroup(permission.WithTenantID(ctx, kb.TenantID), entity.ModelTypeChat); modelErr == nil {
		llmID = modelInfo
	}
	parserConfig = service.ApplyComponentScopedParserConfig(parserConfig, llmID)

	if err = d.documentDAO.UpdateByID(ctx, dao.DB, doc.ID, map[string]interface{}{"parser_config": parserConfig}); err != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}

	doc, err = d.documentDAO.GetByID(ctx, dao.DB, doc.ID)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}
	return doc, common.CodeSuccess, nil
}

// GetMetadataConfig gets the auto-metadata configuration for a dataset.
func (d *DatasetService) GetMetadataConfig(ctx context.Context, datasetID string) (map[string]interface{}, common.ErrorCode, error) {
	datasetID = strings.TrimSpace(datasetID)
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	kb, err := d.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			code, permissionErr := permissionresponse.Normalize(permission.ErrResourceNotFound)
			return nil, code, permissionErr
		}
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}
	if kb == nil {
		code, permissionErr := permissionresponse.Normalize(permission.ErrResourceNotFound)
		return nil, code, permissionErr
	}

	_, enabled, metadata, builtInMetadata, usedLegacy := modularMetadataConfigWithLegacy(kb.ParserConfig)
	if usedLegacy {
		// #20142: pre-#18511 datasets carry built_in_metadata at the top
		// level of parser_config. The runtime synthesizes the new modular
		// shape on read so the data still appears, but the operator
		// should run the documented migration statement to retire the
		// legacy shape. Warn once per dataset, on this user-initiated
		// read path only, to avoid log spam from per-document ingestion.
		common.WarnCtx(ctx, "dataset parser_config still uses pre-#18511 flat metadata shape; runtime is bridging to the modular shape",
			zap.String("dataset_id", datasetID),
		)
	}

	return map[string]interface{}{
		"enabled":           enabled,
		"metadata":          metadata,
		"built_in_metadata": builtInMetadata,
	}, common.CodeSuccess, nil
}

// UpdateMetadataConfig updates the auto-metadata configuration for a dataset.
func (d *DatasetService) UpdateMetadataConfig(ctx context.Context, datasetID string, req *service.MetadataConfigRequest) (map[string]interface{}, common.ErrorCode, error) {
	datasetID = strings.TrimSpace(datasetID)
	if err := service.CheckDatasetRole(ctx, permission.ActionWrite); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationShare); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	kb, err := d.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			code, permissionErr := permissionresponse.Normalize(permission.ErrResourceNotFound)
			return nil, code, permissionErr
		}
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}
	if kb == nil {
		code, permissionErr := permissionresponse.Normalize(permission.ErrResourceNotFound)
		return nil, code, permissionErr
	}
	if _, tenantErr := d.tenantDAO.GetByID(ctx, dao.DB, kb.TenantID); tenantErr != nil {
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", tenantErr)
	}

	if req == nil {
		req = &service.MetadataConfigRequest{}
	}

	metadata, err := normalizeMetadataConfigFields(req.Metadata, "metadata")
	if err != nil {
		return nil, common.CodeDataError, err
	}
	builtInMetadata, err := normalizeMetadataConfigFields(req.BuiltInMetadata, "built_in_metadata")
	if err != nil {
		return nil, common.CodeDataError, err
	}
	// Both lists live in one metadata namespace, so a key declared twice with
	// different types would make every value's type ambiguous.
	if err := validateMetadataConfigTypes(metadata, builtInMetadata); err != nil {
		return nil, common.CodeDataError, err
	}

	parserConfig := kb.ParserConfig
	if parserConfig == nil {
		parserConfig = entity.JSONMap{}
	}
	present, currentEnabled, _, _ := modularMetadataConfig(parserConfig)
	enabled := false
	switch {
	case req.Enabled != nil:
		enabled = *req.Enabled
	case present:
		enabled = currentEnabled
	default:
		enabled = len(metadata) > 0 || len(builtInMetadata) > 0
	}
	if req.Enabled == nil && len(metadata) == 0 && len(builtInMetadata) == 0 {
		enabled = false
	}
	parserConfig["metadata"] = map[string]any{
		"enabled":           enabled,
		"metadata":          metadata,
		"built_in_metadata": builtInMetadata,
	}
	delete(parserConfig, "enable_metadata")
	delete(parserConfig, "built_in_metadata")
	llmID := ""
	if modelInfo, modelErr := service.NewModelFactory().DefaultModelRefPreservingGroup(permission.WithTenantID(ctx, kb.TenantID), entity.ModelTypeChat); modelErr == nil {
		llmID = modelInfo
	}
	parserConfig = service.ApplyComponentScopedParserConfig(parserConfig, llmID)

	// A field the dataset already holds values for keeps the type it was
	// recorded with: the registry row is the contract writes are checked
	// against, so a declaration that disagrees with it would reject every
	// later write instead of converting the stored values.
	if err = validateDeclaredMetadataTypeChanges(
		ctx, dao.DB, datasetID, common.DeclaredMetadataTypes(map[string]interface{}(parserConfig)),
	); err != nil {
		return nil, common.CodeDataError, err
	}
	// Built-in fields are written as text by the pipeline, so only string/time
	// can describe them.
	if err = validateBuiltInMetadataTypes(map[string]interface{}(parserConfig)); err != nil {
		return nil, common.CodeDataError, err
	}

	if err = d.kbDAO.UpdateByID(ctx, dao.DB, kb.ID, map[string]interface{}{"parser_config": parserConfig}); err != nil {
		return nil, common.CodeServerError, fmt.Errorf("update auto-metadata error.(Database error): %w", err)
	}

	return map[string]interface{}{
		"enabled":           enabled,
		"metadata":          metadata,
		"built_in_metadata": builtInMetadata,
	}, common.CodeSuccess, nil
}

// modularMetadataConfig reads the modular dataset-level metadata object
// ({"enabled", "metadata", "built_in_metadata"}) from parser_config. The
// dataset-level flat "metadata" key is authoritative when present; the
// component-scoped copy under an Extractor node is used as a fallback (the
// stored form after scoping). Configs without either (e.g. minimal fixtures)
// yield a disabled, empty result.
//
// When neither the new modular shape nor an Extractor component node is
// present, falls back to common.LegacyFlatMetadataConfig so pre-#18511
// datasets keep returning their built_in_metadata on every read instead
// of silently returning empty (#20142).
//
// modularMetadataConfigWithLegacy returns the same four values plus a
// usedLegacy signal so callers can warn per request when the legacy
// bridge fired. modularMetadataConfig delegates to it and discards the
// signal so existing call sites that don't need the warning are
// unaffected.
func modularMetadataConfig(parserConfig map[string]any) (bool, bool, []any, []any) {
	present, enabled, meta, builtIn, _ := modularMetadataConfigWithLegacy(parserConfig)
	return present, enabled, meta, builtIn
}

func modularMetadataConfigWithLegacy(parserConfig map[string]any) (present, enabled bool, metadata, builtIn []any, usedLegacy bool) {
	if parserConfig == nil {
		return false, false, []any{}, []any{}, false
	}
	if metaObj, ok := parserConfig["metadata"].(map[string]any); ok {
		enabled, _ = metaObj["enabled"].(bool)
		metadata = anyOrEmptyList(metaObj["metadata"])
		builtIn = anyOrEmptyList(metaObj["built_in_metadata"])
		return true, enabled, metadata, builtIn, false
	}
	for _, cpnID := range common.SortedExtractorKeys(parserConfig) {
		raw := parserConfig[cpnID]
		params, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		metaObj, ok := params["metadata"].(map[string]any)
		if !ok {
			continue
		}
		enabled, _ = metaObj["enabled"].(bool)
		metadata = anyOrEmptyList(metaObj["metadata"])
		builtIn = anyOrEmptyList(metaObj["built_in_metadata"])
		return true, enabled, metadata, builtIn, false
	}
	if metaObj, ok := common.LegacyFlatMetadataConfig(parserConfig); ok {
		enabled, _ = metaObj["enabled"].(bool)
		metadata = anyOrEmptyList(metaObj["metadata"])
		builtIn = anyOrEmptyList(metaObj["built_in_metadata"])
		return true, enabled, metadata, builtIn, true
	}
	return false, false, []any{}, []any{}, false
}

func anyOrEmptyList(value any) []any {
	if value == nil {
		return []any{}
	}
	if list, ok := value.([]any); ok {
		return list
	}
	if list, ok := value.([]map[string]any); ok {
		out := make([]any, 0, len(list))
		for _, item := range list {
			out = append(out, item)
		}
		return out
	}
	return []any{}
}

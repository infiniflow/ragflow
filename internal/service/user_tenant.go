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
	"context"
	"errors"
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

// SetModelSettingsRequest represents default model selections for a user in the current tenant.
type SetModelSettingsRequest struct {
	TenantID     *string                `json:"tenant_id"`
	ASRID        *string                `json:"asr_id"`
	EmbdID       *string                `json:"embd_id"`
	Img2TxtID    *string                `json:"img2txt_id"`
	LLMID        *string                `json:"llm_id"`
	RerankID     *string                `json:"rerank_id"`
	TTSID        *string                `json:"tts_id"`
	Raw          map[string]interface{} `json:"-"`
	DefaultModel *DefaultModelSelection `json:"-"`
}

// DefaultModelSelection is the single-model form used by the default-model endpoints.
type DefaultModelSelection struct {
	ModelProvider string
	ModelInstance string
	ModelName     string
	ModelType     string
	ModelID       string
}

// UserTenantService manages user settings scoped to a tenant membership.
type UserTenantService struct {
	userTenantDAO *dao.UserTenantDAO
	tenantDAO     *dao.TenantDAO
}

// NewUserTenantService creates a UserTenantService.
func NewUserTenantService() *UserTenantService {
	return &UserTenantService{
		userTenantDAO: dao.NewUserTenantDAO(),
		tenantDAO:     dao.NewTenantDAO(),
	}
}

// TenantInfoResponse contains the current tenant and effective model defaults.
type TenantInfoResponse struct {
	TenantID  string  `json:"tenant_id"`
	Name      *string `json:"name,omitempty"`
	LLMID     string  `json:"llm_id"`
	EmbDID    string  `json:"embd_id"`
	RerankID  string  `json:"rerank_id"`
	ASRID     string  `json:"asr_id"`
	Img2TxtID string  `json:"img2txt_id"`
	TTSID     string  `json:"tts_id"`
	ParserIDs string  `json:"parser_ids"`
	Role      string  `json:"role"`
}

// GetCurrentTenantInfo returns the active tenant with the user's configured model selections.
func (s *UserTenantService) GetCurrentTenantInfo(ctx context.Context) (*TenantInfoResponse, error) {
	userID := permission.UserIDFromContext(ctx)
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return nil, err
	}
	membership, err := s.userTenantDAO.FilterByUserIDAndTenantID(ctx, dao.DB, userID, tenantID)
	if err != nil {
		return nil, err
	}
	tenant, err := s.tenantDAO.GetByID(ctx, dao.DB, tenantID)
	if err != nil {
		return nil, err
	}
	modelRefs := userDefaultModelReferences(membership)
	return &TenantInfoResponse{
		TenantID:  tenant.ID,
		Name:      tenant.Name,
		LLMID:     modelRefs[entity.ModelTypeChat],
		EmbDID:    modelRefs[entity.ModelTypeEmbedding],
		RerankID:  modelRefs[entity.ModelTypeRerank],
		ASRID:     modelRefs[entity.ModelTypeSpeech2Text],
		Img2TxtID: modelRefs[entity.ModelTypeImage2Text],
		TTSID:     modelRefs[entity.ModelTypeTTS],
		ParserIDs: tenant.ParserIDs,
		Role:      membership.Role,
	}, nil
}

// UserTenantRelation represents a user-tenant relationship response.
type UserTenantRelation struct {
	ID       string `json:"id"`
	UserID   string `json:"user_id"`
	TenantID string `json:"tenant_id"`
	Role     string `json:"role"`
}

// GetUserTenantRelationByUserIDWithContext retrieves a user's active tenant relationships.
func (s *UserTenantService) GetUserTenantRelationByUserIDWithContext(ctx context.Context, userID string) ([]*UserTenantRelation, error) {
	relations, err := s.userTenantDAO.GetByUserID(ctx, dao.DB, userID)
	if err != nil {
		return nil, err
	}

	result := make([]*UserTenantRelation, len(relations))
	for i, relation := range relations {
		result[i] = &UserTenantRelation{
			ID:       relation.ID,
			UserID:   relation.UserID,
			TenantID: relation.TenantID,
			Role:     relation.Role,
		}
	}
	return result, nil
}

var defaultModelTypeNames = [...]string{"chat", "embedding", "rerank", "asr", "vlm", "tts", "ocr", "decision", "scoring"}

// SetModelSettings validates and updates default models on the user's active tenant membership.
func (s *UserTenantService) SetModelSettings(ctx context.Context, req *SetModelSettingsRequest) (common.ErrorCode, error) {
	if req == nil || (req.Raw != nil && req.DefaultModel != nil) {
		return common.CodeArgumentError, fmt.Errorf("provide either model settings or one default model selection")
	}
	raw := req.Raw
	if selection := req.DefaultModel; selection != nil {
		legacyField, idField, _, err := defaultModelFields(selection.ModelType)
		if err != nil {
			return common.CodeArgumentError, err
		}
		provider := strings.TrimSpace(selection.ModelProvider)
		instance := strings.TrimSpace(selection.ModelInstance)
		name := strings.TrimSpace(selection.ModelName)
		modelID := strings.TrimSpace(selection.ModelID)
		anyNameField := provider != "" || instance != "" || name != ""
		if anyNameField && modelID == "" && (provider == "" || instance == "" || name == "") {
			return common.CodeArgumentError, fmt.Errorf("model provider, instance and name must be specified together")
		}
		modelRef := ""
		if anyNameField && provider != "" && instance != "" && name != "" {
			modelRef = fmt.Sprintf("%s@%s@%s", name, instance, provider)
		}
		var modelIDValue interface{}
		if modelID != "" {
			modelIDValue = modelID
		}
		raw = map[string]interface{}{legacyField: modelRef, idField: modelIDValue}
	}
	updates, err := modelSettingUpdates(raw)
	if err != nil {
		return common.CodeArgumentError, err
	}
	userID := permission.UserIDFromContext(ctx)
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return common.CodeForbidden, err
	}
	if req.TenantID != nil && strings.TrimSpace(*req.TenantID) != "" && strings.TrimSpace(*req.TenantID) != tenantID {
		return common.CodeForbidden, fmt.Errorf("tenant_id must match the active Tenant context")
	}
	if rawTenantID, ok := raw["tenant_id"].(string); ok && strings.TrimSpace(rawTenantID) != "" && strings.TrimSpace(rawTenantID) != tenantID {
		return common.CodeForbidden, fmt.Errorf("tenant_id must match the active Tenant context")
	}
	if s == nil || s.userTenantDAO == nil || dao.DB == nil {
		return common.CodeExceptionError, fmt.Errorf("User Tenant service is not initialized")
	}
	membership, err := s.userTenantDAO.FilterByUserIDAndTenantID(ctx, dao.DB, userID, tenantID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return common.CodeForbidden, err
		}
		return common.CodeExceptionError, err
	}

	factory := NewModelFactory()
	modelUpdates := make(map[string]interface{}, len(updates))
	for _, modelTypeName := range defaultModelTypeNames {
		legacyField, idField, modelType, _ := defaultModelFields(modelTypeName)
		legacyValue, hasLegacy := updates[legacyField]
		idValue, hasID := updates[idField]
		if !hasLegacy && !hasID {
			continue
		}
		legacyRef, _ := legacyValue.(string)
		idRef, _ := idValue.(string)
		legacyRef = strings.TrimSpace(legacyRef)
		idRef = strings.TrimSpace(idRef)
		modelRef := idRef
		if modelRef == "" {
			modelRef = legacyRef
		}
		if modelRef == "" {
			modelUpdates[legacyField] = ""
			modelUpdates[idField] = nil
			continue
		}

		info, err := factory.ResolveInfo(permission.WithTenantID(ctx, tenantID), modelType, modelRef)
		if err != nil {
			switch {
			case errors.Is(err, permission.ErrPermissionDenied), errors.Is(err, permission.ErrResourceNotFound), errors.Is(err, permission.ErrMembershipNotFound):
				return common.CodeForbidden, err
			case errors.Is(err, errModelConfigUnavailable):
				return common.CodeArgumentError, err
			default:
				return common.CodeExceptionError, err
			}
		}
		if info == nil {
			return common.CodeArgumentError, fmt.Errorf("model %q is unavailable", modelRef)
		}
		if groupID, isGroupRef := common.ParseGroupModelRef(modelRef); isGroupRef {
			// A gp- reference must round-trip unchanged in both columns so calls
			// keep resolving through the group's failover picker. Resolving the
			// group display name here only validates access; it is no longer
			// written into the authoritative *_id column.
			if _, groupErr := modelGroupDisplayName(permission.WithTenantID(ctx, tenantID), tenantID, groupID); groupErr != nil {
				switch {
				case errors.Is(groupErr, permission.ErrPermissionDenied), errors.Is(groupErr, permission.ErrResourceNotFound), errors.Is(groupErr, permission.ErrMembershipNotFound):
					return common.CodeForbidden, groupErr
				default:
					return common.CodeArgumentError, fmt.Errorf("model group %q is unavailable: %w", modelRef, groupErr)
				}
			}
			modelUpdates[legacyField] = modelRef
			modelUpdates[idField] = modelRef
			continue
		}
		// The authoritative *_id column persists the resolved row id, or the
		// original reference for builtin models (which have no row id).
		// The legacy tenant_*_id column is sized for a row id or a gp- ref
		// (35 chars); a builtin composite name can exceed that and would fail
		// the write (MySQL 1406). Builtins have no row id anyway and readers no
		// longer consult that column, so leave it NULL for them.
		writeRef := ModelWriteRef(modelRef, info.ID)
		modelUpdates[legacyField] = writeRef
		if info.ID != "" {
			modelUpdates[idField] = writeRef
		} else {
			modelUpdates[idField] = nil
		}
	}
	if len(modelUpdates) == 0 {
		return common.CodeSuccess, nil
	}
	if err := dao.DB.WithContext(ctx).Model(&entity.UserTenant{}).Where("id = ?", membership.ID).Updates(modelUpdates).Error; err != nil {
		return common.CodeExceptionError, err
	}
	return common.CodeSuccess, nil
}

func modelSettingField(key string) (string, string, bool) {
	for _, modelType := range defaultModelTypeNames {
		legacyField, idField, _, err := defaultModelFields(modelType)
		if err != nil {
			continue
		}
		if key == legacyField || key == idField {
			nullable := key == idField || legacyField == "tts_id" || legacyField == "ocr_id" || legacyField == "decision_id" || legacyField == "scoring_id"
			return legacyField, idField, nullable
		}
	}
	return "", "", false
}

func modelSettingUpdates(raw map[string]interface{}) (map[string]interface{}, error) {
	updates := make(map[string]interface{}, len(raw))
	for key, value := range raw {
		if key == "tenant_id" {
			if _, ok := value.(string); !ok {
				return nil, fmt.Errorf("tenant_id must be a string")
			}
			continue
		}
		legacyField, _, nullable := modelSettingField(key)
		if legacyField == "" {
			return nil, fmt.Errorf("unsupported model setting %q", key)
		}
		if value == nil {
			if !nullable {
				return nil, fmt.Errorf("%s cannot be null", key)
			}
			updates[key] = nil
			continue
		}
		if _, ok := value.(string); !ok {
			return nil, fmt.Errorf("%s must be a string", key)
		}
		updates[key] = value
	}
	return updates, nil
}

// ModelItem describes one configured default model.
type ModelItem struct {
	ModelProvider *string `json:"model_provider"`
	ModelInstance *string `json:"model_instance"`
	ModelName     *string `json:"model_name"`
	ModelID       string  `json:"model_id"`
	ModelType     string  `json:"model_type"`
	Enable        bool    `json:"enable"`
}

func defaultModelFields(modelType string) (string, string, entity.ModelType, error) {
	switch modelType {
	case "chat":
		return "llm_id", "tenant_llm_id", entity.ModelTypeChat, nil
	case "embedding":
		return "embd_id", "tenant_embd_id", entity.ModelTypeEmbedding, nil
	case "rerank":
		return "rerank_id", "tenant_rerank_id", entity.ModelTypeRerank, nil
	case "asr", "speech2text":
		return "asr_id", "tenant_asr_id", entity.ModelTypeSpeech2Text, nil
	case "vlm", "vision", "image2text":
		return "img2txt_id", "tenant_img2txt_id", entity.ModelTypeImage2Text, nil
	case "tts":
		return "tts_id", "tenant_tts_id", entity.ModelTypeTTS, nil
	case "ocr":
		return "ocr_id", "tenant_ocr_id", entity.ModelTypeOCR, nil
	case "decision":
		return "decision_id", "tenant_decision_id", entity.ModelTypeDecision, nil
	case "scoring":
		return "scoring_id", "tenant_scoring_id", entity.ModelTypeScoring, nil
	default:
		return "", "", 0, fmt.Errorf("model type %s is invalid", modelType)
	}
}

func ptrStringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// ListDefaultModels returns the models configured on the user's current tenant membership.
// ListDefaultModels returns the user's configured defaults with role defaults as fallbacks.
func (s *UserTenantService) ListDefaultModels(ctx context.Context) ([]ModelItem, error) {
	userID := permission.UserIDFromContext(ctx)
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return nil, err
	}
	membership, err := s.userTenantDAO.FilterByUserIDAndTenantID(ctx, dao.DB, userID, tenantID)
	if err != nil {
		return nil, err
	}
	modelRefs, err := defaultModelReferences(dao.DB.WithContext(ctx), membership)
	if err != nil {
		return nil, err
	}
	type defaultModel struct {
		modelType string
		modelBit  entity.ModelType
	}
	models := []defaultModel{
		{modelType: "chat", modelBit: entity.ModelTypeChat},
		{modelType: "embedding", modelBit: entity.ModelTypeEmbedding},
		{modelType: "rerank", modelBit: entity.ModelTypeRerank},
		{modelType: "asr", modelBit: entity.ModelTypeSpeech2Text},
		{modelType: "vlm", modelBit: entity.ModelTypeImage2Text},
		{modelType: "ocr", modelBit: entity.ModelTypeOCR},
		{modelType: "tts", modelBit: entity.ModelTypeTTS},
		{modelType: "decision", modelBit: entity.ModelTypeDecision},
		{modelType: "scoring", modelBit: entity.ModelTypeScoring},
	}
	factory := NewModelFactory()
	result := make([]ModelItem, 0, len(models))
	for _, model := range models {
		modelRef := strings.TrimSpace(modelRefs[model.modelBit])
		if strings.TrimSpace(modelRef) == "" {
			continue
		}
		modelType := model.modelBit
		if _, isGroupRef := common.ParseGroupModelRef(modelRef); isGroupRef {
			// A stored gp- reference echoes back as itself: the id stays the
			// gp- ref the caller saved, and the display name is the group's
			// name rather than whichever member model the group would pick.
			groupName, groupErr := modelGroupDisplayName(permission.WithTenantID(ctx, tenantID), tenantID, strings.TrimPrefix(modelRef, common.GroupModelRefPrefix))
			if groupErr != nil || strings.TrimSpace(groupName) == "" {
				continue
			}
			emptyProvider, emptyInstance := "", ""
			result = append(result, ModelItem{
				ModelProvider: &emptyProvider,
				ModelInstance: &emptyInstance,
				ModelName:     &groupName,
				ModelID:       modelRef,
				ModelType:     model.modelType,
				Enable:        true,
			})
			continue
		}
		info, err := factory.ResolveInfo(permission.WithTenantID(ctx, tenantID), modelType, modelRef)
		if err != nil || info == nil {
			continue
		}
		modelID := info.ID
		if modelID == "" {
			modelID = modelRef
		}
		result = append(result, ModelItem{
			ModelProvider: &info.ProviderName,
			ModelInstance: &info.InstanceName,
			ModelName:     &info.Name,
			ModelID:       modelID,
			ModelType:     model.modelType,
			Enable:        true,
		})
	}
	return result, nil
}

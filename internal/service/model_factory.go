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
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/dao/transaction"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/utility/modelcontext"
)

// modelTarget is the private result of resolving a model reference. Callers
// should use ModelFactory to construct a typed model or request public metadata.
type modelTarget struct {
	TenantID      string
	UserID        string
	ModelID       string
	ModelName     string
	ModelType     entity.ModelType
	ProviderName  string
	InstanceID    string
	InstanceName  string
	GroupID       string
	Driver        modelModule.ModelDriver
	APIConfig     *modelModule.APIConfig
	ModelInfo     *modelModule.Model
	ContextLength int
	MaxOutput     int
	SupportsTools bool
}

// ErrNoDefaultModel reports that no user, Tenant role, or system role model is
// configured for the requested capability.
var ErrNoDefaultModel = errors.New("no default model configured")

// ModelReference returns the internal ID when available, falling back to the
// composite name for built-in or catalog-only models.
func ModelReference(info *modelModule.ModelInfo) string {
	if info == nil {
		return ""
	}
	if id := strings.TrimSpace(info.ID); id != "" {
		return id
	}
	name := strings.TrimSpace(info.Name)
	if name == "" {
		return ""
	}
	if provider := strings.TrimSpace(info.ProviderName); provider != "" {
		instance := strings.TrimSpace(info.InstanceName)
		if instance == "" {
			return name + "@" + provider
		}
		return name + "@" + instance + "@" + provider
	}
	return name
}

// ModelWriteRef returns the value persisted in the authoritative *_id column
// and, during the dual-write window, the tenant_*_id column. It prefers the
// resolved tenant_model row id (or gp- group reference) and keeps the caller's
// raw reference for builtin/catalog models that have no saved row.
func ModelWriteRef(raw, resolved string) string {
	// A group reference must round-trip: resolving it would pin the row to one
	// member and lose failover.
	if _, group := common.ParseGroupModelRef(raw); group {
		return raw
	}
	if id := strings.TrimSpace(resolved); id != "" {
		return id
	}
	return raw
}

// ModelFactory resolves model references, checks access, and constructs typed
// model instances. Provider and instance details stay inside this boundary.
type ModelFactory struct {
	userTenantDAO    *dao.UserTenantDAO
	modelProviderDAO *dao.TenantModelProviderDAO
	modelInstanceDAO *dao.TenantModelInstanceDAO
	modelDAO         *dao.TenantModelDAO
}

// NewModelFactory creates a factory backed by the standard model DAOs.
func NewModelFactory() *ModelFactory {
	return &ModelFactory{
		userTenantDAO:    dao.NewUserTenantDAO(),
		modelProviderDAO: dao.NewTenantModelProviderDAO(),
		modelInstanceDAO: dao.NewTenantModelInstanceDAO(),
		modelDAO:         dao.NewTenantModelDAO(),
	}
}

// usageTemplateAttacher, when set, pre-fills the construction-time usage
// identity (tenant, user, provider, instance, model, group) on the model
// info, which the typed models reuse whenever a call site passes nil usage so
// every call produces an attributable usage row without each call site
// building one. Enterprise editions install the attacher at startup; the
// community build leaves it unset.
var usageTemplateAttacher func(ctx context.Context, apiConfig *modelModule.APIConfig, info *modelModule.ModelInfo)

// attachUsageTemplate applies the installed attacher, if any.
func attachUsageTemplate(ctx context.Context, apiConfig *modelModule.APIConfig, info *modelModule.ModelInfo) {
	if usageTemplateAttacher == nil {
		return
	}
	usageTemplateAttacher(ctx, apiConfig, info)
}

// NewChatModel resolves a chat model in the Tenant scope carried by ctx.
func (f *ModelFactory) NewChatModel(ctx context.Context, modelRef string) (*modelModule.ChatModel, error) {
	target, err := f.resolveConfig(ctx, entity.ModelTypeChat, modelRef)
	if err != nil {
		return nil, err
	}
	info := modelInfoFromTarget(target)
	attachUsageTemplate(ctx, target.APIConfig, info)
	return modelModule.NewChatModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, info, target.ModelID), nil
}

// NewDefaultChatModel constructs the tenant's configured default chat model.
func (f *ModelFactory) NewDefaultChatModel(ctx context.Context) (*modelModule.ChatModel, error) {
	target, err := f.resolveDefaultConfig(ctx, entity.ModelTypeChat)
	if err != nil {
		return nil, err
	}
	info := modelInfoFromTarget(target)
	attachUsageTemplate(ctx, target.APIConfig, info)
	return modelModule.NewChatModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, info, target.ModelID), nil
}

// NewEmbeddingModel resolves and constructs an embedding model.
func (f *ModelFactory) NewEmbeddingModel(ctx context.Context, modelRef string) (*modelModule.EmbeddingModel, error) {
	target, err := f.resolveConfig(ctx, entity.ModelTypeEmbedding, modelRef)
	if err != nil {
		return nil, err
	}
	return embeddingModelFromTarget(ctx, target), nil
}

// NewDefaultEmbeddingModel constructs the tenant's configured default embedding model.
func (f *ModelFactory) NewDefaultEmbeddingModel(ctx context.Context) (*modelModule.EmbeddingModel, error) {
	target, err := f.resolveDefaultConfig(ctx, entity.ModelTypeEmbedding)
	if err != nil {
		return nil, err
	}
	return embeddingModelFromTarget(ctx, target), nil
}

// NewDatasetEmbeddingModel resolves the embedding configured on a dataset that
// the caller has already authorized. Model access is checked independently.
func (f *ModelFactory) NewDatasetEmbeddingModel(ctx context.Context, dataset *entity.Knowledgebase) (*modelModule.EmbeddingModel, error) {
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	if f == nil || f.modelDAO == nil || f.modelProviderDAO == nil || f.modelInstanceDAO == nil || dao.DB == nil || dataset == nil {
		return nil, errModelConfigUnavailable
	}

	id, ref := transaction.EmbeddingModelRef(dataset)
	// Names, default settings and model groups are tenant-qualified. Use
	// the dataset tenant to look up those references, never as proof of access.
	lookupCtx := permission.WithIdentity(ctx, userID, dataset.TenantID)
	if id == "" {
		if ref == "" {
			return f.NewDefaultEmbeddingModel(lookupCtx)
		}
		return f.NewEmbeddingModel(lookupCtx, ref)
	}
	if _, group := common.ParseGroupModelRef(id); group {
		return f.NewEmbeddingModel(lookupCtx, id)
	}
	// A builtin/catalog embedding reference has no tenant_model row. Keep
	// resolving it by value: EmbeddingModelRef keeps any '@'-free reference in
	// id, so without this check a bare TEI model name is looked up as a row id
	// and fails before resolveModel can apply its builtin fallback. The
	// authoritative EmbdID is the only source; legacy tenant_embd_id is not
	// consulted.
	if _, builtin := builtinEmbeddingName(ref); builtin {
		return f.NewEmbeddingModel(lookupCtx, ref)
	}

	// A saved ID identifies the provider independently of the dataset. Do
	// not fall back to the legacy name if that saved configuration is gone.
	model, err := f.modelDAO.GetByID(ctx, dao.DB, id)
	if err != nil {
		return nil, fmt.Errorf("%w: embedding model lookup failed: %w", errModelConfigUnavailable, err)
	}
	provider, err := f.modelProviderDAO.GetByID(ctx, dao.DB, model.ProviderID)
	if err != nil {
		return nil, fmt.Errorf("%w: embedding provider lookup failed: %w", errModelConfigUnavailable, err)
	}

	// An ownerless provider has no tenant of its own. Keep the dataset's
	// tenant so the access checks use the caller's membership and role.
	modelCtx := lookupCtx
	if provider.TenantID != "" {
		modelCtx = permission.WithIdentity(ctx, userID, provider.TenantID)
	}
	if err := f.authorize(modelCtx); err != nil {
		return nil, err
	}
	identity, err := f.resolveModelRecords(modelCtx, entity.ModelTypeEmbedding, id, &modelIdentity{modelEntity: model, providerEntity: provider})
	if err != nil {
		return nil, err
	}
	target, err := f.resolveTenantModel(modelCtx, entity.ModelTypeEmbedding, identity)
	if err != nil {
		return nil, err
	}
	return embeddingModelFromTarget(modelCtx, target), nil
}

func embeddingModelFromTarget(ctx context.Context, target *modelTarget) *modelModule.EmbeddingModel {
	info := modelInfoFromTarget(target)
	attachUsageTemplate(ctx, target.APIConfig, info)
	return modelModule.NewEmbeddingModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, inputTokenLimit(target), info, target.ModelID)
}

// NewRerankModel resolves and constructs a rerank model.
func (f *ModelFactory) NewRerankModel(ctx context.Context, modelRef string) (*modelModule.RerankModel, error) {
	target, err := f.resolveConfig(ctx, entity.ModelTypeRerank, modelRef)
	if err != nil {
		return nil, err
	}
	info := modelInfoFromTarget(target)
	attachUsageTemplate(ctx, target.APIConfig, info)
	return modelModule.NewRerankModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, inputTokenLimit(target), info, target.ModelID), nil
}

// NewDefaultRerankModel constructs the tenant's configured default rerank model.
func (f *ModelFactory) NewDefaultRerankModel(ctx context.Context) (*modelModule.RerankModel, error) {
	target, err := f.resolveDefaultConfig(ctx, entity.ModelTypeRerank)
	if err != nil {
		return nil, err
	}
	info := modelInfoFromTarget(target)
	attachUsageTemplate(ctx, target.APIConfig, info)
	return modelModule.NewRerankModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, inputTokenLimit(target), info, target.ModelID), nil
}

// NewOCRModel resolves and constructs an OCR model.
func (f *ModelFactory) NewOCRModel(ctx context.Context, modelRef string) (*modelModule.OCRModel, error) {
	target, err := f.resolveConfig(ctx, entity.ModelTypeOCR, modelRef)
	if err != nil {
		return nil, err
	}
	return modelModule.NewOCRModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, modelInfoFromTarget(target), target.ModelID), nil
}

// NewASRModel resolves and constructs a speech-to-text model.
func (f *ModelFactory) NewASRModel(ctx context.Context, modelRef string) (*modelModule.ASRModel, error) {
	target, err := f.resolveConfig(ctx, entity.ModelTypeSpeech2Text, modelRef)
	if err != nil {
		return nil, err
	}
	return modelModule.NewASRModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, modelInfoFromTarget(target), target.ModelID), nil
}

// NewDefaultASRModel constructs the tenant's configured default speech-to-text model.
func (f *ModelFactory) NewDefaultASRModel(ctx context.Context) (*modelModule.ASRModel, error) {
	target, err := f.resolveDefaultConfig(ctx, entity.ModelTypeSpeech2Text)
	if err != nil {
		return nil, err
	}
	return modelModule.NewASRModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, modelInfoFromTarget(target), target.ModelID), nil
}

// NewTTSModel resolves and constructs a text-to-speech model.
func (f *ModelFactory) NewTTSModel(ctx context.Context, modelRef string) (*modelModule.TTSModel, error) {
	target, err := f.resolveConfig(ctx, entity.ModelTypeTTS, modelRef)
	if err != nil {
		return nil, err
	}
	return modelModule.NewTTSModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, modelInfoFromTarget(target), target.ModelID), nil
}

// NewDefaultTTSModel constructs the tenant's configured default text-to-speech model.
func (f *ModelFactory) NewDefaultTTSModel(ctx context.Context) (*modelModule.TTSModel, error) {
	target, err := f.resolveDefaultConfig(ctx, entity.ModelTypeTTS)
	if err != nil {
		return nil, err
	}
	return modelModule.NewTTSModelWithInfo(target.Driver, &target.ModelName, target.APIConfig, modelInfoFromTarget(target), target.ModelID), nil
}

// IsBuiltinOCRModelRef reports whether ref names a startup-configured or
// in-process DeepDoc OCR backend. These references have no persisted model row,
// so callers that validate model references must resolve them by value.
func IsBuiltinOCRModelRef(modelType entity.ModelType, ref string) bool {
	if modelType != entity.ModelTypeOCR {
		return false
	}
	modelName, instanceName, providerName := splitRightAnchoredModelName(ref)
	return (modelName == "deepdoc" && instanceName == "default" && providerName == "infiniflow") ||
		strings.TrimSpace(ref) == "deepdoc"
}

// ResolveInfo returns model metadata without exposing API credentials or a driver.
func (f *ModelFactory) ResolveInfo(ctx context.Context, modelType entity.ModelType, modelRef string) (*modelModule.ModelInfo, error) {
	if IsBuiltinOCRModelRef(modelType, modelRef) {
		modelName, instanceName, providerName := splitRightAnchoredModelName(modelRef)
		if err := f.authorize(ctx); err != nil {
			return nil, err
		}
		return &modelModule.ModelInfo{
			Name:         strings.TrimSpace(modelName),
			ProviderName: providerName,
			InstanceName: instanceName,
			ModelTypes:   []string{entity.ModelTypeOCR.String()},
		}, nil
	}
	if err := f.authorize(ctx); err != nil {
		return nil, err
	}
	modelRef = strings.TrimSpace(modelRef)
	if name, ok := builtinEmbeddingName(modelRef); ok && modelType == entity.ModelTypeEmbedding {
		info, _ := dao.GetModelProviderManager().GetModelByName("Builtin", name)
		return modelInfoFromTarget(&modelTarget{
			TenantID:     strings.TrimSpace(permission.TenantIDFromContext(ctx)),
			UserID:       strings.TrimSpace(permission.UserIDFromContext(ctx)),
			ModelName:    name,
			ModelType:    modelType,
			ProviderName: "Builtin",
			ModelInfo:    info,
		}), nil
	}
	identity, err := f.resolveModelIdentity(ctx, modelType, modelRef)
	if err != nil {
		return nil, err
	}
	if err := authorizeModelMetadataReadEE(ctx, identity); err != nil {
		return nil, err
	}
	target, err := modelTargetFromIdentity(identity, modelType)
	if err != nil {
		return nil, err
	}

	return modelInfoFromTarget(target), nil
}

// ResolveDefaultInfo returns metadata for the operation tenant's default model
// without exposing its provider driver or API credentials.
func (f *ModelFactory) ResolveDefaultInfo(ctx context.Context, modelType entity.ModelType) (*modelModule.ModelInfo, error) {
	if err := f.authorize(ctx); err != nil {
		return nil, err
	}
	ref, err := f.defaultModelReference(ctx, modelType)
	if err != nil {
		return nil, err
	}
	return f.ResolveInfo(ctx, modelType, ref)
}

func modelInfoFromTarget(target *modelTarget) *modelModule.ModelInfo {
	if target == nil {
		return nil
	}
	modelTypes := []string{target.ModelType.String()}
	if target.ModelInfo != nil && len(target.ModelInfo.ModelTypes) > 0 {
		modelTypes = append([]string(nil), target.ModelInfo.ModelTypes...)
	}
	productType := ""
	if target.ModelType != 0 {
		productType = target.ModelType.String()
	}
	info := &modelModule.ModelInfo{
		TenantID:      target.TenantID,
		UserID:        target.UserID,
		ID:            target.ModelID,
		Name:          target.ModelName,
		ProviderName:  target.ProviderName,
		InstanceID:    target.InstanceID,
		InstanceName:  target.InstanceName,
		GroupID:       target.GroupID,
		ModelTypes:    modelTypes,
		ProductType:   productType,
		ContextLength: target.ContextLength,
		MaxOutput:     target.MaxOutput,
		SupportsTools: target.SupportsTools,
		Catalog:       target.ModelInfo,
		IsSavedConfig: target.InstanceID != "" || target.ModelID != "",
	}
	if target.ModelInfo != nil {
		if target.ModelInfo.Class != nil {
			info.ModelClass = *target.ModelInfo.Class
		}
		if target.ModelInfo.Thinking != nil {
			thinking := *target.ModelInfo.Thinking
			info.Thinking = &thinking
		}
	}
	return info
}

func inputTokenLimit(target *modelTarget) int {
	if target == nil {
		return 0
	}
	if target.ContextLength > 0 {
		return target.ContextLength
	}
	if target.ModelInfo != nil && target.ModelInfo.MaxTokens != nil {
		return *target.ModelInfo.MaxTokens
	}
	return 0
}

// modelInstanceExtra contains the instance fields consumed during model
// resolution. Other provider-specific fields remain valid and are ignored.
type modelInstanceExtra struct {
	Region  string `json:"region"`
	BaseURL string `json:"base_url"`
}

// decodeModelInstanceExtra reads only the endpoint fields used for model
// resolution, allowing existing rows to retain provider-specific JSON values.
func decodeModelInstanceExtra(raw string) (modelInstanceExtra, error) {
	if strings.TrimSpace(raw) == "" {
		return modelInstanceExtra{}, nil
	}

	var extra modelInstanceExtra
	if err := json.Unmarshal([]byte(raw), &extra); err != nil {
		return modelInstanceExtra{}, err
	}
	return extra, nil
}

// splitRightAnchoredModelName is a bare-name-tolerant variant of
// common.ParseCompositeModelName used by the Builtin / TEI short-circuit branches in
// model resolution.
//
// Those branches must accept a bare model name (no provider suffix) where
// common.ParseCompositeModelName would return an error, while still preserving any '@'
// characters embedded in the modelName portion of a multi-segment key.
// Returns the modelName, instanceName ("default" for the 2-segment form),
// and providerName ("" for the 1-segment form).
func splitRightAnchoredModelName(compositeName string) (modelName, instanceName, providerName string) {
	parts := strings.Split(compositeName, "@")
	switch len(parts) {
	case 3:
		return parts[0], parts[1], parts[2]
	case 2:
		// The 2-segment form "model@X" is ambiguous: X could be a provider
		// suffix (only "Builtin" is recognised by the TEI / Builtin
		// short-circuits that consume this helper) or part of the model
		// name itself (e.g. a quantization tag like "q8_0" in
		// "text-embedding-nomic-embed-text-v1.5@q8_0"). Treat the last
		// token as a provider only when it actually is one; otherwise
		// the whole string is the bare model name and the caller falls
		// through to its non-short-circuit path. The TEI short-circuit's
		// `modelName == teiModel` exact-match fast path already covers
		// the bare-default case where the embedded '@' happens to match
		// the TEI model identifier verbatim.
		if parts[1] == "Builtin" {
			return parts[0], "default", parts[1]
		}
		return compositeName, "", ""
	case 1:
		return parts[0], "", ""
	}
	n := len(parts)
	return strings.Join(parts[:n-2], "@"), parts[n-2], parts[n-1]
}

type tenantModelExtra struct {
	MaxTokens    json.RawMessage `json:"max_tokens"`
	ModelTypes   []string        `json:"model_types"`
	MaxDimension *int            `json:"max_dimension"`
	MaxBatchSize *int            `json:"max_batch_size"`
	Dimensions   []int           `json:"dimensions"`
	Thinking     *bool           `json:"thinking"`
}

func modelInfoWithTenantExtra(modelInfo *modelModule.Model, modelEntity *entity.TenantModel) (*modelModule.Model, error) {
	if modelEntity == nil {
		return modelInfo, nil
	}

	model := modelModule.Model{Name: modelEntity.ModelName}
	if modelInfo != nil {
		model = *modelInfo
		model.ModelTypes = append([]string(nil), modelInfo.ModelTypes...)
		model.Dimensions = append([]int(nil), modelInfo.Dimensions...)
		model.Alias = append([]string(nil), modelInfo.Alias...)
		if modelInfo.ModelTypeMap != nil {
			model.ModelTypeMap = make(map[string]bool, len(modelInfo.ModelTypeMap))
			for modelType, enabled := range modelInfo.ModelTypeMap {
				model.ModelTypeMap[modelType] = enabled
			}
		}
		if modelInfo.Thinking != nil {
			thinking := *modelInfo.Thinking
			model.Thinking = &thinking
		}
	}
	documentParseSupported := model.ModelTypeMap["doc_parse"]

	if modelEntity.ModelType != 0 {
		setModelInfoTypes(&model, entity.ModelType(modelEntity.ModelType))
		if documentParseSupported {
			model.ModelTypeMap["doc_parse"] = true
		}
	}

	if strings.TrimSpace(modelEntity.Extra) == "" {
		return &model, nil
	}
	var extra tenantModelExtra
	if err := json.Unmarshal([]byte(modelEntity.Extra), &extra); err != nil {
		return nil, err
	}

	if maxTokens := modelcontext.MaxTokensFromJSON(extra.MaxTokens); maxTokens > 0 {
		contextLength := maxTokens
		model.ContextLength = &contextLength
	}
	if modelEntity.ModelType == 0 && len(extra.ModelTypes) > 0 {
		// Persisted rows may still carry the pre-Go "image2text" or the
		// catalog "vision" spelling; collapse both to "vlm".
		model.ModelTypes = make([]string, 0, len(extra.ModelTypes))
		for _, modelType := range extra.ModelTypes {
			if modelType = entity.CanonicalModelTypeName(modelType); modelType != "" {
				model.ModelTypes = append(model.ModelTypes, modelType)
			}
		}
		model.ModelTypeMap = make(map[string]bool, len(model.ModelTypes))
		for _, modelType := range model.ModelTypes {
			model.ModelTypeMap[modelType] = true
		}
		if documentParseSupported {
			model.ModelTypeMap["doc_parse"] = true
		}
	}
	if extra.MaxDimension != nil && *extra.MaxDimension > 0 {
		model.MaxDimension = extra.MaxDimension
	}
	if extra.MaxBatchSize != nil && *extra.MaxBatchSize > 0 {
		model.MaxBatchSize = extra.MaxBatchSize
	}
	if len(extra.Dimensions) > 0 {
		model.Dimensions = append([]int(nil), extra.Dimensions...)
	}
	if extra.Thinking != nil {
		if model.Thinking == nil {
			model.Thinking = &modelModule.ModelThinking{}
		}
		model.Thinking.DefaultValue = *extra.Thinking
	}

	return &model, nil
}

func setModelInfoTypes(modelInfo *modelModule.Model, modelTypes entity.ModelType) {
	if modelInfo == nil {
		return
	}
	modelInfo.ModelTypes = modelTypes.HumanReadable()
	modelInfo.ModelTypeMap = make(map[string]bool, len(modelInfo.ModelTypes))
	for _, modelType := range modelInfo.ModelTypes {
		modelInfo.ModelTypeMap[modelType] = true
	}
}

func contextLengthFromModelInfo(modelInfo *modelModule.Model) int {
	if modelInfo == nil {
		return 0
	}
	if modelInfo.ContextLength != nil && *modelInfo.ContextLength > 0 {
		return *modelInfo.ContextLength
	}
	// max_tokens on persisted tenant/catalog model rows predates the split
	// between context_length and max_output. It represented the model's
	// context/input window, so never treat it as an output-generation cap.
	if modelInfo.MaxTokens != nil && *modelInfo.MaxTokens > 0 {
		return *modelInfo.MaxTokens
	}
	return 0
}

func maxOutputFromModelInfo(modelInfo *modelModule.Model) int {
	if modelInfo == nil || modelInfo.MaxOutput == nil || *modelInfo.MaxOutput <= 0 {
		return 0
	}
	return *modelInfo.MaxOutput
}

func (f *ModelFactory) resolveConfig(ctx context.Context, modelType entity.ModelType, modelRef string) (*modelTarget, error) {
	if err := f.authorize(ctx); err != nil {
		return nil, err
	}
	return f.resolveConfigAuthorized(ctx, modelType, modelRef)
}

func (f *ModelFactory) resolveConfigAuthorized(ctx context.Context, modelType entity.ModelType, modelRef string) (*modelTarget, error) {
	modelRef = strings.TrimSpace(modelRef)
	if modelRef == "" {
		return nil, fmt.Errorf("%w: model ref is required", errModelConfigUnavailable)
	}
	// A zero type skips category filtering for catalog-only capabilities such
	// as doc_parse that are not represented by entity.ModelType.
	return f.resolveModel(ctx, modelType, modelRef)
}

func (f *ModelFactory) authorize(ctx context.Context) error {
	if f == nil {
		return fmt.Errorf("%w: model factory is not initialized", errModelConfigUnavailable)
	}
	tenantID := strings.TrimSpace(permission.TenantIDFromContext(ctx))
	if tenantID == "" {
		return fmt.Errorf("%w: tenant id is required", errModelConfigUnavailable)
	}
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	// A user's personal tenant uses the user ID as its tenant ID. The owner
	// does not need a user_tenant membership row for that tenant; modelIdentity
	// still checks whether the requested provider belongs to a reachable tenant.
	if userID == "" || userID == tenantID {
		return nil
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckTenant(ctx, tenantID, permission.TenantMember); err != nil {
		return fmt.Errorf("%w: user %s has no access to tenant %s: %w", errModelConfigUnavailable, userID, tenantID, err)
	}
	return nil
}

func (f *ModelFactory) tenantOwnerMembership(ctx context.Context, tenantID string) (*entity.UserTenant, error) {
	if f == nil || f.userTenantDAO == nil {
		return nil, fmt.Errorf("%w: user tenant DAO is not initialized", errModelConfigUnavailable)
	}
	membership, err := f.userTenantDAO.GetOwnerByTenantID(ctx, dao.DB, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get tenant owner: %s: %w", tenantID, err)
	}
	return membership, nil
}

func (f *ModelFactory) resolveDefaultConfig(ctx context.Context, modelType entity.ModelType) (*modelTarget, error) {
	if err := f.authorize(ctx); err != nil {
		return nil, err
	}
	ref, err := f.defaultModelReference(ctx, modelType)
	if err != nil {
		return nil, err
	}
	return f.resolveConfigAuthorized(ctx, modelType, ref)
}

// DefaultModelReference exposes the tenant's configured default model
// reference for the given type, un-picked. Streaming call sites use it to keep
// a gp- group reference intact (instead of collapsing it to the picked member
// via ResolveDefaultInfo + ModelReference), so the stream adapter can still
// fail over across the group.
func (f *ModelFactory) DefaultModelReference(ctx context.Context, modelType entity.ModelType) (string, error) {
	return f.defaultModelReference(ctx, modelType)
}

// DefaultModelRefPreservingGroup resolves the tenant's default model reference
// of modelType while keeping a gp- group default UN-picked. ResolveDefaultInfo
// + ModelReference collapse a group default to its first active member, which
// both shows a member name where the UI expects the group name and pins the
// consuming feature to one member at creation time, stripping the group's
// failover provenance. Group defaults come back as the raw gp- reference;
// anything else falls through to the resolved member reference. The error is
// ErrNoDefaultModel-wrapped when no default is configured.
func (f *ModelFactory) DefaultModelRefPreservingGroup(ctx context.Context, modelType entity.ModelType) (string, error) {
	if err := f.authorize(ctx); err != nil {
		return "", err
	}
	if ref, err := f.defaultModelReference(ctx, modelType); err == nil {
		if _, isGroup := common.ParseGroupModelRef(ref); isGroup {
			return ref, nil
		}
	}
	info, err := f.ResolveDefaultInfo(ctx, modelType)
	if err != nil {
		return "", err
	}
	return ModelReference(info), nil
}

func (f *ModelFactory) defaultModelReference(ctx context.Context, modelType entity.ModelType) (string, error) {
	return f.defaultModelReferenceIn(ctx, dao.DB, modelType)
}

func (f *ModelFactory) defaultModelReferenceIn(ctx context.Context, db *gorm.DB, modelType entity.ModelType) (string, error) {
	if modelType == 0 {
		return "", fmt.Errorf("%w: model type is required", errModelConfigUnavailable)
	}
	tenantID := strings.TrimSpace(permission.TenantIDFromContext(ctx))
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	var membership *entity.UserTenant
	var err error
	if userID == "" {
		membership, err = f.userTenantDAO.GetOwnerByTenantID(ctx, db, tenantID)
	} else {
		membership, err = f.userTenantDAO.FilterByUserIDAndTenantID(ctx, db, userID, tenantID)
		if errors.Is(err, gorm.ErrRecordNotFound) && userID == tenantID {
			membership, err = f.userTenantDAO.GetOwnerByTenantID(ctx, db, tenantID)
		}
	}
	if err != nil {
		return "", fmt.Errorf("failed to get user tenant model settings: %s type %s: %w", tenantID, modelType, err)
	}
	refs, err := defaultModelReferences(db.WithContext(ctx), membership)
	if err != nil {
		return "", err
	}
	if ref := strings.TrimSpace(refs[modelType]); ref != "" {
		return ref, nil
	}
	return "", fmt.Errorf("no default %s model is set: %w", modelType, ErrNoDefaultModel)
}

func defaultModelReferences(db *gorm.DB, membership *entity.UserTenant) (map[entity.ModelType]string, error) {
	refs := userDefaultModelReferences(membership)
	if err := applyRoleDefaultModelReferences(db, membership, refs); err != nil {
		return nil, err
	}
	return refs, nil
}

func userDefaultModelReferences(membership *entity.UserTenant) map[entity.ModelType]string {
	refs := make(map[entity.ModelType]string, len(defaultModelTypeNames))
	for _, modelTypeName := range defaultModelTypeNames {
		_, _, modelType, err := defaultModelFields(modelTypeName)
		if err != nil {
			continue
		}
		modelName, modelID := defaultModelRefs(membership, modelType)
		ref := strings.TrimSpace(modelID)
		if ref == "" {
			ref = strings.TrimSpace(modelName)
		}
		if ref != "" {
			refs[modelType] = ref
		}
	}
	return refs
}

func defaultModelRefs(membership *entity.UserTenant, modelType entity.ModelType) (string, string) {
	if membership == nil {
		return "", ""
	}
	// The *_id columns are authoritative (backfilled to tenant_model row ids or
	// gp- group references); the legacy tenant_*_id columns are no longer read.
	switch modelType {
	case entity.ModelTypeChat:
		return membership.LLMID, ""
	case entity.ModelTypeEmbedding:
		return membership.EmbdID, ""
	case entity.ModelTypeRerank:
		return membership.RerankID, ""
	case entity.ModelTypeSpeech2Text:
		return membership.ASRID, ""
	case entity.ModelTypeImage2Text:
		return membership.Img2TxtID, ""
	case entity.ModelTypeTTS:
		return ptrStringValue(membership.TTSID), ""
	case entity.ModelTypeOCR:
		return ptrStringValue(membership.OCRID), ""
	case entity.ModelTypeDecision:
		return ptrStringValue(membership.DecisionID), ""
	case entity.ModelTypeScoring:
		return ptrStringValue(membership.ScoringID), ""
	default:
		return "", ""
	}
}

// ResolveModelType returns every model category supported by modelRef. A
// model may expose multiple categories, such as chat and vision.
func (s *ModelFactory) ResolveModelType(ctx context.Context, modelRef string) ([]entity.ModelType, error) {
	if err := s.authorize(ctx); err != nil {
		return nil, err
	}
	modelRef = strings.TrimSpace(modelRef)
	if _, ok := builtinEmbeddingName(modelRef); ok {
		return []entity.ModelType{entity.ModelTypeEmbedding}, nil
	}
	identity, err := s.resolveModelIdentity(ctx, 0, modelRef)
	if err != nil {
		return nil, err
	}
	if err := authorizeModelMetadataReadEE(ctx, identity); err != nil {
		return nil, err
	}
	return modelTypesFromBitmask(identity.modelType), nil
}

type modelIdentity struct {
	tenantID       string
	userID         string
	modelName      string
	modelEntity    *entity.TenantModel
	providerEntity *entity.TenantModelProvider
	instanceEntity *entity.TenantModelInstance
	modelType      entity.ModelType
	groupID        string
}

func toolSupportFromEnrollment(extra, instanceAPIKey, providerName, modelName string) bool {
	if supported, ok := extraToolSupport(extra); ok {
		return supported
	}
	if supported, ok := extraToolSupport(instanceAPIKey); ok {
		return supported
	}
	return catalogToolSupport(providerName, modelName)
}

func extraToolSupport(extra string) (bool, bool) {
	if strings.TrimSpace(extra) == "" {
		return false, false
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(extra), &fields); err != nil {
		return false, false
	}
	value, ok := fields["is_tools"]
	if !ok {
		return false, false
	}
	switch value := value.(type) {
	case bool:
		return value, true
	case string:
		return strings.EqualFold(strings.TrimSpace(value), "true"), true
	case float64:
		return value != 0, true
	default:
		return false, false
	}
}

func catalogToolSupport(providerName, modelName string) bool {
	providerManager := dao.GetModelProviderManager()
	provider := providerManager.FindProvider(modelModule.CatalogProviderName(providerName))
	if provider == nil {
		return false
	}
	model := providerManager.FindModel(provider, modelName)
	return model != nil && model.Tools != nil && model.Tools.Support
}

// resolveModelIdentity resolves saved IDs and composite names before applying the
// same ownership, relationship, status and resource permission checks.
func (s *ModelFactory) resolveModelIdentity(ctx context.Context, requestedType entity.ModelType, modelRef string) (*modelIdentity, error) {
	if s == nil || s.modelDAO == nil || s.modelProviderDAO == nil || s.modelInstanceDAO == nil {
		return nil, fmt.Errorf("%w: model factory is not initialized", errModelConfigUnavailable)
	}
	if modelRef == "" {
		return nil, fmt.Errorf("%w: model ref is required", errModelConfigUnavailable)
	}
	tenantID := strings.TrimSpace(permission.TenantIDFromContext(ctx))
	if tenantID == "" {
		return nil, fmt.Errorf("%w: tenant id is required", errModelConfigUnavailable)
	}
	var model *entity.TenantModel
	var err error
	var groupID string
	if parsedGroupID, ok := common.ParseGroupModelRef(modelRef); ok {
		// A gp-<group_id> reference resolves through the group's failover
		// picker instead of a single saved row. Enterprise-only; the community
		// stub rejects the reference. The group is carried into the resolved
		// target so usage records can tell group-mediated calls from direct
		// model calls.
		groupID = parsedGroupID
		model, err = s.pickGroupModel(ctx, tenantID, groupID, requestedType)
		if err != nil {
			return nil, err
		}
		if model == nil {
			return nil, fmt.Errorf("%w: model group %q has no available model", errModelConfigUnavailable, modelRef)
		}
	} else {
		model, err = s.modelDAO.GetByID(ctx, dao.DB, modelRef)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	return s.resolveModelRecords(ctx, requestedType, modelRef, &modelIdentity{modelEntity: model, groupID: groupID})
}

// resolveModelRecords loads the remaining configuration and applies the same
// provider, instance and model checks to all resolved references.
func (s *ModelFactory) resolveModelRecords(ctx context.Context, requestedType entity.ModelType, modelRef string, identity *modelIdentity) (*modelIdentity, error) {
	tenantID := strings.TrimSpace(permission.TenantIDFromContext(ctx))
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	owner, err := s.tenantOwnerMembership(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if identity == nil {
		identity = &modelIdentity{}
	}
	identity.tenantID = tenantID
	identity.userID = userID
	var candidates []*entity.TenantModel
	model := identity.modelEntity
	if model != nil {
		identity.modelName = model.ModelName
		identity.modelType = entity.ModelType(model.ModelType)
		if identity.providerEntity == nil {
			identity.providerEntity, err = s.modelProviderDAO.GetByID(ctx, dao.DB, model.ProviderID)
			if err != nil {
				return nil, fmt.Errorf("%w: provider id=%s lookup failed: %w", errModelConfigUnavailable, model.ProviderID, err)
			}
		}
		identity.instanceEntity, err = s.modelInstanceDAO.GetByID(ctx, dao.DB, model.InstanceID)
		if err != nil {
			return nil, fmt.Errorf("%w: instance id=%s lookup failed: %w", errModelConfigUnavailable, model.InstanceID, err)
		}
	} else {
		name, instanceName, providerName, parseErr := common.ParseCompositeModelName(modelRef)
		if parseErr != nil {
			return nil, fmt.Errorf("%w: model %q has no saved model row or valid composite name: %v", errModelConfigUnavailable, modelRef, parseErr)
		}
		identity.modelName = name
		identity.providerEntity, err = s.modelProviderDAO.GetByTenantIDAndUserIDAndProviderName(ctx, dao.DB, tenantID, owner.UserID, providerName)
		if err != nil {
			return nil, fmt.Errorf("%w: provider %q lookup failed: %w", errModelConfigUnavailable, providerName, err)
		}
		identity.instanceEntity, err = s.modelInstanceDAO.GetByProviderIDAndInstanceName(ctx, dao.DB, identity.providerEntity.ID, instanceName)
		if err != nil {
			return nil, fmt.Errorf("%w: instance %q lookup failed: %w", errModelConfigUnavailable, instanceName, err)
		}
		candidates, err = s.modelDAO.GetModelsByProviderIDAndInstanceIDAndModelName(ctx, dao.DB, identity.providerEntity.ID, identity.instanceEntity.ID, name)
		if err != nil {
			return nil, fmt.Errorf("model %q lookup failed: %w", modelRef, err)
		}
		for _, candidate := range candidates {
			if !strings.EqualFold(candidate.Status, "active") {
				continue
			}
			identity.modelType |= entity.ModelType(candidate.ModelType)
			if identity.modelEntity == nil && (requestedType == 0 || entity.ModelType(candidate.ModelType).Has(requestedType)) {
				identity.modelEntity = candidate
			}
		}
		if len(candidates) == 0 {
			catalog, catalogErr := dao.GetModelProviderManager().GetModelByName(modelModule.CatalogProviderName(providerName), name)
			if catalogErr == nil && catalog != nil {
				identity.modelType = entity.ModelTypeFromStrings(catalog.ModelTypes)
			}
		}
		if requestedType != 0 && identity.modelType != 0 && !identity.modelType.Has(requestedType) {
			return nil, fmt.Errorf("%w: model %q cannot be used as %s model", errModelConfigUnavailable, modelRef, requestedType.String())
		}
		if identity.modelEntity == nil && (len(candidates) > 0 || identity.modelType == 0) {
			return nil, fmt.Errorf("%w: model %q is disabled or unavailable", errModelConfigUnavailable, modelRef)
		}
	}
	provider, instance := identity.providerEntity, identity.instanceEntity
	if provider.TenantID != tenantID && !allowSystemModelProviderForRoleDefault(ctx, provider, owner.UserID, tenantID) {
		return nil, fmt.Errorf("%w: tenant %s can use only its owner's model configuration", errModelConfigUnavailable, tenantID)
	}
	if instance.ProviderID != provider.ID {
		return nil, fmt.Errorf("%w: instance id=%s does not belong to provider id=%s", errModelConfigUnavailable, instance.ID, provider.ID)
	}
	if !strings.EqualFold(instance.Status, "active") {
		return nil, fmt.Errorf("%w: model instance %q is disabled", errModelConfigUnavailable, instance.InstanceName)
	}
	if identity.modelEntity != nil && !strings.EqualFold(identity.modelEntity.Status, "active") {
		return nil, fmt.Errorf("%w: tenant model %q is disabled", errModelConfigUnavailable, modelRef)
	}
	checkedModels := candidates
	if requestedType != 0 || model != nil {
		checkedModels = nil
		if identity.modelEntity != nil {
			checkedModels = []*entity.TenantModel{identity.modelEntity}
		}
	}
	nonOwnerPermissionsChecked := false
	if provider.UserID != owner.UserID {
		permissionCtx := ctx
		if userID == "" && provider.TenantID == "" && provider.UserID == "" {
			permissionCtx = permission.WithIdentity(ctx, owner.UserID, tenantID)
		}
		if err := authorizeNonOwnerModelConfiguration(permissionCtx, provider, instance, checkedModels); err != nil {
			return nil, fmt.Errorf("%w: user %s cannot use model configuration owned by %s: %w", errModelConfigUnavailable, userID, provider.UserID, err)
		}
		nonOwnerPermissionsChecked = true
	}
	if userID != "" && !nonOwnerPermissionsChecked {
		checker := permission.NewDatabaseChecker(dao.DB)
		resourceRefs := []permission.ResourceRef{
			{Kind: permission.ResourceKindModelProvider, ID: provider.ID},
			{Kind: permission.ResourceKindModelInstance, ID: instance.ID},
		}
		for _, candidate := range checkedModels {
			if strings.EqualFold(candidate.Status, "active") {
				resourceRefs = append(resourceRefs, permission.ResourceRef{Kind: permission.ResourceKindModel, ID: candidate.ID})
			}
		}
		checkResource := func(ref permission.ResourceRef) error {
			operation := permission.OperationUse
			if ref.Kind == permission.ResourceKindModelProvider {
				operation = permission.OperationRead
			}
			if err := checker.CheckResource(ctx, ref, operation); err != nil {
				switch ref.Kind {
				case permission.ResourceKindModelProvider:
					return fmt.Errorf("%w: user %s cannot read model provider %q: %w", errModelConfigUnavailable, userID, provider.ProviderName, err)
				case permission.ResourceKindModelInstance:
					return fmt.Errorf("%w: user %s cannot use model instance %q: %w", errModelConfigUnavailable, userID, instance.InstanceName, err)
				default:
					return fmt.Errorf("%w: user %s cannot use model %q: %w", errModelConfigUnavailable, userID, modelRef, err)
				}
			}
			return nil
		}
		accesses, accessErr := checker.ResolveAccesses(ctx, resourceRefs)
		for _, ref := range resourceRefs {
			operation := permission.OperationUse
			if ref.Kind == permission.ResourceKindModelProvider {
				operation = permission.OperationRead
			}
			if accessErr == nil {
				if access, ok := accesses[ref]; ok && access.Allows(operation) {
					continue
				}
			}
			if err := checkResource(ref); err != nil {
				return nil, err
			}
		}
	}
	if requestedType != 0 && !identity.modelType.Has(requestedType) {
		return nil, fmt.Errorf("%w: model %q cannot be used as %s model", errModelConfigUnavailable, modelRef, requestedType.String())
	}
	return identity, nil
}

func (s *ModelFactory) resolveModel(ctx context.Context, modelType entity.ModelType, modelRef string) (*modelTarget, error) {
	if name, ok := builtinEmbeddingName(modelRef); ok && modelType == entity.ModelTypeEmbedding {
		driver := modelModule.GetBuiltinEmbeddingModel(name)
		if driver == nil {
			return nil, fmt.Errorf("%w: builtin embedding model %q not found", errModelConfigUnavailable, name)
		}
		info, _ := dao.GetModelProviderManager().GetModelByName("Builtin", name)
		config := &modelModule.APIConfig{}
		if strings.Contains(common.GetEnv(common.EnvComposeProfiles), "tei-") && name == common.GetEnv(common.EnvTEIModel) {
			baseURL := common.GetEnv(common.EnvTEIBaseURL)
			config.BaseURL = &baseURL
		}
		return builtinModelTarget(ctx, modelType, name, driver, config, info), nil
	}
	identity, err := s.resolveModelIdentity(ctx, modelType, modelRef)
	if err != nil {
		return nil, err
	}
	return s.resolveTenantModel(ctx, modelType, identity)
}

func builtinEmbeddingName(modelRef string) (string, bool) {
	if strings.Contains(common.GetEnv(common.EnvComposeProfiles), "tei-") {
		name := common.GetEnv(common.EnvTEIModel)
		pure, _, provider := splitRightAnchoredModelName(modelRef)
		if name != "" && pure == name && (provider == "Builtin" || provider == "") {
			return name, true
		}
	}
	name, _, provider, err := common.ParseCompositeModelName(modelRef)
	return name, err == nil && strings.EqualFold(provider, "Builtin")
}

func (s *ModelFactory) resolveTenantModel(ctx context.Context, modelType entity.ModelType, identity *modelIdentity) (*modelTarget, error) {
	providerEntity := identity.providerEntity
	instanceEntity := identity.instanceEntity

	catalogName := modelModule.CatalogProviderName(providerEntity.ProviderName)
	providerInfo := dao.GetModelProviderManager().FindProvider(catalogName)
	if providerInfo == nil {
		return nil, fmt.Errorf("%w: provider %q driver not found", errModelConfigUnavailable, providerEntity.ProviderName)
	}

	target, err := modelTargetFromIdentity(identity, modelType)
	if err != nil {
		return nil, err
	}

	extra, err := decodeModelInstanceExtra(instanceEntity.Extra)
	if err != nil {
		return nil, fmt.Errorf("%w: decode model instance configuration: %v", errModelConfigUnavailable, err)
	}
	apiKey := instanceEntity.APIKey
	region := extra.Region
	baseURL := extra.BaseURL
	driver, err := newModelDriverForBaseURL(providerInfo.ModelDriver, providerEntity.ProviderName, region, baseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: create model driver: %v", errModelConfigUnavailable, err)
	}

	target.Driver = driver
	target.APIConfig = &modelModule.APIConfig{ApiKey: &apiKey, Region: &region, BaseURL: &baseURL}
	return target, nil
}

func modelTargetFromIdentity(identity *modelIdentity, modelType entity.ModelType) (*modelTarget, error) {
	modelEntity, providerEntity, instanceEntity := identity.modelEntity, identity.providerEntity, identity.instanceEntity
	catalogName := modelModule.CatalogProviderName(providerEntity.ProviderName)
	modelInfo, _ := dao.GetModelProviderManager().GetModelByName(catalogName, identity.modelName)
	modelInfo, err := modelInfoWithTenantExtra(modelInfo, modelEntity)
	if err != nil {
		return nil, fmt.Errorf("%w: read model metadata: %v", errModelConfigUnavailable, err)
	}

	if modelEntity != nil && identity.modelType != 0 {
		documentParseSupported := modelInfo.ModelTypeMap["doc_parse"]
		setModelInfoTypes(modelInfo, identity.modelType)
		if documentParseSupported {
			modelInfo.ModelTypeMap["doc_parse"] = true
		}
	}

	modelExtra := ""
	modelID := ""
	if modelEntity != nil {
		modelExtra = modelEntity.Extra
		modelID = modelEntity.ID
	}
	targetTenantID := identity.tenantID
	if providerEntity != nil && providerEntity.TenantID != "" {
		targetTenantID = providerEntity.TenantID
	}
	return &modelTarget{
		TenantID:      targetTenantID,
		UserID:        identity.userID,
		ModelID:       modelID,
		ModelName:     identity.modelName,
		ModelType:     modelType,
		ProviderName:  providerEntity.ProviderName,
		InstanceID:    instanceEntity.ID,
		InstanceName:  instanceEntity.InstanceName,
		GroupID:       identity.groupID,
		ModelInfo:     modelInfo,
		ContextLength: contextLengthFromModelInfo(modelInfo),
		MaxOutput:     maxOutputFromModelInfo(modelInfo),
		SupportsTools: toolSupportFromEnrollment(modelExtra, instanceEntity.APIKey, providerEntity.ProviderName, identity.modelName),
	}, nil
}

func builtinModelTarget(ctx context.Context, modelType entity.ModelType, modelName string, driver modelModule.ModelDriver, apiConfig *modelModule.APIConfig, modelInfo *modelModule.Model) *modelTarget {
	var apiKey string
	if apiConfig != nil && apiConfig.ApiKey != nil {
		apiKey = *apiConfig.ApiKey
	}
	return &modelTarget{
		TenantID:      strings.TrimSpace(permission.TenantIDFromContext(ctx)),
		UserID:        strings.TrimSpace(permission.UserIDFromContext(ctx)),
		ModelName:     modelName,
		ModelType:     modelType,
		ProviderName:  "Builtin",
		Driver:        driver,
		APIConfig:     apiConfig,
		ModelInfo:     modelInfo,
		ContextLength: contextLengthFromModelInfo(modelInfo),
		MaxOutput:     maxOutputFromModelInfo(modelInfo),
		SupportsTools: toolSupportFromEnrollment("", apiKey, "Builtin", modelName),
	}
}

func modelTypesFromBitmask(modelType entity.ModelType) []entity.ModelType {
	modelTypes := make([]entity.ModelType, 0, 8)
	for _, candidate := range []entity.ModelType{
		entity.ModelTypeChat,
		entity.ModelTypeEmbedding,
		entity.ModelTypeSpeech2Text,
		entity.ModelTypeImage2Text,
		entity.ModelTypeRerank,
		entity.ModelTypeTTS,
		entity.ModelTypeOCR,
		entity.ModelTypeDecision,
		entity.ModelTypeScoring,
	} {
		if modelType.Has(candidate) {
			modelTypes = append(modelTypes, candidate)
		}
	}
	return modelTypes
}

// ResolvedModelTarget exposes a resolved model's provider details — driver, model name,
// base URL and credentials. Unlike ResolveInfo it deliberately DOES expose the driver and
// credentials, so it is an internal escape hatch for paths that must hand the provider
// endpoint and token to an external system (the mode 8 Codex agent) instead of building an
// in-process model. Keep it out of public APIs.
type ResolvedModelTarget struct {
	ProviderName string
	ModelName    string
	// InstanceName is the provider instance the model is served by (e.g. "zyf"). Two
	// candidates routinely share provider and model and differ only here — the endpoint and
	// credentials come from the instance — so it is what distinguishes them to a human.
	InstanceName string
	Driver       modelModule.ModelDriver
	BaseURL      string
	APIKey       string
}

// ResolveChatTarget resolves a chat model reference to its provider details.
// The caller's identity is read from ctx (permission.WithIdentity).
func (f *ModelFactory) ResolveChatTarget(ctx context.Context, modelRef string) (*ResolvedModelTarget, error) {
	target, err := f.resolveConfig(ctx, entity.ModelTypeChat, modelRef)
	if err != nil {
		return nil, err
	}
	return resolvedTargetFrom(target), nil
}

// ResolveDefaultChatTarget resolves the tenant's default chat model to its provider details.
func (f *ModelFactory) ResolveDefaultChatTarget(ctx context.Context) (*ResolvedModelTarget, error) {
	target, err := f.resolveDefaultConfig(ctx, entity.ModelTypeChat)
	if err != nil {
		return nil, err
	}
	return resolvedTargetFrom(target), nil
}

func resolvedTargetFrom(t *modelTarget) *ResolvedModelTarget {
	r := &ResolvedModelTarget{
		ProviderName: t.ProviderName,
		ModelName:    t.ModelName,
		InstanceName: t.InstanceName,
		Driver:       t.Driver,
	}
	if t.APIConfig != nil {
		if t.APIConfig.BaseURL != nil {
			r.BaseURL = *t.APIConfig.BaseURL
		}
		if t.APIConfig.ApiKey != nil {
			r.APIKey = *t.APIConfig.ApiKey
		}
	}
	return r
}

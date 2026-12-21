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
	"math"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
)

// SearchService search service
type SearchService struct {
	searchDAO  *dao.SearchDAO
	datasetDAO *dao.KnowledgebaseDAO
}

// NewSearchService create search service
func NewSearchService() *SearchService {
	return &SearchService{
		searchDAO:  dao.NewSearchDAO(),
		datasetDAO: dao.NewKnowledgebaseDAO(),
	}
}

// SearchWithTenantInfo search with tenant info
type SearchWithTenantInfo struct {
	*entity.Search
	Nickname     string `json:"nickname"`
	TenantAvatar string `json:"tenant_avatar,omitempty"`
}

// ListSearchAppsRequest list search apps request
type ListSearchAppsRequest struct {
	OwnerIDs []string `json:"owner_ids,omitempty"`
}

// ListSearchAppsResponse list search apps response
type ListSearchAppsResponse struct {
	SearchApps []map[string]interface{} `json:"search_apps"`
	Total      int64                    `json:"total"`
}

type SearchPermissionFilter struct {
	ID    string `json:"id"`
	Count int64  `json:"count"`
}

type SearchFiltersResponse struct {
	Filter struct {
		Owner      []*entity.SearchOwnerFilter `json:"owner"`
		Permission []SearchPermissionFilter    `json:"permission,omitempty"`
	} `json:"filter"`
	Total int64 `json:"total"`
}

type SearchShareDetail struct {
	ID           string                 `json:"id"`
	Avatar       *string                `json:"avatar"`
	TenantID     string                 `json:"tenant_id"`
	Name         string                 `json:"name"`
	Description  *string                `json:"description,omitempty"`
	CreatedBy    string                 `json:"created_by"`
	SearchConfig map[string]interface{} `json:"search_config"`
	UpdateTime   *int64                 `json:"update_time,omitempty"`
}

// ListSearches list search apps with advanced filtering (equivalent to list_search_app)
func (s *SearchService) ListSearches(ctx context.Context, keywords string, page, pageSize int, terms []dao.OrderTerm, ownerIDs []string, permissionFilter int32) (*ListSearchAppsResponse, error) {
	checker := permission.NewDatabaseChecker(dao.DB)
	scope, err := checker.QueryScope(ctx, permission.ScopeQuery{
		Kind:             permission.ResourceKindSearchApp,
		Operation:        permission.OperationRead,
		PermissionFilter: permissionFilter,
	})
	if err != nil {
		return nil, err
	}
	searches, total, err := s.searchDAO.ListByQueryScope(ctx, dao.DB, scope, ownerIDs, page, pageSize, terms, keywords)
	if err != nil {
		return nil, err
	}

	// Convert to response format
	searchApps := make([]map[string]interface{}, len(searches))
	refs := make([]permission.ResourceRef, 0, len(searches))
	for _, search := range searches {
		refs = append(refs, permission.ResourceRef{
			Kind: permission.ResourceKindSearchApp,
			ID:   search.ID,
		})
	}
	accesses, err := checker.ResolveAccesses(ctx, refs)
	if err != nil {
		return nil, err
	}
	for i, search := range searches {
		ref := permission.ResourceRef{Kind: permission.ResourceKindSearchApp, ID: search.ID}
		access, ok := accesses[ref]
		if !ok {
			access, err = checker.ResolveAccess(ctx, ref)
			if err != nil {
				return nil, err
			}
		}
		searchApps[i] = s.toSearchAppResponse(search)
		searchApps[i]["operator_permission"] = access.PermissionMask
	}
	return &ListSearchAppsResponse{
		SearchApps: searchApps,
		Total:      total,
	}, nil
}

func (s *SearchService) ListSearchFilters(ctx context.Context) (*SearchFiltersResponse, error) {
	cachedCtx := permission.WithRequestCache(ctx)
	checker := permission.NewDatabaseChecker(dao.DB)
	scopeQuery := permission.ScopeQuery{
		Kind:      permission.ResourceKindSearchApp,
		Operation: permission.OperationRead,
	}
	scope, err := checker.QueryScope(cachedCtx, scopeQuery)
	if err != nil {
		return nil, err
	}
	var total int64
	if err := scope.Apply(dao.DB.WithContext(cachedCtx).Model(&entity.Search{})).Count(&total).Error; err != nil {
		return nil, err
	}
	owners, err := s.searchDAO.GetOwnerFilterByQuery(cachedCtx, scope.Apply(dao.DB.WithContext(cachedCtx).Model(&entity.Search{})))
	if err != nil {
		return nil, err
	}
	resp := &SearchFiltersResponse{Total: total}
	resp.Filter.Owner = owners
	resp.Filter.Permission = make([]SearchPermissionFilter, 0)
	if !permission.ResourcePermissionFilterEnabled() {
		return resp, nil
	}
	for _, option := range []struct {
		id         string
		permission int32
	}{
		{"read", permission.ResourcePermissionRead},
		{"write", permission.ResourcePermissionWrite},
		{"manage", permission.ResourcePermissionManage},
		{"owner", permission.ResourcePermissionOwner},
	} {
		filterQuery := scopeQuery
		filterQuery.PermissionFilter = option.permission
		filterScope, err := checker.QueryScope(cachedCtx, filterQuery)
		if err != nil {
			return nil, err
		}
		var count int64
		if err := filterScope.Apply(dao.DB.WithContext(cachedCtx).Model(&entity.Search{})).Count(&count).Error; err != nil {
			return nil, err
		}
		if count > 0 {
			resp.Filter.Permission = append(resp.Filter.Permission, SearchPermissionFilter{ID: option.id, Count: count})
		}
	}
	return resp, nil
}

// toSearchAppResponse converts search model to response format
func (s *SearchService) toSearchAppResponse(search *entity.SearchListItem) map[string]interface{} {
	nickname := ""
	if search.Nickname != nil {
		nickname = *search.Nickname
	}
	if nickname == "" {
		nickname = search.UserID
	}
	result := map[string]interface{}{
		"id":            search.ID,
		"user_id":       search.UserID,
		"tenant_id":     search.TenantID,
		"name":          search.Name,
		"description":   search.Description,
		"created_by":    search.CreatedBy,
		"status":        search.Status,
		"create_time":   search.CreateTime,
		"update_time":   search.UpdateTime,
		"search_config": BuildSearchConfigResponse(map[string]interface{}(search.SearchConfig)),
		"nickname":      nickname,
	}

	if search.Avatar != nil {
		result["avatar"] = *search.Avatar
	}
	if search.TenantAvatar != nil {
		result["tenant_avatar"] = *search.TenantAvatar
	}

	return result
}

// CreateSearchResponse create search response
// Returns {"search_id": <search id>}.
type CreateSearchResponse struct {
	SearchID string `json:"search_id"` // UUID format
}

// CreateSearch creates a new search app
// Steps:
// 1. Get JSON request body with name (required) and description (optional)
// 2. Validate name is a string, non-empty, and at most 128 characters
// 3. Generate unique name using duplicate_name(SearchService.query, name, tenant_id)
// 4. Generate UUID for search ID
// 5. Set fields: id, name, description, tenant_id, created_by
// 6. Save to database within DB.atomic() transaction
// 7. Return {search_id: id} on success
func (s *SearchService) CreateSearch(ctx context.Context, name string, description *string) (*CreateSearchResponse, error) {
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckFeature(ctx, "search", permission.ActionWrite); err != nil {
		return nil, err
	}
	if err := common.ValidateNameRunes(name, common.NameLimit128); err != nil {
		return nil, err
	}

	// Generate UUID for search ID
	searchID := common.GenerateUUID()

	// Generate unique name
	// search.name is a 128-character column; keep generated names within it.
	uniqueName, err := common.UniqueName(name, common.NameLimit128, func(candidate string) (bool, error) {
		existing, err := s.searchDAO.GetByNameAndTenant(ctx, dao.DB, candidate, tenantID)
		if err != nil {
			return false, err
		}
		return len(existing) > 0, nil
	})

	if err != nil {
		return nil, err
	}

	// Create search entity
	search := &entity.Search{
		ID:           searchID,
		UserID:       userID,
		TenantID:     tenantID,
		Name:         uniqueName,
		CreatedBy:    userID,
		SearchConfig: make(entity.JSONMap),
	}

	if description != nil {
		search.Description = description
	}

	// Set default status ("1" = valid/active)
	status := "1"
	search.Status = &status

	// Save to database
	if err = dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.searchDAO.Create(ctx, tx, search); err != nil {
			return err
		}
		return permission.NewDatabaseChecker(tx).GrantResourceOwner(ctx, permission.ResourceRef{Kind: permission.ResourceKindSearchApp, ID: search.ID})
	}); err != nil {
		return nil, fmt.Errorf("failed to create search: %w", err)
	}

	return &CreateSearchResponse{
		SearchID: searchID,
	}, nil
}

func (s *SearchService) GetSearchDetail(ctx context.Context, searchID string) (*entity.Search, error) {
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindSearchApp,
		ID:   searchID,
	}, permission.OperationRead); err != nil {
		return nil, err
	}
	search, err := s.searchDAO.GetByID(ctx, dao.DB, searchID)
	if err != nil {
		return nil, fmt.Errorf("can't find this Search App")
	}

	return search, nil
}

func (s *SearchService) GetSearchOperatorPermission(ctx context.Context, searchID string) (int32, error) {
	access, err := permission.NewDatabaseChecker(dao.DB).ResolveAccess(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindSearchApp,
		ID:   searchID,
	})
	if err != nil {
		return 0, err
	}
	return access.PermissionMask, nil
}

// GetSearchShareDetail returns the joined share-detail payload for public
// searchbot pages after verifying the caller can access the search app.
func (s *SearchService) GetSearchShareDetail(ctx context.Context, searchID string) (*SearchShareDetail, error) {
	if _, err := s.GetSearchDetail(ctx, searchID); err != nil {
		return nil, err
	}

	detail, err := s.searchDAO.GetDetailByID(ctx, dao.DB, searchID)
	if err != nil {
		return nil, err
	}
	if detail == nil {
		return nil, fmt.Errorf("can't find this Search App")
	}

	return &SearchShareDetail{
		ID:           detail.ID,
		Avatar:       detail.Avatar,
		TenantID:     detail.TenantID,
		Name:         detail.Name,
		Description:  detail.Description,
		CreatedBy:    detail.CreatedBy,
		SearchConfig: BuildSearchConfigResponse(detail.SearchConfig),
		UpdateTime:   detail.UpdateTime,
	}, nil
}

// DeleteSearch deletes a search app by ID
func (s *SearchService) DeleteSearch(ctx context.Context, searchID string) error {
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindSearchApp,
		ID:   searchID,
	}, permission.OperationDelete); err != nil {
		return err
	}
	if err := s.searchDAO.DeleteByID(ctx, dao.DB, searchID); err != nil {
		return fmt.Errorf("failed to delete search App %s: %w", searchID, err)
	}

	return nil
}

type SearchCompletionPlan struct {
	TenantID   string
	SearchID   string
	Question   string
	DatasetIDs []string
	ModelID    string
	Options    AskStreamOptions
}

// newDatasetUseChecker is the seam used by completion-plan authorization.
var newDatasetUseChecker = func(db *gorm.DB) permission.ResourceChecker {
	return permission.NewDatabaseChecker(db)
}

// checkDatasetsUsable maps dataset IDs to resource refs and delegates the
// batch load plus ordered fallback to the shared permission helper. Reusing
// that helper keeps completion-plan authorization consistent with every other
// caller that authorizes a set of datasets.
func checkDatasetsUsable(ctx context.Context, checker permission.ResourceChecker, datasetIDs []string) error {
	if len(datasetIDs) == 0 {
		return nil
	}
	refs := make([]permission.ResourceRef, 0, len(datasetIDs))
	seen := make(map[string]bool, len(datasetIDs))
	for _, id := range datasetIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: id})
	}
	return permission.CheckResources(ctx, checker, refs, permission.OperationUse)
}

func (s *SearchService) PrepareCompletion(ctx context.Context, searchID string, req *SearchCompletionsRequest) (*SearchCompletionPlan, common.ErrorCode, error) {
	searchID = strings.TrimSpace(searchID)
	if searchID == "" {
		return nil, common.CodeBadRequest, fmt.Errorf("search_id is required")
	}
	if req == nil {
		return nil, common.CodeArgumentError, fmt.Errorf("question is required")
	}
	question, err := ResolveCompletionQuestion(req.Question, req.Query, req.Messages)
	if err != nil {
		return nil, common.CodeArgumentError, err
	}
	question = strings.TrimSpace(question)
	if question == "" {
		return nil, common.CodeArgumentError, fmt.Errorf("question is required")
	}

	searchDetail, err := s.GetDetail(ctx, searchID)
	if err != nil || searchDetail == nil {
		if permissionresponse.IsPermissionError(err) {
			code, permissionErr := permissionresponse.NormalizeHidden(err)
			return nil, code, permissionErr
		}
		return nil, common.CodeDataError, fmt.Errorf("cannot find search %s", searchID)
	}
	searchConfig := searchConfigMapFromValue(searchDetail["search_config"])

	datasetIDs := stringSliceFromSearchConfig(searchConfig["kb_ids"])
	if len(datasetIDs) == 0 {
		datasetIDs = stringSliceFromSearchConfig(req.KBIDs)
	}
	if len(datasetIDs) == 0 {
		return nil, common.CodeDataError, fmt.Errorf("`kb_ids` is required")
	}

	if err := checkDatasetsUsable(ctx, newDatasetUseChecker(dao.DB), datasetIDs); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}
	tenantID, _ := searchDetail["tenant_id"].(string)
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return nil, common.CodeDataError, fmt.Errorf("search %s has no tenant", searchID)
	}

	modelID, _ := stringFromSearchConfig(searchConfig["chat_id"])
	if modelID == "" {
		factory := NewModelFactory()
		tenantCtx := permission.WithTenantID(ctx, tenantID)
		// A gp- default must keep its group reference: resolving it here
		// would pin a single member ID into the completion plan and strip
		// the streaming adapter's ability to fail over across the group.
		if ref, refErr := factory.defaultModelReference(tenantCtx, entity.ModelTypeChat); refErr == nil {
			if _, isGroup := common.ParseGroupModelRef(ref); isGroup {
				modelID = ref
			}
		}
		if modelID == "" {
			if info, infoErr := factory.ResolveDefaultInfo(tenantCtx, entity.ModelTypeChat); infoErr == nil {
				modelID = ModelReference(info)
			}
		}
	}

	return &SearchCompletionPlan{
		TenantID:   tenantID,
		SearchID:   searchID,
		Question:   question,
		DatasetIDs: datasetIDs,
		ModelID:    modelID,
		Options:    BuildAskStreamOptions(searchID, searchConfig),
	}, common.CodeSuccess, nil
}

// BuildAskStreamOptions maps a saved search configuration to Ask retrieval options.
// When searchID is present, cross_languages is intentionally left empty so
// retrieval reads both languages and the translation model from the same
// authorized Search App snapshot.
func BuildAskStreamOptions(searchID string, searchConfig map[string]interface{}) AskStreamOptions {
	trimmedSearchID := strings.TrimSpace(searchID)
	opts := AskStreamOptions{
		SearchID: trimmedSearchID,
		DocIDs:   stringSliceFromSearchConfig(searchConfig["doc_ids"]),
	}
	if trimmedSearchID == "" {
		opts.CrossLanguages = ResolveCrossLanguages(nil, searchConfig)
	}
	if value, ok := intFromSearchConfig(searchConfig["top_k"]); ok {
		opts.TopK = &value
	}
	if value, ok := intFromSearchConfig(searchConfig["rerank_candidates_count"]); ok {
		opts.RerankCandidatesCount = &value
	}
	if value, ok := searchConfigMapValue(searchConfig["meta_data_filter"]); ok {
		opts.Filter = value
	}
	if value, ok := stringFromSearchConfig(searchConfig["rerank_id"]); ok {
		opts.RerankID = &value
	}
	if value, ok := searchConfig["keyword"].(bool); ok {
		opts.Keyword = &value
	}
	if value, ok := floatFromSearchConfig(searchConfig["similarity_threshold"]); ok {
		opts.SimilarityThreshold = &value
	}
	keywordsSimilarityWeight, _ := similarityWeightFromMap(searchConfig, "keywords_similarity_weight")
	vectorSimilarityWeight, _ := similarityWeightFromMap(searchConfig, "vector_similarity_weight")
	if value, err := ResolveVectorSimilarityWeight(keywordsSimilarityWeight, vectorSimilarityWeight); err == nil && value != nil {
		opts.VectorSimilarityWeight = value
	}
	if llmSetting, ok := searchConfigMapValue(searchConfig["llm_setting"]); ok {
		opts.Temperature = generationFloat(llmSetting, "temperature", DefaultAskTemperature)
		opts.TopP = generationFloat(llmSetting, "top_p", DefaultAskTopP)
	}
	return opts
}

// generationFloat resolves a chat-generation parameter from the llm_setting
// saved in search_config: the user-configured value is kept only when the
// {key}_enabled flag is enabled (absent flags count as enabled) and the value
// is present; otherwise the parameter's default fallback is substituted.
func generationFloat(llmSetting map[string]interface{}, key string, fallback float64) *float64 {
	if enabled, ok := llmSetting[key+"_enabled"].(bool); ok && !enabled {
		return &fallback
	}
	if v, ok := floatFromSearchConfig(llmSetting[key]); ok {
		return &v
	}
	return &fallback
}

func searchConfigMapFromValue(value interface{}) map[string]interface{} {
	if result, ok := searchConfigMapValue(value); ok {
		return result
	}
	return map[string]interface{}{}
}

func searchConfigMapValue(value interface{}) (map[string]interface{}, bool) {
	switch typed := value.(type) {
	case nil:
		return nil, false
	case map[string]interface{}:
		return typed, true
	case entity.JSONMap:
		return typed, true
	default:
		return nil, false
	}
}

// ResolveCrossLanguages prefers nonblank request languages over the saved search list.
func ResolveCrossLanguages(requested []string, searchConfig map[string]any) []string {
	if languages := stringSliceFromSearchConfig(requested); len(languages) > 0 {
		return languages
	}
	return stringSliceFromSearchConfig(searchConfig["cross_languages"])
}

// ClassifyModelCallError maps a model resolution or provider invocation error
// to a fixed log category and optional HTTP status code without exposing raw
// provider response bodies that may echo prompts or user queries.
func ClassifyModelCallError(err error) (reason string, statusCode int) {
	if err == nil {
		return "", 0
	}
	if errors.Is(err, context.Canceled) {
		return "context_canceled", 0
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout", 0
	}
	var statusErr *modelModule.APIStatusError
	if errors.As(err, &statusErr) {
		return "provider_http_error", statusErr.Status
	}
	if errors.Is(err, permission.ErrUnauthenticated) ||
		errors.Is(err, permission.ErrPermissionDenied) ||
		errors.Is(err, permission.ErrMembershipNotFound) {
		return "model_access_denied", 0
	}
	if errors.Is(err, ErrNoDefaultModel) {
		return "default_model_unconfigured", 0
	}
	if errors.Is(err, errModelConfigUnavailable) {
		return "model_unavailable", 0
	}
	return "model_call_failed", 0
}

func logSearchTranslationFailure(stage string, err error, hasExplicitModel, isModelGroup bool, languageCount int) {
	reason, statusCode := ClassifyModelCallError(err)
	fields := []zap.Field{
		zap.String("stage", stage),
		zap.String("reason", reason),
		zap.Bool("hasExplicitModel", hasExplicitModel),
		zap.Bool("isModelGroup", isModelGroup),
		zap.Int("languageCount", languageCount),
	}
	if statusCode > 0 {
		fields = append(fields, zap.Int("statusCode", statusCode))
	}
	common.Warn("Failed to translate search question", fields...)
}

// TranslateSearchQuestion translates a retrieval question according to the
// Search App's model selection policy:
//   - Empty languages or empty question: skips translation.
//   - Search App present with an explicit single chat_id: resolves only that
//     model in the Search App's tenant using the caller's identity and never
//     falls back to a tenant default model.
//   - Search App present with a gp- model group: preserves in-group failover
//     and never falls back outside the group.
//   - Missing or empty chat_id uses the app tenant's default. Invalid types
//     skip translation so malformed settings cannot redirect a query.
//   - Search App present with missing tenant: refuses to fall back to the
//     dataset tenant and returns the original question.
//   - No Search App: uses the dataset tenant's default chat model.
func TranslateSearchQuestion(ctx context.Context, question string, languages []string, datasetTenantID, searchID, searchTenantID string, searchConfig map[string]any) string {
	if len(languages) == 0 || question == "" {
		return question
	}
	searchID = strings.TrimSpace(searchID)
	searchTenantID = strings.TrimSpace(searchTenantID)

	if searchID != "" {
		if searchTenantID == "" {
			common.Warn("Skipping search question translation",
				zap.String("reason", "missing_search_tenant"),
				zap.Int("languageCount", len(languages)))
			return question
		}
		raw, configured := searchConfig["chat_id"]
		chatID, valid := raw.(string)
		if configured && !valid {
			common.Warn("Skipping search question translation", zap.String("reason", "invalid_chat_id"))
			return question
		}
		modelID := strings.TrimSpace(chatID)
		// WithTenantID preserves the active tenant, which may differ from the
		// owner of the authorized search app and its saved model. Preserve the
		// caller's user ID rather than escalating to the app owner.
		modelCtx := permission.WithIdentity(ctx, permission.UserIDFromContext(ctx), searchTenantID)
		if modelID == "" {
			translated, err := CrossLanguages(modelCtx, searchTenantID, "", question, languages)
			if err != nil {
				logSearchTranslationFailure("translate_default", err, false, false, len(languages))
				return question
			}
			return translated
		}
		if _, isGroup := common.ParseGroupModelRef(modelID); isGroup {
			translated, err := CrossLanguages(modelCtx, searchTenantID, modelID, question, languages)
			if err != nil {
				logSearchTranslationFailure("translate_group", err, true, true, len(languages))
				return question
			}
			return translated
		}
		chatModel, err := NewModelFactory().NewChatModel(modelCtx, modelID)
		if err != nil || chatModel == nil {
			if err == nil {
				err = errModelConfigUnavailable
			}
			logSearchTranslationFailure("resolve_model", err, true, false, len(languages))
			return question
		}
		translated, err := crossLanguagesWithModel(modelCtx, chatModel, question, languages)
		if err != nil {
			logSearchTranslationFailure("translate_model", err, true, false, len(languages))
			return question
		}
		return translated
	}

	translated, err := CrossLanguages(ctx, datasetTenantID, "", question, languages)
	if err != nil {
		logSearchTranslationFailure("translate_dataset_default", err, false, false, len(languages))
		return question
	}
	return translated
}

func stringSliceFromSearchConfig(value interface{}) []string {
	switch typed := value.(type) {
	case nil:
		return nil
	case []string:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if item = strings.TrimSpace(item); item != "" {
				result = append(result, item)
			}
		}
		return result
	case common.StringSlice:
		return stringSliceFromSearchConfig([]string(typed))
	case []interface{}:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if value, ok := stringFromSearchConfig(item); ok {
				result = append(result, value)
			}
		}
		return result
	default:
		if value, ok := stringFromSearchConfig(value); ok {
			return []string{value}
		}
		return nil
	}
}

func stringFromSearchConfig(value interface{}) (string, bool) {
	typed, ok := value.(string)
	if !ok {
		return "", false
	}
	typed = strings.TrimSpace(typed)
	return typed, typed != ""
}

func intFromSearchConfig(value interface{}) (int, bool) {
	return common.ToIntNum(value)
}

func floatFromSearchConfig(value interface{}) (float64, bool) {
	// Keep the original narrow contract: common.ToFloat also parses strings
	// (including "NaN" and "Inf"), which would let a persisted llm_setting
	// value reach the LLM request body and break json.Marshal.
	switch value.(type) {
	case float64, float32, int, int64:
		f, ok := common.ToFloat(value)
		if ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, true
		}
	}
	return 0, false
}

// BuildSearchConfigResponse returns the public search configuration without
// exposing the internally persisted vector weight.
func BuildSearchConfigResponse(searchConfig map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{}, len(searchConfig))
	for key, value := range searchConfig {
		result[key] = value
	}
	if _, exists := result["keywords_similarity_weight"]; !exists {
		if vectorWeight, ok := floatFromSearchConfig(result["vector_similarity_weight"]); ok {
			result["keywords_similarity_weight"] = 1 - vectorWeight
		}
	}
	delete(result, "vector_similarity_weight")
	return result
}

// UpdateSearchRequest update search request
// Required fields: name, search_config
// Optional fields: description
// Immutable fields: search_id, tenant_id, created_by, update_time, id (will be removed)
type UpdateSearchRequest struct {
	Name         string                 `json:"name" binding:"required"`
	Description  *string                `json:"description,omitempty"`
	SearchConfig map[string]interface{} `json:"search_config" binding:"required"`
	Avatar       *string                `json:"avatar,omitempty"`
}

func (s *SearchService) UpdateSearch(ctx context.Context, searchID string, req *UpdateSearchRequest) (*entity.Search, error) {
	if err := checkSearchUpdatePermission(ctx, searchID); err != nil {
		return nil, err
	}

	search, err := s.searchDAO.GetByID(ctx, dao.DB, searchID)
	if err != nil {
		return nil, fmt.Errorf("cannot find search %s", searchID)
	}

	// Check for duplicate names within the Search App's tenant.
	trimmedName := strings.TrimSpace(req.Name)
	if err := common.ValidateNameRunes(trimmedName, common.NameLimit128); err != nil {
		return nil, err
	}
	available, err := common.NameAvailable(search.Name, trimmedName, func(candidate string) (bool, error) {
		existing, err := s.searchDAO.GetByNameAndTenant(ctx, dao.DB, candidate, search.TenantID)
		if err != nil {
			return false, err
		}
		return len(existing) > 0, nil
	})
	if err != nil {
		return nil, err
	}
	if !available {
		return nil, fmt.Errorf("duplicated search name")
	}
	if err := NormalizeSimilarityWeights(req.SearchConfig); err != nil {
		return nil, err
	}

	// Merge the provided search configuration into the stored configuration.
	currentConfig := search.SearchConfig
	if currentConfig == nil {
		currentConfig = make(entity.JSONMap)
	}
	mergedConfig := make(entity.JSONMap)
	// Copy current config
	for k, v := range currentConfig {
		mergedConfig[k] = v
	}
	// Merge new config
	for k, v := range req.SearchConfig {
		mergedConfig[k] = v
	}

	// Keep ownership and identity fields immutable.
	updates := map[string]interface{}{
		"name":          trimmedName,
		"search_config": mergedConfig,
	}

	if req.Description != nil {
		updates["description"] = *req.Description
	}
	if req.Avatar != nil {
		updates["avatar"] = *req.Avatar
	}

	// Persist the update and reload the resource.
	if err = s.searchDAO.UpdateByID(ctx, dao.DB, searchID, updates); err != nil {
		return nil, fmt.Errorf("failed to update search: %w", err)
	}

	updatedSearch, err := s.searchDAO.GetByID(ctx, dao.DB, searchID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch updated search: %w", err)
	}

	return updatedSearch, nil
}

// GetDetail returns Search App configuration to a caller that is executing it.
func (s *SearchService) GetDetail(ctx context.Context, searchID string) (map[string]interface{}, error) {
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindSearchApp,
		ID:   searchID,
	}, permission.OperationRun); err != nil {
		return nil, err
	}
	search, err := s.searchDAO.GetByID(ctx, dao.DB, searchID)
	if err != nil {
		return nil, err
	}

	result := map[string]interface{}{
		"id":            search.ID,
		"tenant_id":     search.TenantID,
		"name":          search.Name,
		"description":   search.Description,
		"created_by":    search.CreatedBy,
		"status":        search.Status,
		"create_time":   search.CreateTime,
		"update_time":   search.UpdateTime,
		"search_config": map[string]interface{}(search.SearchConfig),
	}
	access, err := permission.NewDatabaseChecker(dao.DB).ResolveAccess(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindSearchApp,
		ID:   search.ID,
	})
	if err != nil {
		return nil, err
	}
	result["operator_permission"] = access.PermissionMask

	if search.Avatar != nil {
		result["avatar"] = *search.Avatar
	}

	return result, nil
}

type SearchCompletionsRequest struct {
	Query    string                   `json:"query,omitempty"`
	Messages []map[string]interface{} `json:"messages,omitempty"`
	Question string                   `json:"question"`
	KBIDs    []string                 `json:"kb_ids,omitempty"`
}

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
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"ragflow/internal/agentic_rag"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/dao/transaction"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
)

var DefaultRerankModels = map[string]struct{}{
	"BAAI/bge-reranker-v2-m3":           {},
	"maidalun1020/bce-reranker-base_v1": {},
}

var ReadOnlyFields = map[string]struct{}{
	"id":          {},
	"tenant_id":   {},
	"created_by":  {},
	"create_time": {},
	"create_date": {},
	"update_time": {},
	"update_date": {},
}

type resourceScopeChecker interface {
	CheckResource(context.Context, permission.ResourceRef, permission.Operation) error
	Scope(context.Context, permission.ScopeQuery) (permission.Scope, error)
}

// ChatService chat service
type ChatService struct {
	chatDAO           *dao.ChatDAO
	kbDAO             *dao.KnowledgebaseDAO
	tenantDAO         *dao.TenantDAO
	permissionChecker *permission.Checker
	userTenantDAO     *dao.UserTenantDAO
}

// NewChatService create chat service
func NewChatService() *ChatService {
	return &ChatService{
		chatDAO:           dao.NewChatDAO(),
		kbDAO:             dao.NewKnowledgebaseDAO(),
		tenantDAO:         dao.NewTenantDAO(),
		permissionChecker: permission.NewDatabaseChecker(dao.DB),
		userTenantDAO:     dao.NewUserTenantDAO(),
	}
}

// ChatWithKBNames chat with knowledge base names
type ChatWithKBNames struct {
	*entity.Chat
	KBNames      []string `json:"kb_names"`
	DatasetIDs   []string `json:"dataset_ids"`
	Nickname     string   `json:"nickname"`
	TenantAvatar *string  `json:"tenant_avatar,omitempty"`
}

// MarshalJSON exposes the keyword weight while keeping the persisted vector
// weight internal to the service.
func (chat *ChatWithKBNames) MarshalJSON() ([]byte, error) {
	data, err := structToMap(chat.Chat)
	if err != nil {
		return nil, err
	}
	data["kb_names"] = chat.KBNames
	data["dataset_ids"] = chat.DatasetIDs
	data["nickname"] = chat.Nickname
	if chat.TenantAvatar != nil {
		data["tenant_avatar"] = *chat.TenantAvatar
	}
	data["keywords_similarity_weight"] = 1 - chat.VectorSimilarityWeight
	delete(data, "vector_similarity_weight")
	return json.Marshal(data)
}

// ListChatsResponse list chats response
type ListChatsResponse struct {
	Total int64              `json:"total"`
	Chats []*ChatWithKBNames `json:"chats"`
}

type ChatPermissionFilter struct {
	ID    string `json:"id"`
	Count int64  `json:"count"`
}

type ChatFiltersResponse struct {
	Filter struct {
		Owner      []*entity.ChatOwnerFilter `json:"owner"`
		Permission []ChatPermissionFilter    `json:"permission,omitempty"`
	} `json:"filter"`
	Total int64 `json:"total"`
}

// ListChats list chats for a user
func (s *ChatService) ListChats(ctx context.Context, status, keywords, id, name string, page, pageSize int, terms []dao.OrderTerm, ownerIDs []string, permissionFilter int32) (*ListChatsResponse, error) {
	chatScope, err := s.permissionChecker.QueryScope(ctx, permission.ScopeQuery{
		Kind:             permission.ResourceKindChat,
		Operation:        permission.OperationRead,
		PermissionFilter: permissionFilter,
	})
	if err != nil {
		return nil, err
	}
	var ownerFilter []string
	if len(ownerIDs) > 0 {
		ownerFilter = make([]string, 0, len(ownerIDs))
		seen := make(map[string]struct{}, len(ownerIDs))
		for _, ownerID := range ownerIDs {
			ownerID = strings.TrimSpace(ownerID)
			if ownerID == "" {
				continue
			}
			if _, exists := seen[ownerID]; exists {
				continue
			}
			seen[ownerID] = struct{}{}
			ownerFilter = append(ownerFilter, ownerID)
		}
		if len(ownerFilter) == 0 {
			return &ListChatsResponse{Chats: []*ChatWithKBNames{}}, nil
		}
	}
	chats, total, err := s.chatDAO.ListByQueryScope(ctx, dao.DB, chatScope, ownerFilter, page, pageSize, terms, keywords, id, name)
	if err != nil {
		return nil, err
	}

	// Enrich with knowledge base names
	chatsWithKBNames := make([]*ChatWithKBNames, 0, len(chats))
	refs := make([]permission.ResourceRef, 0, len(chats))
	for _, chat := range chats {
		refs = append(refs, permission.ResourceRef{
			Kind: permission.ResourceKindChat,
			ID:   chat.ID,
		})
	}
	accesses, err := s.permissionChecker.ResolveAccesses(ctx, refs)
	if err != nil {
		return nil, err
	}
	datasetRefs := make(entity.JSONSlice, 0)
	for _, chat := range chats {
		datasetRefs = append(datasetRefs, chat.KBIDs...)
	}
	datasetNames := s.loadDatasetNames(ctx, datasetRefs)
	for _, chat := range chats {
		ref := permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chat.ID}
		access, ok := accesses[ref]
		if !ok {
			access, err = s.permissionChecker.ResolveAccess(ctx, ref)
			if err != nil {
				return nil, err
			}
		}
		chat.Chat.OperatorPermission = access.PermissionMask
		kbNames, datasetIDs := datasetNamesAndIDs(chat.KBIDs, datasetNames)
		nickname := ""
		if chat.Nickname != nil {
			nickname = *chat.Nickname
		}
		chatsWithKBNames = append(chatsWithKBNames, &ChatWithKBNames{
			Chat:         &chat.Chat,
			KBNames:      kbNames,
			DatasetIDs:   datasetIDs,
			Nickname:     nickname,
			TenantAvatar: chat.TenantAvatar,
		})
	}

	return &ListChatsResponse{
		Total: total,
		Chats: chatsWithKBNames,
	}, nil
}

func (s *ChatService) ListChatFilters(ctx context.Context) (*ChatFiltersResponse, error) {
	cachedCtx := permission.WithRequestCache(ctx)
	checker := permission.NewDatabaseChecker(dao.DB)
	scopeQuery := permission.ScopeQuery{
		Kind:      permission.ResourceKindChat,
		Operation: permission.OperationRead,
	}
	scope, err := checker.QueryScope(cachedCtx, scopeQuery)
	if err != nil {
		return nil, err
	}
	owners, err := s.chatDAO.GetOwnerFilterByQuery(cachedCtx, scope.Apply(dao.DB.WithContext(cachedCtx).Model(&entity.Chat{})))
	if err != nil {
		return nil, err
	}
	resp := &ChatFiltersResponse{}
	resp.Filter.Owner = owners
	resp.Filter.Permission = make([]ChatPermissionFilter, 0)
	for _, owner := range owners {
		resp.Total += owner.Count
	}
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
		if err := filterScope.Apply(dao.DB.WithContext(cachedCtx).Model(&entity.Chat{})).Count(&count).Error; err != nil {
			return nil, err
		}
		if count > 0 {
			resp.Filter.Permission = append(resp.Filter.Permission, ChatPermissionFilter{ID: option.id, Count: count})
		}
	}
	return resp, nil
}

type CreateChatRequest struct {
	Name                   string
	DatasetIDs             []string               `json:"dataset_ids"`
	KBIDs                  []string               `json:"kb_ids"`
	LLMID                  *string                `json:"llm_id"`
	LLMSetting             map[string]interface{} `json:"llm_setting"`
	RerankID               *string                `json:"rerank_id"`
	PromptConfig           map[string]interface{} `json:"prompt_config"`
	Description            *string
	TopN                   *int
	RerankCandidatesCount  *int
	TopK                   *int
	SimilarityThreshold    *float64
	VectorSimilarityWeight *float64
	Icon                   *string
	TenantID               *string `json:"tenant_id"`
}

func (s *ChatService) Create(ctx context.Context, req map[string]interface{}) (map[string]interface{}, common.ErrorCode, error) {
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		code, normalized := permissionresponse.Normalize(err)
		return nil, code, normalized
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckFeature(ctx, "chat", permission.ActionWrite); err != nil {
		code, normalized := permissionresponse.Normalize(err)
		return nil, code, normalized
	}
	if _, err := s.tenantDAO.GetByID(ctx, dao.DB, tenantID); err != nil {
		return nil, common.CodeDataError, errors.New("tenant not found")
	}
	membership, err := s.userTenantDAO.FilterByUserIDAndTenantID(ctx, dao.DB, userID, tenantID)
	if err != nil {
		return nil, common.CodeForbidden, err
	}

	if tenantValue, ok := req["tenant_id"]; ok && isTruthy(tenantValue) {
		return nil, common.CodeDataError, errors.New("`tenant_id` must not be provided")
	}

	name, err := validateCreateChatName(req["name"])
	if err != nil {
		return nil, common.CodeDataError, err
	}
	req["name"] = name
	if err := NormalizeSimilarityWeights(req); err != nil {
		return nil, common.CodeDataError, err
	}
	if value, exists := req["llm_setting"]; exists && value != nil {
		setting, ok := mapFromValue(value)
		if !ok {
			return nil, common.CodeDataError, errors.New("`llm_setting` should be an object")
		}
		if err := validateChatLLMSetting(setting); err != nil {
			return nil, common.CodeDataError, err
		}
	}

	datasetIDsValue, hasDatasetIDs := req["dataset_ids"]
	if !hasDatasetIDs {
		datasetIDsValue, hasDatasetIDs = req["kb_ids"]
	}
	if hasDatasetIDs {
		kbIDs, err := s.validateCreateDatasetIDs(ctx, datasetIDsValue)
		if err != nil {
			return nil, common.CodeDataError, err
		}
		req["kb_ids"] = kbIDs
		delete(req, "dataset_ids")
	}

	if llmIDValue, ok := req["llm_id"]; ok {
		llmID := stringFromValue(llmIDValue)
		llmSetting, _ := mapFromValue(req["llm_setting"])
		tenantLLMID, err := resolveCreateLLMID(ctx, llmID, tenantID, llmSetting)
		if err != nil {
			return nil, common.CodeDataError, err
		}
		// llm_id is authoritative: persist the resolved row id / gp- reference
		// there too, keeping tenant_llm_id in sync for the dual-write window.
		req["llm_id"] = ModelWriteRef(llmID, tenantLLMID)
		if tenantLLMID != "" {
			req["tenant_llm_id"] = tenantLLMID
		}
	}

	if rerankIDValue, ok := req["rerank_id"]; ok {
		rerankID := stringFromValue(rerankIDValue)
		tenantRerankID, err := resolveCreateRerankID(ctx, rerankID, tenantID)
		if err != nil {
			return nil, common.CodeDataError, err
		}
		// rerank_id is authoritative (dual-written with tenant_rerank_id).
		req["rerank_id"] = ModelWriteRef(rerankID, tenantRerankID)
		if tenantRerankID != "" {
			req["tenant_rerank_id"] = tenantRerankID
		}
	}

	if promptConfigValue, ok := req["prompt_config"]; ok {
		promptConfig, ok := mapFromValue(promptConfigValue)
		if !ok {
			return nil, common.CodeDataError, errors.New("`prompt_config` should be an object")
		}
		if err := validatePromptConfigParameters(promptConfig); err != nil {
			return nil, common.CodeDataError, err
		}
	}

	if metaDataFilterValue, ok := req["meta_data_filter"]; ok && metaDataFilterValue != nil {
		if _, ok := mapFromValue(metaDataFilterValue); !ok {
			return nil, common.CodeDataError, errors.New("`meta_data_filter` should be an object")
		}
	}

	if _, ok := req["kb_ids"]; !ok {
		req["kb_ids"] = []string{}
	}
	if _, ok := req["llm_id"]; !ok || req["llm_id"] == nil {
		modelName, modelID := defaultModelRefs(membership, entity.ModelTypeChat)
		req["llm_id"] = modelName
		if modelID != "" {
			req["tenant_llm_id"] = modelID
		}
	}
	if stringFromValue(req["llm_id"]) != "" && !isTruthy(req["tenant_llm_id"]) {
		llmSetting, _ := mapFromValue(req["llm_setting"])
		defaultLLMID := stringFromValue(req["llm_id"])
		tenantLLMID, err := resolveCreateLLMID(ctx, defaultLLMID, tenantID, llmSetting)
		if err != nil {
			return nil, common.CodeDataError, err
		}
		// llm_id is authoritative (dual-written with tenant_llm_id).
		req["llm_id"] = ModelWriteRef(defaultLLMID, tenantLLMID)
		if tenantLLMID != "" {
			req["tenant_llm_id"] = tenantLLMID
		}
	}
	if _, ok := req["llm_setting"]; !ok || req["llm_setting"] == nil {
		req["llm_setting"] = map[string]interface{}{}
	}
	if _, ok := req["description"]; !ok {
		req["description"] = "A helpful Assistant"
	}
	if _, ok := req["top_n"]; !ok {
		req["top_n"] = 6
	}
	if _, ok := req["rerank_candidates_count"]; !ok {
		req["rerank_candidates_count"] = 64
	}
	if _, ok := req["top_k"]; !ok {
		req["top_k"] = 1024
	}
	if _, ok := req["rerank_id"]; !ok {
		req["rerank_id"] = ""
		req["tenant_rerank_id"] = nil
	}
	if _, ok := req["similarity_threshold"]; !ok {
		req["similarity_threshold"] = 0.1
	}
	if _, ok := req["vector_similarity_weight"]; !ok {
		req["vector_similarity_weight"] = 0.3
	}
	if _, ok := req["do_refer"]; !ok {
		req["do_refer"] = "1"
	}
	if _, ok := req["icon"]; !ok {
		req["icon"] = ""
	}
	if _, ok := req["meta_data_filter"]; !ok || req["meta_data_filter"] == nil {
		req["meta_data_filter"] = map[string]interface{}{}
	}

	applyCreatePromptDefaults(req)
	filterCreateChatPersistedFields(req)

	name, err = common.UniqueName(name, common.NameLimit255, func(candidate string) (bool, error) {
		return s.chatDAO.ExistsByNameTenantStatus(ctx, dao.DB, candidate, tenantID, string(entity.StatusValid))
	})
	if err != nil {
		return nil, common.CodeServerError, err
	}
	req["name"] = name

	chat := buildCreateChatEntity(req, tenantID)
	chat.UserID = userID
	if err = dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.chatDAO.Create(ctx, tx, chat); err != nil {
			return err
		}
		return permission.NewDatabaseChecker(tx).GrantResourceOwner(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chat.ID})
	}); err != nil {
		return nil, common.CodeDataError, fmt.Errorf("failed to create chat: %w", err)
	}

	chat, err = s.chatDAO.GetByID(ctx, dao.DB, chat.ID)
	if err != nil {
		return nil, common.CodeDataError, fmt.Errorf("failed to retrieve created chat: %w", err)
	}

	response, err := s.buildCreateChatResponse(ctx, chat)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	return response, common.CodeSuccess, nil
}

func validateCreateChatName(value interface{}) (string, error) {
	if value == nil {
		return "", errors.New("`name` is required")
	}
	name, ok := value.(string)
	if !ok {
		return "", errors.New("chat name must be a string")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("`name` is required")
	}
	if err := common.ValidateNameRunes(name, common.NameLimit255); err != nil {
		return "", err
	}
	return name, nil
}

func (s *ChatService) validateCreateDatasetIDs(ctx context.Context, value interface{}) ([]string, error) {
	if value == nil {
		return []string{}, nil
	}
	values, ok := listFromValue(value)
	if !ok {
		return nil, errors.New("`dataset_ids` should be a list")
	}

	normalizedIDs := make([]string, 0, len(values))
	for _, item := range values {
		if !isTruthy(item) {
			continue
		}
		normalizedIDs = append(normalizedIDs, stringFromValue(item))
	}

	checker := permission.NewDatabaseChecker(dao.DB)
	loaded, allowed, err := filterAndLoadKBs(ctx, dao.DB, checker, s.kbDAO, normalizedIDs, permission.OperationUse)
	if err != nil {
		_, permissionErr := permissionresponse.Normalize(err)
		return nil, permissionErr
	}
	kbs := make([]*entity.Knowledgebase, 0, len(loaded))
	for i, kb := range loaded {
		ref := permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: normalizedIDs[i]}
		if !allowed[ref] {
			if err := checker.CheckResource(ctx, ref, permission.OperationUse); err != nil {
				_, permissionErr := permissionresponse.Normalize(err)
				return nil, permissionErr
			}
		}
		if kb == nil {
			return nil, fmt.Errorf("you don't own the dataset %s", normalizedIDs[i])
		}
		if kb.ChunkNum == 0 {
			return nil, fmt.Errorf("the dataset %s doesn't own parsed file", normalizedIDs[i])
		}
		kbs = append(kbs, kb)
	}

	if err := ValidateDatasetEmbeddingModels(ctx, dao.DB, kbs); err != nil {
		return nil, err
	}
	return normalizedIDs, nil
}

func validateChatDatasetAccess(ctx context.Context, kbIDs entity.JSONSlice) error {
	for _, rawID := range kbIDs {
		datasetID, ok := rawID.(string)
		if !ok || strings.TrimSpace(datasetID) == "" {
			continue
		}
		if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationUse); err != nil {
			_, permissionErr := permissionresponse.Normalize(err)
			return permissionErr
		}
	}
	return nil
}

func resolveChatModelTypeFromSetting(llmSetting map[string]interface{}) entity.ModelType {
	if llmSetting == nil {
		return entity.ModelTypeChat
	}
	for _, key := range []string{"product_model_type", "product_type"} {
		if raw, ok := llmSetting[key]; ok {
			mt := entity.ModelTypeFromString(strings.ToLower(strings.TrimSpace(fmt.Sprint(raw))))
			if mt.Has(entity.ModelTypeImage2Text) {
				return entity.ModelTypeImage2Text
			}
			if mt.Has(entity.ModelTypeChat) {
				return entity.ModelTypeChat
			}
		}
	}
	if raw, ok := llmSetting["model_type"]; ok {
		var names []string
		switch typed := raw.(type) {
		case string:
			names = append(names, typed)
		case []interface{}:
			for _, item := range typed {
				names = append(names, fmt.Sprint(item))
			}
		case []string:
			names = append(names, typed...)
		}
		hasChat := false
		hasVision := false
		for _, name := range names {
			for _, part := range strings.Split(name, ",") {
				mt := entity.ModelTypeFromString(strings.ToLower(strings.TrimSpace(part)))
				if mt.Has(entity.ModelTypeChat) {
					hasChat = true
				}
				if mt.Has(entity.ModelTypeImage2Text) {
					hasVision = true
				}
			}
		}
		if hasChat {
			return entity.ModelTypeChat
		}
		if hasVision {
			return entity.ModelTypeImage2Text
		}
	}
	return entity.ModelTypeChat
}

func resolveCreateLLMID(ctx context.Context, llmID, tenantID string, llmSetting map[string]interface{}) (string, error) {
	if llmID == "" {
		return "", nil
	}
	modelType := resolveChatModelTypeFromSetting(llmSetting)
	modelFactory := NewModelFactory()
	target, err := modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), modelType, llmID)
	if err != nil && modelType != entity.ModelTypeChat {
		target, err = modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeChat, llmID)
		if err == nil && llmSetting != nil {
			llmSetting["product_model_type"] = "chat"
			llmSetting["model_type"] = "chat"
		}
	}
	if err != nil {
		return "", fmt.Errorf("`llm_id` %s doesn't exist", llmID)
	}
	return target.ID, nil
}

func resolveCreateRerankID(ctx context.Context, rerankID, tenantID string) (string, error) {
	if rerankID == "" {
		return "", nil
	}
	llmName := strings.Split(rerankID, "@")[0]
	if _, ok := DefaultRerankModels[llmName]; ok {
		return "", nil
	}
	modelFactory := NewModelFactory()
	target, err := modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeRerank, rerankID)
	if err != nil {
		return "", fmt.Errorf("`rerank_id` %s doesn't exist", rerankID)
	}
	return target.ID, nil
}

func applyCreatePromptDefaults(req map[string]interface{}) {
	promptConfig, _ := mapFromValue(req["prompt_config"])
	if promptConfig == nil {
		promptConfig = map[string]interface{}{}
	}
	kbIDs, _ := listFromValue(req["kb_ids"])
	if system, ok := promptConfig["system"]; !ok || !isTruthy(system) {
		if len(kbIDs) > 0 {
			promptConfig["system"] = pyDefaultSystemPrompt
		} else {
			// No dataset bound: do not seed the dataset-oriented default system prompt. Its
			// hard-coded "not found in the dataset" sentence would otherwise be sent verbatim
			// to the model on the no-dataset chat path.
			promptConfig["system"] = ""
		}
	}
	if _, ok := promptConfig["prologue"]; !ok {
		promptConfig["prologue"] = pyDefaultPrologue
	}
	if _, ok := promptConfig["parameters"]; !ok {
		promptConfig["parameters"] = []interface{}{map[string]interface{}{"key": "knowledge", "optional": false}}
	}
	if _, ok := promptConfig["empty_response"]; !ok {
		promptConfig["empty_response"] = pyDefaultEmptyResponse
	}
	if _, ok := promptConfig["quote"]; !ok {
		promptConfig["quote"] = true
	}
	if _, ok := promptConfig["tts"]; !ok {
		promptConfig["tts"] = false
	}
	if _, ok := promptConfig["refine_multiturn"]; !ok {
		promptConfig["refine_multiturn"] = true
	}

	system, _ := promptConfig["system"].(string)
	if len(kbIDs) > 0 && !isTruthy(promptConfig["parameters"]) && strings.Contains(system, "{knowledge}") {
		promptConfig["parameters"] = []interface{}{map[string]interface{}{"key": "knowledge", "optional": false}}
	}
	req["prompt_config"] = promptConfig
}

func filterCreateChatPersistedFields(req map[string]interface{}) {
	persisted := map[string]struct{}{
		"name": {}, "description": {}, "icon": {}, "language": {}, "llm_id": {}, "tenant_llm_id": {},
		"llm_setting": {}, "prompt_type": {}, "prompt_config": {}, "meta_data_filter": {},
		"similarity_threshold": {}, "vector_similarity_weight": {}, "top_n": {}, "rerank_candidates_count": {}, "top_k": {},
		"do_refer": {}, "rerank_id": {}, "tenant_rerank_id": {}, "kb_ids": {}, "status": {},
	}
	for key := range req {
		if _, ok := persisted[key]; !ok {
			delete(req, key)
		}
	}
	for key := range ReadOnlyFields {
		delete(req, key)
	}
}

func buildCreateChatEntity(req map[string]interface{}, tenantID string) *entity.Chat {
	name := stringFromValue(req["name"])
	description := stringFromValue(req["description"])
	icon := stringFromValue(req["icon"])
	llmID := stringFromValue(req["llm_id"])
	rerankID := stringFromValue(req["rerank_id"])
	tenantLLMID := stringFromValue(req["tenant_llm_id"])
	tenantRerankID := stringFromValue(req["tenant_rerank_id"])
	llmSetting, _ := mapFromValue(req["llm_setting"])
	promptConfig, _ := mapFromValue(req["prompt_config"])
	kbIDs, _ := stringListFromValue(req["kb_ids"])
	kbIDsJSON := make(entity.JSONSlice, 0, len(kbIDs))
	for _, id := range kbIDs {
		kbIDsJSON = append(kbIDsJSON, id)
	}
	status, hasStatus := req["status"]
	statusValue := string(entity.StatusValid)
	if hasStatus {
		statusValue = stringFromValue(status)
	}

	chat := &entity.Chat{
		ID:                     common.GenerateUUID(),
		TenantID:               tenantID,
		Name:                   &name,
		Description:            &description,
		Icon:                   &icon,
		LLMID:                  llmID,
		TenantLLMID:            stringPtrIfNotEmpty(tenantLLMID),
		LLMSetting:             entity.JSONMap(llmSetting),
		PromptType:             stringFromValue(req["prompt_type"]),
		PromptConfig:           entity.JSONMap(promptConfig),
		SimilarityThreshold:    floatFromValue(req["similarity_threshold"]),
		VectorSimilarityWeight: floatFromValue(req["vector_similarity_weight"]),
		TopN:                   int64FromValue(req["top_n"]),
		RerankCandidatesCount:  int64FromValue(req["rerank_candidates_count"]),
		TopK:                   int64FromValue(req["top_k"]),
		DoRefer:                stringFromValue(req["do_refer"]),
		RerankID:               rerankID,
		TenantRerankID:         stringPtrIfNotEmpty(tenantRerankID),
		KBIDs:                  kbIDsJSON,
		Status:                 &statusValue,
	}
	if chat.PromptType == "" {
		chat.PromptType = "simple"
	}
	if chat.DoRefer == "" {
		chat.DoRefer = "1"
	}
	if language := stringFromValue(req["language"]); language != "" {
		chat.Language = &language
	}
	if metaDataFilter, ok := mapFromValue(req["meta_data_filter"]); ok {
		metaDataFilterJSON := entity.JSONMap(metaDataFilter)
		chat.MetaDataFilter = &metaDataFilterJSON
	} else {
		metaDataFilterJSON := entity.JSONMap{}
		chat.MetaDataFilter = &metaDataFilterJSON
	}
	return chat
}

func stringPtrIfNotEmpty(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (s *ChatService) buildCreateChatResponse(ctx context.Context, chat *entity.Chat) (map[string]interface{}, error) {
	data, err := structToMap(chat)
	if err != nil {
		return nil, err
	}
	kbNames, datasetIDs := s.getDatasetNamesAndIDs(ctx, chat.KBIDs)
	data["dataset_ids"] = datasetIDs
	delete(data, "kb_ids")
	data["kb_names"] = kbNames
	data["meta_data_filter"] = normalizeMetaDataFilter(chat.MetaDataFilter)
	data["keywords_similarity_weight"] = 1 - chat.VectorSimilarityWeight
	delete(data, "vector_similarity_weight")
	return data, nil
}

func structToMap(value interface{}) (map[string]interface{}, error) {
	bytes, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	result := map[string]interface{}{}
	if err = json.Unmarshal(bytes, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func stringFromValue(value interface{}) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	default:
		return fmt.Sprint(typed)
	}
}

func mapFromValue(value interface{}) (map[string]interface{}, bool) {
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

func normalizeMetaDataFilter(value *entity.JSONMap) entity.JSONMap {
	if value == nil || *value == nil {
		return entity.JSONMap{}
	}
	return *value
}

func listFromValue(value interface{}) ([]interface{}, bool) {
	switch typed := value.(type) {
	case nil:
		return nil, false
	case []interface{}:
		return typed, true
	case []string:
		result := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			result = append(result, item)
		}
		return result, true
	case entity.JSONSlice:
		return typed, true
	default:
		return nil, false
	}
}

func stringListFromValue(value interface{}) ([]string, bool) {
	values, ok := listFromValue(value)
	if !ok {
		return nil, false
	}
	result := make([]string, 0, len(values))
	for _, item := range values {
		if !isTruthy(item) {
			continue
		}
		result = append(result, stringFromValue(item))
	}
	return result, true
}

func int64FromValue(value interface{}) int64 {
	switch typed := value.(type) {
	case int:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	case json.Number:
		n, err := typed.Int64()
		if err == nil {
			return n
		}
		f, _ := typed.Float64()
		return int64(f)
	default:
		return 0
	}
}

func floatFromValue(value interface{}) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	case json.Number:
		n, _ := typed.Float64()
		return n
	default:
		return 0
	}
}

func isTruthy(value interface{}) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	case json.Number:
		n, err := typed.Float64()
		return err != nil || n != 0
	case []interface{}:
		return len(typed) > 0
	case []string:
		return len(typed) > 0
	case map[string]interface{}:
		return len(typed) > 0
	default:
		return true
	}
}

// getDatasetNamesAndIDs gets knowledge base names by IDs
func (s *ChatService) getDatasetNamesAndIDs(ctx context.Context, kbIDs entity.JSONSlice) ([]string, []string) {
	return datasetNamesAndIDs(kbIDs, s.loadDatasetNames(ctx, kbIDs))
}

func (s *ChatService) loadDatasetNames(ctx context.Context, kbIDs entity.JSONSlice) map[string]string {
	ids := make([]string, 0, len(kbIDs))
	for _, raw := range kbIDs {
		if id, ok := raw.(string); ok {
			ids = append(ids, id)
		}
	}
	names := make(map[string]string)
	for batch := range slices.Chunk(common.Deduplicate(ids), 500) {
		datasets, err := s.kbDAO.GetByIDs(ctx, dao.DB, batch)
		if err != nil {
			continue
		}
		for _, dataset := range datasets {
			names[dataset.ID] = dataset.Name
		}
	}
	return names
}

func datasetNamesAndIDs(kbIDs entity.JSONSlice, datasetNames map[string]string) ([]string, []string) {
	names := make([]string, 0, len(kbIDs))
	ids := make([]string, 0, len(kbIDs))
	for _, raw := range kbIDs {
		if id, ok := raw.(string); ok {
			if name, exists := datasetNames[id]; exists {
				names = append(names, name)
				ids = append(ids, id)
			}
		}
	}
	return names, ids
}

const (
	pyDefaultSystemPrompt = "You are an intelligent assistant. Please summarize the content of the dataset to answer the question. " +
		"Please list the data in the dataset and answer in detail. " +
		"When all dataset content is irrelevant to the question, your answer must include the sentence " +
		`"The answer you are looking for is not found in the dataset!" ` +
		"Answers need to consider chat history.\n" +
		"      Here is the knowledge base:\n" +
		"      {knowledge}\n" +
		"      The above is the knowledge base."

	pyDefaultPrologue      = "Hi! I'm your assistant. What can I do for you?"
	pyDefaultEmptyResponse = "Sorry! No relevant content was found in the knowledge base!"
)

func (s *ChatService) getChatForOperation(ctx context.Context, chatID string, operation permission.Operation) (*entity.Chat, error) {
	var err error
	switch operation {
	case permission.OperationUpdate:
		chat, getErr := s.chatDAO.GetByIDAndStatus(ctx, dao.DB, chatID, string(entity.StatusValid))
		if dao.IsNotFoundErr(getErr) {
			return nil, permission.ErrResourceNotFound
		}
		if getErr != nil {
			return nil, getErr
		}
		if err = authorizeChatManagement(ctx, chatID, chat.TenantID, s.permissionChecker); err != nil {
			return nil, err
		}
		return chat, nil
	case permission.OperationDelete:
		err = s.permissionChecker.CheckFeature(ctx, "chat", permission.ActionWrite)
		if err == nil {
			err = authorizeChatOwner(ctx, chatID, s.permissionChecker)
		}
	default:
		err = s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, operation)
	}
	if err != nil {
		return nil, err
	}
	chat, err := s.chatDAO.GetByIDAndStatus(ctx, dao.DB, chatID, string(entity.StatusValid))
	if dao.IsNotFoundErr(err) {
		return nil, permission.ErrResourceNotFound
	}
	return chat, err
}

var chatPersistedFields = map[string]struct{}{
	"name":                     {},
	"description":              {},
	"icon":                     {},
	"language":                 {},
	"llm_id":                   {},
	"tenant_llm_id":            {},
	"llm_setting":              {},
	"prompt_type":              {},
	"prompt_config":            {},
	"meta_data_filter":         {},
	"similarity_threshold":     {},
	"vector_similarity_weight": {},
	"top_n":                    {},
	"rerank_candidates_count":  {},
	"top_k":                    {},
	"do_refer":                 {},
	"rerank_id":                {},
	"tenant_rerank_id":         {},
	// The per-chat decision model override. Both the value the caller chose and
	// the row id it resolved to are persisted; only the first is read back.
	"decision_id":        {},
	"tenant_decision_id": {},
	"kb_ids":             {},
	"status":             {},
}

var chatReadonlyFields = map[string]struct{}{
	"id":          {},
	"tenant_id":   {},
	"created_by":  {},
	"create_time": {},
	"create_date": {},
	"update_time": {},
	"update_date": {},
}

// chatLLMSettingServerKeys are llm_setting keys owned by the server/agent layer rather than
// by the client form. A full (non-PATCH) update that does not mention them must NOT drop
// them: the web form never round-trips them, so one PUT would silently erase e.g. the
// provider failover roster configured out-of-band, and mode 8 would lose its instance
// failover. A client can still clear one by sending it explicitly (including null).
var chatLLMSettingServerKeys = []string{"failover_llm_ids"}

var defaultRerankModels = map[string]struct{}{
	"BAAI/bge-reranker-v2-m3":           {},
	"maidalun1020/bce-reranker-base_v1": {},
}

// UpdateChat mirrors PUT /api/v1/chats/<chat_id> in the Python REST API.
func (s *ChatService) UpdateChat(ctx context.Context, chatID string, req map[string]interface{}) (map[string]interface{}, error) {
	return s.updateChatREST(ctx, chatID, req, false)
}

// PatchChat mirrors PATCH /api/v1/chats/<chat_id> in the Python REST API.
func (s *ChatService) PatchChat(ctx context.Context, chatID string, req map[string]interface{}) (map[string]interface{}, error) {
	return s.updateChatREST(ctx, chatID, req, true)
}

func (s *ChatService) updateChatREST(ctx context.Context, chatID string, req map[string]interface{}, patch bool) (map[string]interface{}, error) {
	currentChat, err := s.getChatForOperation(ctx, chatID, permission.OperationUpdate)
	if err != nil {
		return nil, err
	}
	modelTenantID := strings.TrimSpace(permission.TenantIDFromContext(ctx))
	if modelTenantID == "" {
		modelTenantID = currentChat.TenantID
	}

	if !patch && isTruthy(req["tenant_id"]) {
		return nil, errors.New("`tenant_id` must not be provided")
	}
	if err := NormalizeSimilarityWeights(req); err != nil {
		return nil, err
	}

	if value, ok := req["name"]; ok {
		name, shouldSet, err := validateRESTChatName(value, !patch)
		if err != nil {
			return nil, err
		}
		if shouldSet {
			req["name"] = name
		} else {
			delete(req, "name")
		}
	}

	value, hasDatasetIDs := req["dataset_ids"]
	if !hasDatasetIDs {
		value, hasDatasetIDs = req["kb_ids"]
	}
	if hasDatasetIDs {
		kbIDs, err := s.validateRESTDatasetIDs(ctx, value)
		if err != nil {
			return nil, err
		}
		req["kb_ids"] = kbIDs
		delete(req, "dataset_ids")
	}

	var llmSetting map[string]interface{}
	llmSettingProvided := false
	if value, ok := req["llm_setting"]; ok {
		llmSettingProvided = true
		setting, ok := mapFromValue(value)
		if !ok {
			return nil, errors.New("`llm_setting` should be an object")
		}
		if err := validateChatLLMSetting(setting); err != nil {
			return nil, err
		}
		llmSetting = setting
	}

	if value, ok := req["llm_id"]; ok {
		llmID := fmt.Sprint(value)
		tenantLLMID, err := s.resolveRESTLLMID(ctx, llmID, modelTenantID, llmSetting)
		if err != nil {
			return nil, err
		}
		// llm_id is authoritative (dual-written with tenant_llm_id).
		req["llm_id"] = ModelWriteRef(llmID, tenantLLMID)
		if tenantLLMID != "" {
			req["tenant_llm_id"] = tenantLLMID
		}
	}

	if value, ok := req["decision_id"]; ok {
		decisionID := stringFromValue(value)
		if decisionID == "" {
			// Clearing the override is meaningful: it falls back to the tenant
			// default rather than disabling the gate for this chat.
			req["decision_id"] = ""
			req["tenant_decision_id"] = nil
		} else if _, isGroup := common.ParseGroupModelRef(decisionID); isGroup {
			// Keep a gp- group reference intact and authoritative in both
			// columns: the runtime expands it to the group's current active
			// decision member and fails over across members.
			req["decision_id"] = decisionID
			req["tenant_decision_id"] = decisionID
		} else {
			modelFactory := NewModelFactory()
			target, err := modelFactory.ResolveInfo(permission.WithTenantID(ctx, modelTenantID), entity.ModelTypeDecision, decisionID)
			if err != nil {
				return nil, fmt.Errorf("`decision_id` %s doesn't exist", decisionID)
			}
			req["decision_id"] = ModelWriteRef(decisionID, target.ID)
			req["tenant_decision_id"] = target.ID
		}
	}

	if value, ok := req["rerank_id"]; ok {
		rerankID := fmt.Sprint(value)
		tenantRerankID, err := s.resolveRESTRerankID(ctx, rerankID, modelTenantID)
		if err != nil {
			return nil, err
		}
		// rerank_id is authoritative (dual-written with tenant_rerank_id).
		req["rerank_id"] = ModelWriteRef(rerankID, tenantRerankID)
		if tenantRerankID == "" {
			req["tenant_rerank_id"] = nil
		} else {
			req["tenant_rerank_id"] = tenantRerankID
		}
	}

	if value, ok := req["prompt_config"]; ok {
		promptConfig, ok := mapFromValue(value)
		if !ok {
			return nil, errors.New("`prompt_config` should be an object")
		}
		if err := validatePromptConfigParameters(promptConfig); err != nil {
			return nil, err
		}
		if patch {
			req["prompt_config"] = mergeJSONMap(currentChat.PromptConfig, promptConfig)
		} else {
			req["prompt_config"] = entity.JSONMap(promptConfig)
		}
	}

	if llmSettingProvided {
		if patch {
			req["llm_setting"] = mergeJSONMap(currentChat.LLMSetting, llmSetting)
		} else {
			req["llm_setting"] = preserveServerLLMSetting(currentChat.LLMSetting, llmSetting)
		}
	}

	if value, ok := req["meta_data_filter"]; ok {
		if value == nil {
			req["meta_data_filter"] = entity.JSONMap{}
		} else {
			metaDataFilter, ok := mapFromValue(value)
			if !ok {
				return nil, errors.New("`meta_data_filter` should be an object")
			}
			req["meta_data_filter"] = entity.JSONMap(metaDataFilter)
		}
	} else if currentChat.MetaDataFilter == nil || *currentChat.MetaDataFilter == nil {
		req["meta_data_filter"] = entity.JSONMap{}
	}

	updates := filterRESTChatUpdates(req)
	if value, ok := updates["name"]; ok {
		name := value.(string)
		currentName := ""
		if currentChat.Name != nil {
			currentName = *currentChat.Name
		}
		available, err := common.NameAvailable(currentName, name, func(candidate string) (bool, error) {
			return s.chatDAO.ExistsByNameTenantStatus(ctx, dao.DB, candidate, currentChat.TenantID, string(entity.StatusValid))
		})
		if err != nil {
			return nil, err
		}
		if !available {
			return nil, errors.New("duplicated chat name")
		}
	}

	if len(updates) > 0 {
		if err = s.chatDAO.UpdateByID(ctx, dao.DB, chatID, updates); err != nil {
			return nil, fmt.Errorf("failed to update chat: %w", err)
		}
	}

	updatedChat, err := s.chatDAO.GetByID(ctx, dao.DB, chatID)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve updated chat: %w", err)
	}
	return s.buildRESTChatResponse(ctx, updatedChat), nil
}

func validatePromptConfigParameters(promptConfig map[string]interface{}) error {
	for _, field := range []string{"empty_response", "prologue", "system"} {
		if value, exists := promptConfig[field]; exists {
			if _, ok := value.(string); !ok {
				return fmt.Errorf("`prompt_config.%s` should be a string", field)
			}
		}
	}
	if value, exists := promptConfig["quote"]; exists {
		if _, ok := value.(bool); !ok {
			return errors.New("`prompt_config.quote` should be a boolean")
		}
	}
	if value, exists := promptConfig["parameters"]; exists {
		switch value.(type) {
		case []interface{}, []map[string]interface{}:
		default:
			return errors.New("`prompt_config.parameters` should be a list")
		}
	}
	if _, err := agentic_rag.ParseOverride(promptConfig["agentic_rag"]); err != nil {
		return err
	}
	parameters, ok := promptConfig["parameters"].([]interface{})
	if !ok {
		return nil
	}

	seen := make(map[string]struct{}, len(parameters))
	for _, value := range parameters {
		parameter, ok := mapFromValue(value)
		if !ok {
			continue
		}
		key, ok := parameter["key"].(string)
		if !ok {
			continue
		}
		if _, exists := seen[key]; exists {
			return fmt.Errorf("`parameters` contains duplicate key: %s", key)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateChatLLMSetting(setting map[string]interface{}) error {
	for _, field := range []string{"temperature", "top_p", "presence_penalty", "frequency_penalty", "max_tokens"} {
		value, exists := setting[field]
		if !exists {
			continue
		}
		var number float64
		switch typed := value.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		case float32:
			number = float64(typed)
		case float64:
			number = typed
		case json.Number:
			var err error
			number, err = typed.Float64()
			if err != nil {
				return fmt.Errorf("`llm_setting.%s` should be a finite number", field)
			}
		default:
			return fmt.Errorf("`llm_setting.%s` should be a number", field)
		}
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return fmt.Errorf("`llm_setting.%s` should be a finite number", field)
		}
	}
	return nil
}

func validateRESTChatName(value interface{}, required bool) (string, bool, error) {
	if value == nil {
		if required {
			return "", false, errors.New("`name` is required")
		}
		return "", false, nil
	}
	name, ok := value.(string)
	if !ok {
		return "", false, errors.New("chat name must be a string")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		if required {
			return "", false, errors.New("`name` is required")
		}
		return "", false, errors.New("`name` cannot be empty")
	}
	if err := common.ValidateNameRunes(name, common.NameLimit255); err != nil {
		return "", false, err
	}
	return name, true, nil
}

func (s *ChatService) validateRESTDatasetIDs(ctx context.Context, value interface{}) (entity.JSONSlice, error) {
	if value == nil {
		return entity.JSONSlice{}, nil
	}
	items, ok := listFromValue(value)
	if !ok {
		return nil, errors.New("`dataset_ids` should be a list")
	}

	datasetIDs := make([]string, 0, len(items))
	kbIDs := make(entity.JSONSlice, 0, len(items))
	for _, item := range items {
		if !isTruthy(item) {
			continue
		}
		datasetID := fmt.Sprint(item)
		datasetIDs = append(datasetIDs, datasetID)
		kbIDs = append(kbIDs, datasetID)
	}

	checker := permission.NewDatabaseChecker(dao.DB)
	loaded, allowed, err := filterAndLoadKBs(ctx, dao.DB, checker, s.kbDAO, datasetIDs, permission.OperationUse)
	if err != nil {
		_, permissionErr := permissionresponse.Normalize(err)
		return nil, permissionErr
	}
	kbs := make([]*entity.Knowledgebase, 0, len(loaded))
	for i, kb := range loaded {
		ref := permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetIDs[i]}
		if !allowed[ref] {
			if err := checker.CheckResource(ctx, ref, permission.OperationUse); err != nil {
				_, permissionErr := permissionresponse.Normalize(err)
				return nil, permissionErr
			}
		}
		if kb == nil {
			return nil, fmt.Errorf("you don't own the dataset %s", kbIDs[i])
		}
		if kb.ChunkNum == 0 {
			return nil, fmt.Errorf("the dataset %s doesn't own parsed file", kbIDs[i])
		}
		kbs = append(kbs, kb)
	}

	embeddingModelIDs := make([]string, 0, len(kbs))
	seenEmbedIDs := make(map[string]struct{})
	embdNames := transaction.NewEmbeddingBaseNameResolver(s.kbDAO.EmbeddingBaseName)
	for _, kb := range kbs {
		embeddingModelIDs = append(embeddingModelIDs, kb.EmbdID)
		seenEmbedIDs[embdNames.Resolve(ctx, dao.DB, kb)] = struct{}{}
	}
	if len(seenEmbedIDs) > 1 {
		return nil, fmt.Errorf("datasets use different embedding models: %v", embeddingModelIDs)
	}
	return kbIDs, nil
}

func (s *ChatService) resolveRESTLLMID(ctx context.Context, llmID, tenantID string, llmSetting map[string]interface{}) (string, error) {
	if llmID == "" {
		return "", nil
	}
	modelType := resolveChatModelTypeFromSetting(llmSetting)
	modelFactory := NewModelFactory()
	target, err := modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), modelType, llmID)
	if err != nil && modelType != entity.ModelTypeChat {
		target, err = modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeChat, llmID)
		if err == nil && llmSetting != nil {
			llmSetting["product_model_type"] = "chat"
			llmSetting["model_type"] = "chat"
		}
	}
	if err != nil {
		return "", fmt.Errorf("`llm_id` %s doesn't exist", llmID)
	}
	return target.ID, nil
}

func (s *ChatService) resolveRESTRerankID(ctx context.Context, rerankID, tenantID string) (string, error) {
	if rerankID == "" {
		return "", nil
	}
	baseName := common.BaseModelName(rerankID)
	if _, ok := defaultRerankModels[baseName]; ok {
		return "", nil
	}
	modelFactory := NewModelFactory()
	target, err := modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeRerank, rerankID)
	if err != nil {
		return "", fmt.Errorf("`rerank_id` %s doesn't exist", rerankID)
	}
	return target.ID, nil
}

func filterRESTChatUpdates(req map[string]interface{}) map[string]interface{} {
	updates := make(map[string]interface{})
	for field, value := range req {
		if _, ok := chatPersistedFields[field]; !ok {
			continue
		}
		if _, ok := chatReadonlyFields[field]; ok {
			continue
		}
		updates[field] = value
	}
	return updates
}

func mergeJSONMap(base entity.JSONMap, patch map[string]interface{}) entity.JSONMap {
	merged := entity.JSONMap{}
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range patch {
		// Agentic RAG overrides replace the whole override so omitted keys inherit defaults.
		if object, ok := mapFromValue(value); ok && key != "agentic_rag" {
			if previous, ok := mapFromValue(merged[key]); ok {
				value = mergeJSONMap(entity.JSONMap(previous), object)
			}
		}
		merged[key] = value
	}
	return merged
}

// preserveServerLLMSetting is the llm_setting a full (non-PATCH) update should store: the
// client's map, plus every server-managed key (chatLLMSettingServerKeys) the client did NOT
// speak about. A key the client sends is taken verbatim -- including null, which clears it.
func preserveServerLLMSetting(current entity.JSONMap, incoming map[string]interface{}) entity.JSONMap {
	merged := entity.JSONMap{}
	for _, key := range chatLLMSettingServerKeys {
		if _, provided := incoming[key]; provided {
			continue
		}
		if value, ok := current[key]; ok {
			merged[key] = value
		}
	}
	for key, value := range incoming {
		merged[key] = value
	}
	return merged
}

func (s *ChatService) buildRESTChatResponse(ctx context.Context, chat *entity.Chat) map[string]interface{} {
	kbNames, datasetIDs := s.getDatasetNamesAndIDs(ctx, chat.KBIDs)
	return map[string]interface{}{
		"id":                         chat.ID,
		"tenant_id":                  chat.TenantID,
		"name":                       chat.Name,
		"description":                chat.Description,
		"icon":                       chat.Icon,
		"language":                   chat.Language,
		"llm_id":                     chat.LLMID,
		"tenant_llm_id":              chat.TenantLLMID,
		"llm_setting":                chat.LLMSetting,
		"prompt_type":                chat.PromptType,
		"prompt_config":              chat.PromptConfig,
		"meta_data_filter":           normalizeMetaDataFilter(chat.MetaDataFilter),
		"similarity_threshold":       chat.SimilarityThreshold,
		"top_n":                      chat.TopN,
		"keywords_similarity_weight": 1 - chat.VectorSimilarityWeight,
		"rerank_candidates_count":    chat.RerankCandidatesCount,
		"top_k":                      chat.TopK,
		"do_refer":                   chat.DoRefer,
		"rerank_id":                  chat.RerankID,
		"tenant_rerank_id":           chat.TenantRerankID,
		"decision_id":                chat.DecisionID,
		"tenant_decision_id":         chat.TenantDecisionID,
		"dataset_ids":                datasetIDs,
		"kb_names":                   kbNames,
		"status":                     chat.Status,
		"create_time":                chat.CreateTime,
		"create_date":                chat.CreateDate,
		"update_time":                chat.UpdateTime,
		"update_date":                chat.UpdateDate,
	}
}

// DeleteChat soft deletes a single chat owned by the current user.
func (s *ChatService) DeleteChat(ctx context.Context, chatID string) error {
	if _, err := s.getChatForOperation(ctx, chatID, permission.OperationDelete); err != nil {
		return err
	}
	if err := s.deleteChat(ctx, chatID); err != nil {
		return fmt.Errorf("failed to delete chat %s: %w", chatID, err)
	}

	return nil
}

func (s *ChatService) deleteChat(ctx context.Context, chatID string) error {
	return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The resource update locks before state cleanup, serializing first settings writes.
		if err := s.chatDAO.UpdateByID(ctx, tx, chatID, map[string]interface{}{
			"status": string(entity.StatusInvalid),
		}); err != nil {
			return err
		}
		return permission.DeleteBotExecutionAccess(ctx, tx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID})
	})
}

// BulkDeleteChatsRequest matches DELETE /api/v1/chats request semantics.
type BulkDeleteChatsRequest struct {
	IDs       []string `json:"ids,omitempty"`
	DeleteAll bool     `json:"delete_all,omitempty"`
	ChatID    string   `json:"chat_id,omitempty"`
}

// checkDuplicateChatIDs
func checkDuplicateChatIDs(ids []string) ([]string, []string) {
	idCount := make(map[string]int, len(ids))
	uniqueIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		idCount[id]++
		if idCount[id] == 1 {
			uniqueIDs = append(uniqueIDs, id)
		}
	}

	duplicateMessages := make([]string, 0)
	for id, count := range idCount {
		if count > 1 {
			duplicateMessages = append(duplicateMessages, fmt.Sprintf("Duplicate chat ids: %s", id))
		}
	}
	return uniqueIDs, duplicateMessages
}

// BulkDeleteChats soft deletes chats owned by the current user with partial success semantics.
func (s *ChatService) BulkDeleteChats(ctx context.Context, req *BulkDeleteChatsRequest) (map[string]interface{}, error) {
	ids := req.IDs
	if len(ids) == 0 && req.DeleteAll {
		chatIDs, err := chatIDsForBulkDelete(ctx, s.permissionChecker)
		if err != nil {
			return nil, err
		}
		ids = append(ids, chatIDs...)
		if len(ids) == 0 {
			return map[string]interface{}{}, nil
		}
	}

	uniqueIDs, duplicateMessages := checkDuplicateChatIDs(ids)
	errorsList := make([]string, 0, len(duplicateMessages))
	errorsList = append(errorsList, duplicateMessages...)
	successCount := 0

	for _, chatID := range uniqueIDs {
		if _, err := s.getChatForOperation(ctx, chatID, permission.OperationDelete); err != nil {
			errorsList = append(errorsList, fmt.Sprintf("Chat(%s) not found.", chatID))
			continue
		}
		if err := s.deleteChat(ctx, chatID); err != nil {
			errorsList = append(errorsList, fmt.Sprintf("Failed to delete chat %s: %v", chatID, err))
			continue
		}
		successCount++
	}

	if len(errorsList) == 0 {
		return map[string]interface{}{"success_count": successCount}, nil
	}
	if successCount > 0 {
		return map[string]interface{}{
			"success_count": successCount,
			"errors":        errorsList,
		}, nil
	}

	return nil, errors.New(strings.Join(errorsList, "; "))
}

// strPtr returns a pointer to a string
func strPtr(s string) *string {
	return &s
}

// Helper to count UTF-8 characters (not bytes)
func (s *ChatService) countRunes(str string) int {
	return utf8.RuneCountInString(str)
}

// GetChatResponse get chat response with kb_names
// Reference: Python _build_chat_response
type GetChatResponse struct {
	*entity.Chat
	ConfigVersion string   `json:"config_version"`
	DatasetIDs    []string `json:"dataset_ids"`
	KBNames       []string `json:"kb_names"`
}

// GetChat gets chat detail by ID with permission check
func (s *ChatService) GetChat(ctx context.Context, chatID string) (*GetChatResponse, error) {
	if err := s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationRead); err != nil {
		return nil, err
	}

	chat, err := s.chatDAO.GetByIDAndStatus(ctx, dao.DB, chatID, string(entity.StatusValid))
	if err != nil {
		return nil, err
	}
	access, err := permission.NewDatabaseChecker(dao.DB).ResolveAccess(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindChat,
		ID:   chat.ID,
	})
	if err != nil {
		return nil, err
	}
	chat.OperatorPermission = access.PermissionMask
	version := chatConfigVersion(ctx, chat)

	// Step 4: Build response with kb_names
	// Resolve kb_ids to kb_names
	kbNames, datasetIDs := s.getDatasetNamesAndIDs(ctx, chat.KBIDs)

	// Normalize fields that the frontend chat-setting form schema requires to
	// be present and valid. Omitting them (rerank_candidates_count=0,
	// reference_metadata=null) makes the form invalid and silently blocks Save
	// (no request sent). Populate these defaults on the response without
	// touching the persisted DB row.
	if chat.RerankCandidatesCount <= 0 {
		chat.RerankCandidatesCount = 64
	}
	if chat.PromptConfig != nil {
		refMeta, ok := chat.PromptConfig["reference_metadata"].(map[string]interface{})
		if !ok || refMeta == nil {
			refMeta = map[string]interface{}{}
		}
		if _, hasInclude := refMeta["include"]; !hasInclude {
			refMeta["include"] = false
		}
		if _, hasFields := refMeta["fields"]; !hasFields {
			refMeta["fields"] = []interface{}{}
		}
		chat.PromptConfig["reference_metadata"] = refMeta

		// refine_multiturn is required by the frontend schema (z.boolean()),
		// but the DB column omits it (Python defaults to false). Default it
		// so the chat-setting form validates and Save can be submitted.
		if _, hasRefine := chat.PromptConfig["refine_multiturn"]; !hasRefine {
			chat.PromptConfig["refine_multiturn"] = false
		}
	}

	return &GetChatResponse{
		ConfigVersion: version,
		Chat:          chat,
		DatasetIDs:    datasetIDs,
		KBNames:       kbNames,
	}, nil
}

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
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"

	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/ingestion/component/knowledge_compiler/structure"
	"ragflow/internal/server/config"
	"ragflow/internal/service/nlp"
)

const (
	// MemoryNameLimit is the maximum length allowed for memory names.
	MemoryNameLimit = common.NameLimit128
	// MemorySizeLimit is the maximum memory size in bytes (5MB)
	MemorySizeLimit = 5242880
)

// Note: MemoryType, MemoryTypeRaw, MemoryTypeFacts, and CalculateMemoryType are
// defined in the dao package and imported as dao.MemoryType, dao.MemoryTypeRaw,
// etc.

// TenantPermission defines the access permission levels for memory resources
// Note: This type is specific to the service layer
type TenantPermission string

const (
	// TenantPermissionMe restricts access to the owner only
	TenantPermissionMe TenantPermission = "me"
	// TenantPermissionTeam allows access within the same team
	TenantPermissionTeam TenantPermission = "team"
	// TenantPermissionAll allows access to all tenants
	TenantPermissionAll TenantPermission = "all"
)

const (
	defaultMessageTopN  = 20
	defaultMessageLimit = 10
	maxMessageLimit     = 100
)

// validPermissions defines which permission values are valid
var validPermissions = map[TenantPermission]bool{
	TenantPermissionMe:   true,
	TenantPermissionTeam: true,
	TenantPermissionAll:  true,
}

// ForgettingPolicy defines the strategy for forgetting old memory entries
type ForgettingPolicy string

const (
	// ForgettingPolicyFIFO uses First-In-First-Out strategy for forgetting
	ForgettingPolicyFIFO ForgettingPolicy = "FIFO"
)

// validForgettingPolicies defines which forgetting policies are valid
var validForgettingPolicies = map[ForgettingPolicy]bool{
	ForgettingPolicyFIFO: true,
}

// ResourceNotFoundError marks client-visible missing memory/message resources.
type ResourceNotFoundError struct {
	Resource string
	ID       string
}

func (e *ResourceNotFoundError) Error() string {
	return fmt.Sprintf("%s '%s' not found.", e.Resource, e.ID)
}

// PromptAssembler handles the assembly of system prompts for memory extraction
type PromptAssembler struct{}

// AssembleSystemPrompt renders the extraction system prompt from the built-in
// memory pipelines selected by the memory's configured types.
//
// The per-type rules and output fragments are data, not Go literals: each
// memory type is a built-in pipeline template next to the ingestion ones
// (internal/ingestion/pipeline/template/memory_pipeline_<id>.json), so retuning
// extraction never touches this worker and the prompt the model sees is the
// pipeline's own prompt in canonical order.

// Parameters:
//   - memoryTypes: configured memory types (e.g. ["raw", "memory_facts"]);
//     nil means "the caller did not choose" and selects every built-in
//     pipeline, while an explicit raw-only selection renders the preamble only.
func (PromptAssembler) AssembleSystemPrompt(memoryTypes []string) string {
	// The prompt now belongs to the compilation template, so the "default"
	// prompt of a memory is the concatenation of the prompts its selected
	// kinds compile with. It is stored for display and for detecting a
	// user customization; extraction itself always uses the template.
	var builder strings.Builder
	for _, kind := range resolveMemoryCompileKinds(memoryTypes) {
		template, err := builtinMemoryTemplate(kind)
		if err != nil {
			continue
		}
		nodePrompt, edgePrompt := structure.HypergraphPrompts(map[string]any(template.Config), "")
		if builder.Len() > 0 {
			builder.WriteString("\n")
		}
		builder.WriteString(nodePrompt)
		if edgePrompt != "" {
			builder.WriteString("\n")
			builder.WriteString(edgePrompt)
		}
	}
	return builder.String()
}

// DefaultMemoryTypes returns the pipeline a memory runs when the caller does not
// choose one: memory_facts. raw is always stored and is added by the caller.
func DefaultMemoryTypes() []string {
	return []string{"memory_facts"}
}

const (
	// memoryMinArmCandidateLimit keeps very small pages from starving fusion.
	memoryMinArmCandidateLimit = 30
	// memoryArmLimitFactor scales per-arm fetches with the requested page size.
	memoryArmLimitFactor = 3
)

// MemoryService handles business logic for memory operations
// It provides methods for creating, updating, deleting, and querying memories
type MemoryService struct {
	memoryDAO     *dao.MemoryDAO
	db            *gorm.DB
	docEngine     engine.DocEngine
	kvrocksClient *kvrocks.Client
	mqEngine      engine.MessageQueue
	config        config.MemoryConfig
}

// MemoryServiceOption configures a MemoryService at construction time.
type MemoryServiceOption func(*MemoryService)

// WithMemoryConfig binds the server's memory settings at construction time.
func WithMemoryConfig(cfg config.MemoryConfig) MemoryServiceOption {
	return func(s *MemoryService) { s.config = cfg }
}

func (s *MemoryService) effectiveConsolidationConfig() config.MemoryConsolidationConfig {
	defaults := config.DefaultMemoryConsolidationConfig()
	if s == nil {
		return defaults
	}
	cfg := s.config.Consolidation
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaults.BatchSize
	}
	if cfg.MergeBatchSize <= 0 {
		cfg.MergeBatchSize = defaults.MergeBatchSize
	}
	if cfg.ObservationScan <= 0 {
		cfg.ObservationScan = defaults.ObservationScan
	}
	if cfg.ObservationLimit <= 0 {
		cfg.ObservationLimit = defaults.ObservationLimit
	}
	cfg.MergeBatchSize = min(cfg.MergeBatchSize, cfg.BatchSize)
	cfg.ObservationLimit = min(cfg.ObservationLimit, cfg.ObservationScan)
	return cfg
}

func (s *MemoryService) effectiveGraphConfig() config.MemoryGraphConfig {
	defaults := config.DefaultMemoryGraphConfig()
	if s == nil {
		return defaults
	}
	cfg := s.config.Graph
	if cfg.EntityCandidateScan <= 0 {
		cfg.EntityCandidateScan = defaults.EntityCandidateScan
	}
	if cfg.EntityMentionLimit <= 0 {
		cfg.EntityMentionLimit = defaults.EntityMentionLimit
	}
	return cfg
}

func (s *MemoryService) effectiveIngestConfig() config.MemoryIngestConfig {
	if s == nil || s.config.Ingest == (config.MemoryIngestConfig{}) {
		return config.DefaultMemoryIngestConfig()
	}
	return s.config.Ingest
}

func (s *MemoryService) effectiveRetrievalConfig() config.MemoryRetrievalConfig {
	cfg := config.DefaultMemoryConfig().Retrieval
	if s == nil {
		return cfg
	}
	if s.config.Retrieval.ArmCandidateCap > 0 {
		cfg.ArmCandidateCap = s.config.Retrieval.ArmCandidateCap
	}
	if s.config.Retrieval.FusionPoolCap > 0 {
		cfg.FusionPoolCap = s.config.Retrieval.FusionPoolCap
	}
	if s.config.Retrieval.RerankPoolCap > 0 {
		cfg.RerankPoolCap = s.config.Retrieval.RerankPoolCap
	}
	if cfg.RerankPoolCap > cfg.FusionPoolCap {
		cfg.RerankPoolCap = cfg.FusionPoolCap
	}
	return cfg
}

// WithMemoryKvrocks binds the kvrocks client used to mint raw-message ids for
// the transient MemoryMessageService the MemoryService constructs. It keeps the
// kvrocks dependency explicit rather than read from a package global.
func WithMemoryKvrocks(kv *kvrocks.Client) MemoryServiceOption {
	return func(s *MemoryService) { s.kvrocksClient = kv }
}

// WithMemoryMQEngine binds the MQ engine used by the memory module's publish
// path (MemoryMessageService -> MessageQueueTaskPublisher). It keeps the
// dependency explicit rather than read from the process-wide
// engine.GetMessageQueueEngine() global.
func WithMemoryMQEngine(mq engine.MessageQueue) MemoryServiceOption {
	return func(s *MemoryService) { s.mqEngine = mq }
}

// NewMemoryService creates a new MemoryService instance. db and eng are the
// process-wide relational handle and doc engine; they are resolved once at the
// server assembly point and injected here rather than read from the package
// globals (arch_test.go guards that rule). kv is optional and defaults to nil,
// in which case raw-message ids fall back to wall-clock values.
//
// Returns:
//   - *MemoryService: Initialized service instance with DAO
func NewMemoryService(db *gorm.DB, eng engine.DocEngine, opts ...MemoryServiceOption) *MemoryService {
	s := &MemoryService{
		memoryDAO: dao.NewMemoryDAO(),
		db:        db,
		docEngine: eng,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateMemoryRequest defines the request structure for creating a memory
type CreateMemoryRequest struct {
	// Name is the memory name (required, max 128 characters)
	Name string `json:"name" binding:"required"`
	// MemoryType selects which built-in extraction pipelines run. Omitting it
	// (or sending an empty list) runs the default, memory_facts; ["raw"] keeps
	// raw storage only.
	MemoryType []string `json:"memory_type"`
	// EmbdID is the embedding model ID (required)
	EmbdID string `json:"embd_id" binding:"required"`
	// LLMID is the language model ID (required)
	LLMID string `json:"llm_id" binding:"required"`
	// TenantEmbdID is the tenant-specific embedding model ID (optional)
	TenantEmbdID *string `json:"tenant_embd_id"`
	// TenantLLMID is the tenant-specific language model ID (optional)
	TenantLLMID *string `json:"tenant_llm_id"`
	// DecisionID is the optional decision model: it pre-screens consolidation
	// rows (new / restate / contradict / chatter) and reranks recall. Omitting it
	// merges every row without a screening call and leaves recall on RRF order.
	DecisionID *string `json:"decision_id"`
	// TenantDecisionID is the tenant-specific id of that model (optional).
	TenantDecisionID *string `json:"tenant_decision_id"`
	// RerankID is the optional reranking model, used for recall when no decision
	// model is configured.
	RerankID *string `json:"rerank_id"`
	// TenantRerankID is the tenant-specific id of that model (optional).
	TenantRerankID *string `json:"tenant_rerank_id"`
}

// UpdateMemoryRequest defines the request structure for updating a memory
// All fields are optional, only provided fields will be updated
type UpdateMemoryRequest struct {
	// Name is the new memory name (optional)
	Name *string `json:"name"`
	// Permissions is the new permission level (optional)
	Permissions *string `json:"permissions"`
	// LLMID is the new language model ID (optional)
	LLMID *string `json:"llm_id"`
	// EmbdID is the new embedding model ID (optional)
	EmbdID *string `json:"embd_id"`
	// TenantLLMID is the new tenant-specific language model ID (optional)
	TenantLLMID *string `json:"tenant_llm_id"`
	// TenantEmbdID is the new tenant-specific embedding model ID (optional)
	TenantEmbdID *string `json:"tenant_embd_id"`
	// DecisionID is the new decision model ID (optional). An empty string clears
	// it, which turns screening off and leaves recall on RRF order.
	DecisionID *string `json:"decision_id"`
	// TenantDecisionID is the new tenant-specific id of that model (optional)
	TenantDecisionID *string `json:"tenant_decision_id"`
	// RerankID is the new reranking model ID (optional). An empty string clears
	// it, which leaves recall on RRF order when no decision model is configured.
	RerankID *string `json:"rerank_id"`
	// TenantRerankID is the new tenant-specific id of that model (optional)
	TenantRerankID *string `json:"tenant_rerank_id"`
	// MemoryType is the new array of memory type names (optional)
	MemoryType []string `json:"memory_type"`
	// MemorySize is the new memory size in bytes (optional, max 5MB)
	MemorySize *int64 `json:"memory_size"`
	// ForgettingPolicy is the new forgetting policy (optional)
	ForgettingPolicy *string `json:"forgetting_policy"`
	// Temperature is the new temperature value (optional, range [0, 1])
	Temperature *float64 `json:"temperature"`
	// Avatar is the new avatar URL (optional)
	Avatar *string `json:"avatar"`
	// Description is the new description (optional)
	Description *string `json:"description"`
	// SystemPrompt is the new system prompt (optional)
	SystemPrompt *string `json:"system_prompt"`
	// UserPrompt is the new user prompt (optional)
	UserPrompt *string `json:"user_prompt"`
}

// CreateMemoryResponse defines the response structure for memory operations
// Uses struct embedding to extend Memory struct with API-specific fields
type CreateMemoryResponse struct {
	entity.Memory
	OwnerName  *string  `json:"owner_name,omitempty"`
	MemoryType []string `json:"memory_type"`
}

// ListMemoryResponse defines the response structure for listing memories
type ListMemoryResponse struct {
	// MemoryList is the array of memory objects
	MemoryList []map[string]interface{} `json:"memory_list"`
	// TotalCount is the total number of memories
	TotalCount int64 `json:"total_count"`
}

type MemoryFilterOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Count int64  `json:"count"`
}

type MemoryFiltersResponse struct {
	Filter struct {
		Owner       []MemoryFilterOption `json:"owner"`
		Permission  []MemoryFilterOption `json:"permission,omitempty"`
		MemoryType  []MemoryFilterOption `json:"memory_type"`
		StorageType []MemoryFilterOption `json:"storage_type"`
	} `json:"filter"`
	Total int64 `json:"total"`
}

func (s *MemoryService) ListMemoryFilters(ctx context.Context) (*MemoryFiltersResponse, error) {
	cachedCtx := permission.WithRequestCache(ctx)
	checker := permission.NewDatabaseChecker(s.db)
	memoryScope, err := checker.QueryScope(cachedCtx, permission.ScopeQuery{
		Kind:      permission.ResourceKindMemory,
		Operation: permission.OperationRead,
	})
	if err != nil {
		return nil, err
	}
	query := memoryScope.Apply(s.db.WithContext(cachedCtx).Model(&entity.Memory{}))
	const ownerColumn = "COALESCE(NULLIF(memory.user_id, ''), memory.tenant_id)"
	var owners []struct {
		ID       string
		Nickname *string
		Count    int64
	}
	if err := query.Session(&gorm.Session{}).
		Select(ownerColumn + " AS id, owner.nickname, COUNT(*) AS count").
		Joins("LEFT JOIN user AS owner ON " + ownerColumn + " = owner.id").
		Group(ownerColumn + ", owner.nickname").Scan(&owners).Error; err != nil {
		return nil, err
	}
	resp := &MemoryFiltersResponse{}
	resp.Filter.Permission = make([]MemoryFilterOption, 0)
	if len(owners) == 0 {
		return resp, nil
	}
	for _, row := range owners {
		label := row.ID
		if row.Nickname != nil && *row.Nickname != "" {
			label = *row.Nickname
		}
		resp.Filter.Owner = append(resp.Filter.Owner, MemoryFilterOption{ID: row.ID, Label: label, Count: row.Count})
		resp.Total += row.Count
	}
	if permission.ResourcePermissionFilterEnabled() {
		for _, option := range []struct {
			id         string
			permission int32
		}{
			{"read", permission.ResourcePermissionRead},
			{"write", permission.ResourcePermissionWrite},
			{"manage", permission.ResourcePermissionManage},
			{"owner", permission.ResourcePermissionOwner},
		} {
			filterScope, err := checker.QueryScope(cachedCtx, permission.ScopeQuery{
				Kind:             permission.ResourceKindMemory,
				Operation:        permission.OperationRead,
				PermissionFilter: option.permission,
			})
			if err != nil {
				return nil, err
			}
			var count int64
			if err := filterScope.Apply(s.db.WithContext(cachedCtx).Model(&entity.Memory{})).Count(&count).Error; err != nil {
				return nil, err
			}
			if count > 0 {
				resp.Filter.Permission = append(resp.Filter.Permission, MemoryFilterOption{ID: option.id, Label: option.id, Count: count})
			}
		}
	}

	var memoryTypes []struct {
		MemoryType int64
		Count      int64
	}
	if err := query.Session(&gorm.Session{}).Select("memory.memory_type, COUNT(*) AS count").
		Group("memory.memory_type").Scan(&memoryTypes).Error; err != nil {
		return nil, err
	}
	typeCounts := make(map[string]int64)
	for _, row := range memoryTypes {
		for _, name := range dao.GetMemoryTypeHuman(row.MemoryType) {
			typeCounts[name] += row.Count
		}
	}
	var storageTypes []struct {
		StorageType string
		Count       int64
	}
	if err := query.Select("memory.storage_type, COUNT(*) AS count").
		Group("memory.storage_type").Scan(&storageTypes).Error; err != nil {
		return nil, err
	}
	storageCounts := make(map[string]int64, len(storageTypes))
	for _, row := range storageTypes {
		storageCounts[row.StorageType] = row.Count
	}
	resp.Filter.MemoryType = filterOptionsInOrder(typeCounts, dao.MemoryTypeNames())
	resp.Filter.StorageType = filterOptionsInOrder(storageCounts, []string{"table", "graph"})
	slices.SortFunc(resp.Filter.Owner, func(a, b MemoryFilterOption) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)), cmp.Compare(a.ID, b.ID))
	})
	return resp, nil
}

func filterOptionsInOrder(counts map[string]int64, canonicalOrder []string) []MemoryFilterOption {
	options := make([]MemoryFilterOption, 0, len(counts))
	known := make(map[string]bool, len(canonicalOrder))
	for _, id := range canonicalOrder {
		if count, ok := counts[id]; ok {
			options = append(options, MemoryFilterOption{ID: id, Label: id, Count: count})
			known[id] = true
		}
	}
	rest := make([]string, 0, len(counts)-len(options))
	for id := range counts {
		if !known[id] {
			rest = append(rest, id)
		}
	}
	sort.Strings(rest)
	for _, id := range rest {
		options = append(options, MemoryFilterOption{ID: id, Label: id, Count: counts[id]})
	}
	return options
}

// CreateMemory creates a new memory with the given parameters
// It validates the request, generates a unique name if needed, and creates the memory record
//
// Parameters:
//   - ctx: The authenticated caller and active tenant context
//   - req: The memory creation request containing name, memory_type, embd_id, llm_id, etc.
//
// Returns:
//   - *CreateMemoryResponse: The created memory details
//   - error: Error if validation fails or creation fails
//
// Example:
//
//	req := &CreateMemoryRequest{Name: "MyMemory", MemoryType: []string{"memory_facts"}, EmbdID: "embd1", LLMID: "llm1"}
//	resp, err := service.CreateMemory(ctx, req)
func (s *MemoryService) CreateMemory(ctx context.Context, req *CreateMemoryRequest) (*CreateMemoryResponse, error) {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := permission.NewDatabaseChecker(s.db).CheckFeature(ctx, "memory", permission.ActionWrite); err != nil {
		return nil, err
	}
	// Resolve tenant model IDs. Resolution failure is non-fatal (e.g. Builtin
	// models that have no tenant_model row) — leave the tenant_*_id fields nil
	// and proceed.
	modelFactory := NewModelFactory()
	if req.LLMID != "" && req.TenantLLMID == nil {
		info, err := modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeChat, req.LLMID)
		if err != nil {
			common.Warn("CreateMemory: failed to resolve tenant LLM id",
				zap.String("tenant_id", tenantID), zap.String("llm_id", req.LLMID), zap.Error(err))
		} else if info != nil && info.ID != "" {
			tenantLLMID := info.ID
			req.TenantLLMID = &tenantLLMID
		}
	}
	if req.EmbdID != "" && req.TenantEmbdID == nil {
		info, err := modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeEmbedding, req.EmbdID)
		if err != nil {
			common.Warn("CreateMemory: failed to resolve tenant embedding id",
				zap.String("tenant_id", tenantID), zap.String("embd_id", req.EmbdID), zap.Error(err))
		} else if info != nil && info.ID != "" {
			tenantEmbdID := info.ID
			req.TenantEmbdID = &tenantEmbdID
		}
	}
	// The decision model is resolved as a decision model, not as a chat model:
	// it is a probability judge on its own endpoint, and resolving it as chat
	// either fails the type check or hands the caller a model that cannot answer
	// the Decide call triage makes. Unlike the chat/embedding ids above, a
	// decision id that does not resolve is fatal: storing it would leave the
	// memory permanently configured with a model it can never call.
	if req.DecisionID != nil && strings.TrimSpace(*req.DecisionID) != "" && req.TenantDecisionID == nil {
		info, err := modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeDecision, *req.DecisionID)
		if err != nil {
			return nil, fmt.Errorf("`decision_id` %s doesn't exist: %w", *req.DecisionID, err)
		}
		if info == nil || info.ID == "" {
			return nil, fmt.Errorf("`decision_id` %s doesn't exist", *req.DecisionID)
		}
		tenantDecisionID := info.ID
		req.TenantDecisionID = &tenantDecisionID
	}
	// The reranking model is optional and only consulted when no decision model
	// is configured, but an id that does not resolve is still fatal for the same
	// reason: it would sit on the memory forever without ever reranking anything.
	if req.RerankID != nil && strings.TrimSpace(*req.RerankID) != "" && req.TenantRerankID == nil {
		info, err := modelFactory.ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeRerank, *req.RerankID)
		if err != nil {
			return nil, fmt.Errorf("`rerank_id` %s doesn't exist: %w", *req.RerankID, err)
		}
		if info == nil || info.ID == "" {
			return nil, fmt.Errorf("`rerank_id` %s doesn't exist", *req.RerankID)
		}
		tenantRerankID := info.ID
		req.TenantRerankID = &tenantRerankID
	}

	if err := common.ValidateNameRunes(req.Name, MemoryNameLimit); err != nil {
		return nil, err
	}

	memoryName := req.Name

	// An omitted or empty list selects the default extraction pipeline.
	requestedTypes := req.MemoryType
	if len(requestedTypes) == 0 {
		requestedTypes = DefaultMemoryTypes()
	}

	memoryTypeSet := map[string]bool{"raw": true}
	for _, mt := range requestedTypes {
		lowerMT := strings.ToLower(mt)
		if _, ok := dao.MemoryTypeMap[lowerMT]; !ok {
			return nil, fmt.Errorf("memory type '%s' is not supported", mt)
		}
		memoryTypeSet[lowerMT] = true
	}
	uniqueMemoryTypes := make([]string, 0, len(memoryTypeSet))
	for mt := range memoryTypeSet {
		uniqueMemoryTypes = append(uniqueMemoryTypes, mt)
	}

	memoryName, err = common.UniqueName(memoryName, MemoryNameLimit, func(candidate string) (bool, error) {
		existing, err := s.memoryDAO.GetByNameAndTenant(ctx, s.db, candidate, tenantID)
		if err != nil {
			return false, err
		}
		return len(existing) > 0, nil
	})
	if err != nil {
		return nil, err
	}

	memoryTypeInt := dao.CalculateMemoryType(uniqueMemoryTypes)
	systemPrompt := PromptAssembler{}.AssembleSystemPrompt(uniqueMemoryTypes)

	newID := common.GenerateUUID()

	memory := &entity.Memory{
		ID:               newID,
		Name:             memoryName,
		UserID:           userID,
		TenantID:         tenantID,
		MemoryType:       memoryTypeInt,
		StorageType:      "table",
		EmbdID:           req.EmbdID,
		LLMID:            req.LLMID,
		Permissions:      "me",
		MemorySize:       MemorySizeLimit,
		ForgettingPolicy: string(ForgettingPolicyFIFO),
		Temperature:      0.1,
		SystemPrompt:     &systemPrompt,
	}

	// embd_id / llm_id are authoritative: persist the resolved row id (or gp-
	// reference) there too, keeping tenant_*_id in sync during dual-write.
	memory.EmbdID = ModelWriteRef(memory.EmbdID, ptrStringValue(req.TenantEmbdID))
	memory.LLMID = ModelWriteRef(memory.LLMID, ptrStringValue(req.TenantLLMID))
	// Attach tenant model IDs (string form) to memory
	if req.TenantEmbdID != nil {
		memory.TenantEmbdID = req.TenantEmbdID
	}
	if req.TenantLLMID != nil {
		memory.TenantLLMID = req.TenantLLMID
	}
	// The decision model is optional: a memory without it merges every row and
	// never pays for the screening call.
	if req.DecisionID != nil && strings.TrimSpace(*req.DecisionID) != "" {
		memory.DecisionID = req.DecisionID
		memory.TenantDecisionID = req.TenantDecisionID
	}
	// So is the reranking model; it is only reached when no decision model is set.
	if req.RerankID != nil && strings.TrimSpace(*req.RerankID) != "" {
		memory.RerankID = req.RerankID
		memory.TenantRerankID = req.TenantRerankID
	}
	if err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.memoryDAO.Create(ctx, tx, memory); err != nil {
			return err
		}
		return permission.NewDatabaseChecker(tx).GrantResourceOwner(ctx, permission.ResourceRef{Kind: permission.ResourceKindMemory, ID: memory.ID})
	}); err != nil {
		return nil, fmt.Errorf("could not create new memory: %w", err)
	}

	createdMemory, err := s.memoryDAO.GetByID(ctx, s.db, newID)
	if err != nil {
		return nil, fmt.Errorf("could not create new memory: %w", err)
	}

	return s.withResolvedModelDisplayNames(ctx, formatRetDataFromMemory(createdMemory)), nil
}

// UpdateMemory updates an existing memory with the provided fields
// Only the fields specified in the request will be updated (partial update)
//
// Parameters:
//   - memoryID: The ID of the memory to update
//   - req: The update request with optional fields to update
//
// Returns:
//   - *CreateMemoryResponse: The updated memory details
//   - error: Error if validation fails or update fails
//
// Example:
//
//	req := &UpdateMemoryRequest{Name: ptr("NewName"), MemorySize: ptr(int64(1000000))}
//	resp, err := service.UpdateMemory(ctx, "memory456", req)
func (s *MemoryService) UpdateMemory(ctx context.Context, memoryID string, req *UpdateMemoryRequest) (*CreateMemoryResponse, error) {
	updateDict := make(map[string]interface{})
	checker := permission.NewDatabaseChecker(s.db)
	if err := checker.CheckFeature(ctx, "memory", permission.ActionWrite); err != nil {
		return nil, err
	}
	memoryRef := permission.ResourceRef{Kind: permission.ResourceKindMemory, ID: memoryID}
	if err := checker.CheckResourcePermission(ctx, memoryRef, permission.ResourcePermissionManage); err != nil {
		if ownerErr := checker.CheckResourcePermission(ctx, memoryRef, permission.ResourcePermissionOwner); ownerErr != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	currentMemory, err := s.memoryDAO.GetByID(ctx, s.db, memoryID)
	if err != nil {
		return nil, fmt.Errorf("memory '%s' not found", memoryID)
	}
	ownerTenantID := currentMemory.TenantID

	if req.Name != nil {
		memoryName := strings.TrimSpace(*req.Name)
		if err = common.ValidateNameRunes(memoryName, MemoryNameLimit); err != nil {
			return nil, err
		}
		available, nameErr := common.NameAvailable(strings.TrimSpace(currentMemory.Name), memoryName, func(candidate string) (bool, error) {
			existing, err := s.memoryDAO.GetByNameAndTenant(ctx, s.db, candidate, ownerTenantID)
			if err != nil {
				return false, err
			}
			return len(existing) > 0, nil
		})
		if nameErr != nil {
			return nil, nameErr
		}
		if !available {
			return nil, errors.New("duplicated memory name")
		}
		updateDict["name"] = memoryName
	}

	if req.Permissions != nil {
		perm := TenantPermission(strings.ToLower(strings.TrimSpace(*req.Permissions)))
		if !validPermissions[perm] {
			return nil, fmt.Errorf("unknown permission '%s'", *req.Permissions)
		}
		if strings.ToLower(strings.TrimSpace(currentMemory.Permissions)) != string(perm) {
			if err := checker.CheckResource(ctx, memoryRef, permission.OperationShare); err != nil {
				return nil, err
			}
		}
		updateDict["permissions"] = perm
	}

	// Resolve tenant model IDs when llm_id / embd_id is provided. The frontend
	// sends model names (or model_id UUIDs); the backend must resolve them to
	// tenant_model row IDs so downstream code that depends on
	// tenant_llm_id / tenant_embd_id stays consistent after an update.
	// Resolution failure is non-fatal (e.g. Builtin models).
	modelFactory := NewModelFactory()
	ownerCtx := permission.WithTenantID(ctx, ownerTenantID)
	if err := applyRequiredMemoryModelUpdate(ownerCtx, modelFactory, entity.ModelTypeChat, "llm_id", "tenant_llm_id", req.LLMID, req.TenantLLMID, updateDict); err != nil {
		return nil, err
	}
	if err := applyRequiredMemoryModelUpdate(ownerCtx, modelFactory, entity.ModelTypeEmbedding, "embd_id", "tenant_embd_id", req.EmbdID, req.TenantEmbdID, updateDict); err != nil {
		return nil, err
	}
	// The decision and reranking models are optional and clearable: an empty
	// id turns the pass off by writing NULL to both columns. Non-empty ids must
	// resolve (except gp- group refs, which stay un-pinned with tenant_*_id cleared).
	if err := applyOptionalMemoryModelUpdate(ownerCtx, modelFactory, entity.ModelTypeDecision, "decision_id", "tenant_decision_id", req.DecisionID, req.TenantDecisionID, updateDict); err != nil {
		return nil, err
	}
	if err := applyOptionalMemoryModelUpdate(ownerCtx, modelFactory, entity.ModelTypeRerank, "rerank_id", "tenant_rerank_id", req.RerankID, req.TenantRerankID, updateDict); err != nil {
		return nil, err
	}

	// An explicit list replaces the selection, and nil keeps it. raw is always
	// stored, so it is added here instead of asking every caller to send it;
	// an empty list therefore means "store raw only".
	if req.MemoryType != nil {
		memoryTypeSet := map[string]bool{"raw": true}
		for _, mt := range req.MemoryType {
			lowerMT := strings.ToLower(strings.TrimSpace(mt))
			if lowerMT == "" {
				continue
			}
			if _, ok := dao.MemoryTypeMap[lowerMT]; !ok {
				return nil, fmt.Errorf("memory type '%s' is not supported", mt)
			}
			memoryTypeSet[lowerMT] = true
		}
		uniqueMemoryTypes := make([]string, 0, len(memoryTypeSet))
		for mt := range memoryTypeSet {
			uniqueMemoryTypes = append(uniqueMemoryTypes, mt)
		}
		updateDict["memory_type"] = uniqueMemoryTypes
	}

	if req.MemorySize != nil {
		memorySize := *req.MemorySize
		if !(memorySize > 0 && memorySize <= MemorySizeLimit) {
			return nil, fmt.Errorf("memory size should be in range (0, %d] Bytes", MemorySizeLimit)
		}
		updateDict["memory_size"] = memorySize
	}

	if req.ForgettingPolicy != nil {
		fp := ForgettingPolicy(strings.ToUpper(strings.TrimSpace(*req.ForgettingPolicy)))
		if !validForgettingPolicies[fp] {
			return nil, fmt.Errorf("forgetting policy '%s' is not supported", *req.ForgettingPolicy)
		}
		updateDict["forgetting_policy"] = fp
	}

	if req.Temperature != nil {
		temp := *req.Temperature
		if !(temp >= 0 && temp <= 1) {
			return nil, errors.New("temperature should be in range [0, 1]")
		}
		updateDict["temperature"] = temp
	}

	for _, field := range []string{"avatar", "description", "system_prompt", "user_prompt"} {
		switch field {
		case "avatar":
			if req.Avatar != nil {
				updateDict["avatar"] = *req.Avatar
			}
		case "description":
			if req.Description != nil {
				updateDict["description"] = *req.Description
			}
		case "system_prompt":
			if req.SystemPrompt != nil {
				updateDict["system_prompt"] = *req.SystemPrompt
			}
		case "user_prompt":
			if req.UserPrompt != nil {
				updateDict["user_prompt"] = *req.UserPrompt
			}
		}
	}

	if len(updateDict) == 0 {
		return s.withResolvedModelDisplayNames(ctx, formatRetDataFromMemory(currentMemory)), nil
	}

	currentMemoryTypes := dao.GetMemoryTypeHuman(currentMemory.MemoryType)
	normalizedCurrentMemoryTypes := normalizeMemoryTypes(currentMemoryTypes)

	filteredUpdateDict := make(map[string]interface{}, len(updateDict))
	for field, value := range updateDict {
		switch field {
		case "name":
			currentName := strings.TrimSpace(currentMemory.Name)
			requestName := strings.TrimSpace(fmt.Sprint(value))
			if currentName != requestName {
				filteredUpdateDict[field] = value
			}
		case "permissions":
			currentPermissions := strings.ToLower(strings.TrimSpace(currentMemory.Permissions))
			requestPermissions := strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
			if currentPermissions != requestPermissions {
				filteredUpdateDict[field] = value
			}
		case "llm_id":
			currentLLMID := strings.TrimSpace(currentMemory.LLMID)
			requestLLMID := strings.TrimSpace(fmt.Sprint(value))
			if currentLLMID != requestLLMID {
				filteredUpdateDict[field] = value
			}
		case "embd_id":
			currentEmbdID := strings.TrimSpace(currentMemory.EmbdID)
			requestEmbdID := strings.TrimSpace(fmt.Sprint(value))
			if currentEmbdID != requestEmbdID {
				filteredUpdateDict[field] = value
			}
		case "tenant_llm_id":
			if stringPtrDiffers(currentMemory.TenantLLMID, value) {
				filteredUpdateDict[field] = value
			}
		case "tenant_embd_id":
			if stringPtrDiffers(currentMemory.TenantEmbdID, value) {
				filteredUpdateDict[field] = value
			}
		case "decision_id":
			if stringPtrDiffers(currentMemory.DecisionID, value) {
				filteredUpdateDict[field] = value
			}
		case "tenant_decision_id":
			if stringPtrDiffers(currentMemory.TenantDecisionID, value) {
				filteredUpdateDict[field] = value
			}
		case "rerank_id":
			if stringPtrDiffers(currentMemory.RerankID, value) {
				filteredUpdateDict[field] = value
			}
		case "tenant_rerank_id":
			if stringPtrDiffers(currentMemory.TenantRerankID, value) {
				filteredUpdateDict[field] = value
			}
		case "memory_type":
			if types, ok := value.([]string); ok {
				if !sameStringSet(normalizedCurrentMemoryTypes, normalizeMemoryTypes(types)) {
					filteredUpdateDict[field] = value
				}
			} else {
				filteredUpdateDict[field] = value
			}
		case "memory_size":
			if currentMemory.MemorySize != value.(int64) {
				filteredUpdateDict[field] = value
			}
		case "forgetting_policy":
			currentForgettingPolicy := strings.ToUpper(strings.TrimSpace(currentMemory.ForgettingPolicy))
			requestForgettingPolicy := strings.ToUpper(strings.TrimSpace(fmt.Sprint(value)))
			if currentForgettingPolicy != requestForgettingPolicy {
				filteredUpdateDict[field] = value
			}
		case "temperature":
			if currentMemory.Temperature != value.(float64) {
				filteredUpdateDict[field] = value
			}
		case "avatar":
			currentAvatar := ""
			if currentMemory.Avatar != nil {
				currentAvatar = *currentMemory.Avatar
			}
			if currentAvatar != fmt.Sprint(value) {
				filteredUpdateDict[field] = value
			}
		case "description":
			currentDescription := ""
			if currentMemory.Description != nil {
				currentDescription = *currentMemory.Description
			}
			if currentDescription != fmt.Sprint(value) {
				filteredUpdateDict[field] = value
			}
		case "system_prompt":
			currentSystemPrompt := ""
			if currentMemory.SystemPrompt != nil {
				currentSystemPrompt = *currentMemory.SystemPrompt
			}
			if currentSystemPrompt != fmt.Sprint(value) {
				filteredUpdateDict[field] = value
			}
		case "user_prompt":
			currentUserPrompt := ""
			if currentMemory.UserPrompt != nil {
				currentUserPrompt = *currentMemory.UserPrompt
			}
			if currentUserPrompt != fmt.Sprint(value) {
				filteredUpdateDict[field] = value
			}
		default:
			filteredUpdateDict[field] = value
		}
	}
	updateDict = filteredUpdateDict

	if len(updateDict) == 0 {
		return s.withResolvedModelDisplayNames(ctx, formatRetDataFromMemory(currentMemory)), nil
	}

	notAllowedUpdate := []string{}
	for _, f := range []string{"tenant_embd_id", "embd_id", "memory_type"} {
		if _, ok := updateDict[f]; ok {
			notAllowedUpdate = append(notAllowedUpdate, f)
		}
	}
	if len(notAllowedUpdate) > 0 {
		messages, err := s.listMemoryMessages(ctx, currentMemory, []string{}, "", 1, 1)
		if err != nil {
			return nil, fmt.Errorf("failed to check memory messages: %w", err)
		}
		if total, ok := messages["total_count"].(int64); ok && total > 0 {
			return nil, fmt.Errorf("can't update %v when memory isn't empty", notAllowedUpdate)
		}
	}

	if _, ok := updateDict["memory_type"]; ok {
		if _, ok := updateDict["system_prompt"]; !ok {
			memoryTypes := dao.GetMemoryTypeHuman(currentMemory.MemoryType)
			if len(memoryTypes) > 0 && currentMemory.SystemPrompt != nil {
				defaultPrompt := PromptAssembler{}.AssembleSystemPrompt(memoryTypes)
				if *currentMemory.SystemPrompt == defaultPrompt {
					if types, ok := updateDict["memory_type"].([]string); ok {
						updateDict["system_prompt"] = PromptAssembler{}.AssembleSystemPrompt(types)
					}
				}
			}
		}
	}

	if err = s.memoryDAO.UpdateByID(ctx, s.db, memoryID, updateDict); err != nil {
		return nil, fmt.Errorf("failed to update memory: %w", err)
	}

	updatedMemory, err := s.memoryDAO.GetByID(ctx, s.db, memoryID)
	if err != nil {
		return nil, fmt.Errorf("failed to get updated memory: %w", err)
	}

	return s.withResolvedModelDisplayNames(ctx, formatRetDataFromMemory(updatedMemory)), nil
}

func stringPtrDiffers(current *string, value interface{}) bool {
	if value == nil {
		return current != nil
	}
	return current == nil || *current != fmt.Sprint(value)
}

func applyRequiredMemoryModelUpdate(
	ctx context.Context,
	modelFactory *ModelFactory,
	modelType entity.ModelType,
	fieldName, tenantFieldName string,
	primaryPtr, tenantPtr *string,
	updateDict map[string]interface{},
) error {
	if primaryPtr == nil && tenantPtr == nil {
		return nil
	}
	if primaryPtr != nil {
		primary := strings.TrimSpace(*primaryPtr)
		tenant := strings.TrimSpace(ptrStringValue(tenantPtr))
		hasNonEmptyTenant := tenantPtr != nil && tenant != ""
		if primary == "" {
			if hasNonEmptyTenant {
				if _, isGroup := common.ParseGroupModelRef(tenant); isGroup {
					updateDict[fieldName] = tenant
					updateDict[tenantFieldName] = nil
				} else {
					updateDict[fieldName] = tenant
					updateDict[tenantFieldName] = tenant
				}
			} else {
				updateDict[fieldName] = ""
				updateDict[tenantFieldName] = nil
			}
			return nil
		}
		if _, isGroup := common.ParseGroupModelRef(primary); isGroup {
			updateDict[fieldName] = primary
			updateDict[tenantFieldName] = nil
			return nil
		}
		info, err := modelFactory.ResolveInfo(ctx, modelType, primary)
		resolvedID := ""
		if err != nil {
			if hasNonEmptyTenant && primary != tenant {
				return fmt.Errorf("%s %q could not be verified against %s %q: %w", fieldName, primary, tenantFieldName, tenant, err)
			}
			common.Warn("UpdateMemory: failed to resolve tenant model id",
				zap.String("field", fieldName),
				zap.String("tenant_id", permission.TenantIDFromContext(ctx)),
				zap.String("model_ref", primary),
				zap.Error(err))
		} else if info != nil {
			resolvedID = strings.TrimSpace(info.ID)
		}
		if err == nil && hasNonEmptyTenant && resolvedID != tenant {
			return fmt.Errorf("%s %q resolves to %q, conflicting with %s %q", fieldName, primary, resolvedID, tenantFieldName, tenant)
		}
		if err != nil && hasNonEmptyTenant {
			updateDict[fieldName] = primary
			updateDict[tenantFieldName] = tenant
			return nil
		}
		updateDict[fieldName] = ModelWriteRef(primary, resolvedID)
		if resolvedID != "" {
			updateDict[tenantFieldName] = resolvedID
		} else {
			updateDict[tenantFieldName] = nil
		}
		return nil
	}

	tenant := strings.TrimSpace(*tenantPtr)
	if tenant == "" {
		updateDict[fieldName] = ""
		updateDict[tenantFieldName] = nil
		return nil
	}
	if _, isGroup := common.ParseGroupModelRef(tenant); isGroup {
		updateDict[fieldName] = tenant
		updateDict[tenantFieldName] = nil
		return nil
	}
	updateDict[fieldName] = ModelWriteRef("", tenant)
	updateDict[tenantFieldName] = tenant
	return nil
}

func applyOptionalMemoryModelUpdate(
	ctx context.Context,
	modelFactory *ModelFactory,
	modelType entity.ModelType,
	fieldName, tenantFieldName string,
	primaryPtr, tenantPtr *string,
	updateDict map[string]interface{},
) error {
	if primaryPtr == nil && tenantPtr == nil {
		return nil
	}
	if primaryPtr != nil {
		primary := strings.TrimSpace(*primaryPtr)
		tenant := strings.TrimSpace(ptrStringValue(tenantPtr))
		hasNonEmptyTenant := tenantPtr != nil && tenant != ""
		if primary == "" {
			updateDict[fieldName] = nil
			updateDict[tenantFieldName] = nil
			return nil
		}
		if _, isGroup := common.ParseGroupModelRef(primary); isGroup {
			updateDict[fieldName] = primary
			updateDict[tenantFieldName] = nil
			return nil
		}
		info, err := modelFactory.ResolveInfo(ctx, modelType, primary)
		if err != nil {
			return fmt.Errorf("`%s` %s doesn't exist: %w", fieldName, primary, err)
		}
		if info == nil || strings.TrimSpace(info.ID) == "" {
			return fmt.Errorf("`%s` %s doesn't exist", fieldName, primary)
		}
		resolvedID := strings.TrimSpace(info.ID)
		if hasNonEmptyTenant && tenant != resolvedID {
			return fmt.Errorf("%s %q resolves to %q, conflicting with %s %q", fieldName, primary, resolvedID, tenantFieldName, tenant)
		}
		updateDict[fieldName] = primary
		updateDict[tenantFieldName] = resolvedID
		return nil
	}

	tenant := strings.TrimSpace(*tenantPtr)
	if tenant == "" {
		updateDict[fieldName] = nil
		updateDict[tenantFieldName] = nil
		return nil
	}
	if _, isGroup := common.ParseGroupModelRef(tenant); isGroup {
		updateDict[fieldName] = tenant
		updateDict[tenantFieldName] = nil
		return nil
	}
	info, err := modelFactory.ResolveInfo(ctx, modelType, tenant)
	if err != nil {
		return fmt.Errorf("`%s` %s doesn't exist: %w", tenantFieldName, tenant, err)
	}
	if info == nil || strings.TrimSpace(info.ID) == "" {
		return fmt.Errorf("`%s` %s doesn't exist", tenantFieldName, tenant)
	}
	resolvedID := strings.TrimSpace(info.ID)
	updateDict[fieldName] = resolvedID
	updateDict[tenantFieldName] = resolvedID
	return nil
}

func normalizeMemoryTypes(memoryTypes []string) []string {
	normalized := make([]string, 0, len(memoryTypes))
	seen := make(map[string]struct{}, len(memoryTypes))
	for _, mt := range memoryTypes {
		mt = strings.ToLower(strings.TrimSpace(mt))
		if mt == "" {
			continue
		}
		if _, exists := seen[mt]; exists {
			continue
		}
		seen[mt] = struct{}{}
		normalized = append(normalized, mt)
	}
	return normalized
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(a))
	for _, item := range a {
		counts[item]++
	}
	for _, item := range b {
		counts[item]--
		if counts[item] < 0 {
			return false
		}
	}
	for _, count := range counts {
		if count != 0 {
			return false
		}
	}
	return true
}

// DeleteMemory deletes a memory by ID after verifying the caller's access.
// It also deletes associated message indexes before removing the memory record.
//
// Parameters:
//   - memoryID: The ID of the memory to delete
//
// Returns:
//   - error: Error if memory not found, access denied, or deletion fails
//
// Example:
//
//	err := service.DeleteMemory(ctx, "memory456")
func (s *MemoryService) DeleteMemory(ctx context.Context, memoryID string) error {
	// Verify the caller can delete this memory before removing its stored data.
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationDelete)
	if err != nil {
		return err
	}

	// Remove the memory's rows before the record, so a failed delete leaves the
	// memory visible instead of orphaning rows nobody can reach. Infinity,
	// OceanBase-family, Vastbase and openGauss stores keep one table per memory,
	// which DropChunkStore removes whole; the others share one tenant-wide index,
	// so the rows are deleted by the memory id, which is also their kb_id.
	if s.docEngine != nil {
		engineName := s.docEngine.GetType()
		if engine.EngineType(engineName) == engine.EngineInfinity ||
			engine.IsOceanBaseFamily(engineName) || engine.IsVastbase(engineName) ||
			engine.EngineType(engineName) == engine.EngineOpenGauss {
			if err := s.docEngine.DropChunkStore(ctx, MemoryIndexName(memory.TenantID), memoryID); err != nil {
				return fmt.Errorf("delete memory messages: %w", err)
			}
		} else if _, err := s.docEngine.DeleteChunks(ctx,
			map[string]interface{}{"memory_id": memoryID},
			MemoryIndexName(memory.TenantID), memoryID); err != nil {
			return fmt.Errorf("delete memory messages: %w", err)
		}
	}

	// Clean up durable task/consolidation state alongside the memory record so
	// reconcilers do not keep scanning orphans after deletion.
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dao.NewMemoryTaskDAO().DeleteByMemoryID(ctx, tx, memoryID); err != nil {
			return fmt.Errorf("failed to delete memory tasks: %w", err)
		}
		if err := dao.NewMemoryConsolidationDAO().Delete(ctx, tx, memoryID); err != nil {
			return fmt.Errorf("failed to delete memory consolidation: %w", err)
		}
		if _, err := dao.NewTaskDAO().DeleteMemoryTasksByMemoryID(ctx, tx, memoryID); err != nil {
			return fmt.Errorf("failed to delete memory UI tasks: %w", err)
		}
		if err := s.memoryDAO.DeleteByID(ctx, tx, memoryID); err != nil {
			return fmt.Errorf("failed to delete memory: %w", err)
		}
		return nil
	}); err != nil {
		return err
	}

	return nil
}

// ErrMemorySourceTaskConflict rejects disabling or forgetting a raw source
// while its ingestion or extraction tasks are still unfinished.
var ErrMemorySourceTaskConflict = errors.New("memory source has unfinished tasks")

func (s *MemoryService) ensureSourceTasksSettledForMutation(ctx context.Context, memoryID string, messageID int64) error {
	if messageID <= 0 {
		return nil
	}
	active, err := dao.NewMemoryTaskDAO().HasUnfinishedSourceTask(ctx, s.db, memoryID, messageID)
	if err != nil {
		return fmt.Errorf("failed to check memory tasks for message %d: %w", messageID, err)
	}
	if active {
		return fmt.Errorf("%w; wait for raw/extract tasks of message %d to finish before disabling or forgetting", ErrMemorySourceTaskConflict, messageID)
	}
	return nil
}

// ForgetMessage marks a memory message as forgotten by setting forget_at,
// keeping the message record for retention/cleanup policies instead of
// deleting it immediately.
func (s *MemoryService) ForgetMessage(ctx context.Context, memoryID string, messageID int64) error {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationUpdate)
	if err != nil {
		return err
	}

	if s.docEngine == nil {
		return errors.New("message store is not initialized")
	}

	if err := s.ensureSourceTasksSettledForMutation(ctx, memoryID, messageID); err != nil {
		return err
	}

	// forget_at is stamped as server-local wall clock, not UTC. forget_at_flt
	// below is a Unix millisecond value and therefore zone-independent.
	now := memoryNow()
	forgetTime := now.Format("2006-01-02 15:04:05")
	messageDocID := fmt.Sprintf("%s_%d", memoryID, messageID)
	updates := map[string]interface{}{
		"forget_at": forgetTime,
	}
	// OceanBase/SeekDB/Vastbase memory tables contain forget_at but no
	// forget_at_flt. Keep the existing companion-field update for other engines.
	if !engine.IsOceanBaseFamily(s.docEngine.GetType()) && !engine.IsVastbase(s.docEngine.GetType()) && engine.Type(s.docEngine) != engine.EngineOpenGauss {
		updates["forget_at_flt"] = now.UnixMilli()
	}
	condition := map[string]interface{}{
		"id": messageDocID,
	}
	indexName := MemoryIndexName(memory.TenantID)

	if err = s.docEngine.UpdateChunks(ctx, condition, updates, indexName, memoryID); err != nil {
		if isMessageDocumentNotFound(err) {
			// Forgetting an already-missing message document is idempotent.
			return nil
		}
		return fmt.Errorf("failed to forget message '%d' in memory '%s': %w", messageID, memoryID, err)
	}
	if messageID > 0 {
		if err = s.cascadeDerivedMessageUpdate(ctx, memory, messageID, updates, true); err != nil {
			return fmt.Errorf("failed to cascade forget for message '%d' in memory '%s': %w", messageID, memoryID, err)
		}
	}

	return nil
}

// memoryCascadedDerivedTypes are the derived rows tied directly to one raw
// source_id. Observations, entities, links, and legacy source_id=0 transcript
// rows are intentionally left untouched on forget/disable.
var memoryCascadedDerivedTypes = []string{
	"memory_facts",
	memoryTopicsMessageType,
	memoryTranscriptMessageType,
}

func (s *MemoryService) cascadeDerivedMessageUpdate(ctx context.Context, memory *entity.Memory, sourceID int64, updates map[string]interface{}, skipForgotten bool) error {
	if sourceID <= 0 || s.docEngine == nil || memory == nil {
		return nil
	}
	const batchSize = 256
	indexName := MemoryIndexName(memory.TenantID)
	indexNames := memorySearchIndexNames([]*entity.Memory{memory}, s.docEngine)
	selectFields := []string{"id", "message_id", "source_id"}
	if skipForgotten {
		selectFields = append(selectFields, "forget_at")
	}
	for offset := 0; ; {
		result, err := s.docEngine.Search(ctx, &enginetypes.SearchRequest{
			IndexNames:   indexNames,
			Offset:       offset,
			Limit:        batchSize,
			SelectFields: selectFields,
			Filter: map[string]interface{}{
				"memory_id":    []string{memory.ID},
				"source_id":    []interface{}{sourceID},
				"message_type": memoryCascadedDerivedTypes,
			},
			MatchExprs: []interface{}{},
			OrderBy:    (&enginetypes.OrderByExpr{}).Asc("message_id"),
		})
		if err != nil {
			return err
		}
		if result == nil || len(result.Chunks) == 0 {
			return nil
		}
		ids := make([]string, 0, len(result.Chunks))
		for _, chunk := range result.Chunks {
			if memoryInt64Param(chunk["source_id"]) != sourceID {
				continue
			}
			if skipForgotten && strings.TrimSpace(memoryStringParam(chunk["forget_at"])) != "" {
				continue
			}
			docID := strings.TrimSpace(memoryStringParam(chunk["id"]))
			if docID == "" {
				if derivedID := memoryInt64Param(chunk["message_id"]); derivedID > 0 {
					docID = fmt.Sprintf("%s_%d", memory.ID, derivedID)
				}
			}
			if docID != "" {
				ids = append(ids, docID)
			}
		}
		for _, docID := range ids {
			// Update each derived row by string id so Elasticsearch takes the
			// JSON partial-update path (updateChunksByQuery's Painless script
			// omits the L suffix on int64 values like forget_at_flt).
			if err := s.docEngine.UpdateChunks(ctx, map[string]interface{}{"id": docID}, updates, indexName, memory.ID); err != nil {
				if isMessageDocumentNotFound(err) {
					continue
				}
				return err
			}
		}
		offset += len(result.Chunks)
		if len(result.Chunks) < batchSize || (result.Total > 0 && int64(offset) >= result.Total) {
			return nil
		}
	}
}

// MemoryIngestLimitError reports which write limit a message exceeds.
type MemoryIngestLimitError struct {
	field string
	max   int
}

func (e *MemoryIngestLimitError) Error() string {
	return fmt.Sprintf("message exceeds memory.ingest.%s (%d)", e.field, e.max)
}

func (s *MemoryService) validateMemoryIngestLimits(memoryIDs []string, msg MemoryMessage) error {
	cfg := s.effectiveIngestConfig()
	if len(memoryIDs) > cfg.MaxMemoryIDs {
		return &MemoryIngestLimitError{field: "max_memory_ids", max: cfg.MaxMemoryIDs}
	}
	turns := msg.turns()
	if max(1, len(turns)) > cfg.MaxBatchTurns {
		return &MemoryIngestLimitError{field: "max_batch_turns", max: cfg.MaxBatchTurns}
	}
	remaining := cfg.MaxBatchChars
	for _, turn := range turns {
		remaining -= utf8.RuneCountInString(turn.UserInput)
		if remaining < 0 {
			return &MemoryIngestLimitError{field: "max_batch_chars", max: cfg.MaxBatchChars}
		}
		remaining -= utf8.RuneCountInString(turn.AgentResponse)
		if remaining < 0 {
			return &MemoryIngestLimitError{field: "max_batch_chars", max: cfg.MaxBatchChars}
		}
	}
	return nil
}

// AddMessage filters inaccessible memories and queues the raw message for
// memory extraction. msg.UserID is the attribution stored on the message and
// may differ for API-token callers.
func (s *MemoryService) AddMessage(ctx context.Context, memoryIDs []string, msg MemoryMessage, key string) (*QueueSaveResult, string, error) {
	requestedMemoryIDs := common.Deduplicate(splitFilterValues(memoryIDs))
	if err := s.validateMemoryIngestLimits(requestedMemoryIDs, msg); err != nil {
		return nil, err.Error(), err
	}
	memories, err := s.filterAccessibleMemories(ctx, requestedMemoryIDs)
	if err != nil {
		return nil, err.Error(), err
	}
	if len(memories) == 0 {
		return nil, "Memory not found.", nil
	}

	accessibleMemoryIDs := make([]string, 0, len(memories))
	for _, memory := range memories {
		if memory != nil {
			accessibleMemoryIDs = append(accessibleMemoryIDs, memory.ID)
		}
	}
	missingMemoryIDs := missingRequestedMemoryIDs(requestedMemoryIDs, accessibleMemoryIDs)

	res, err := NewMemoryMessageService(s).queueSaveToMemoryTask(ctx, accessibleMemoryIDs, msg, key)
	if err != nil {
		return nil, err.Error(), err
	}

	if len(missingMemoryIDs) > 0 {
		if res == nil {
			res = &QueueSaveResult{}
		}
		res.NotFound = append(missingMemoryIDs, res.NotFound...)
	}
	errorMsg := memorySaveErrorMessage(res)
	if errorMsg != "" {
		return res, errorMsg, nil
	}
	return res, "All add to task.", nil
}

func (s *MemoryService) saveAgentMessage(ctx context.Context, memoryIDs []string, msg MemoryMessage) (bool, string, error) {
	res, detail, err := s.AddMessage(ctx, memoryIDs, msg, "")
	return err == nil && res != nil && len(res.Failed) == 0 && len(res.NotFound) == 0, detail, err
}

func missingRequestedMemoryIDs(requestedMemoryIDs, accessibleMemoryIDs []string) []string {
	if len(requestedMemoryIDs) == 0 {
		return []string{}
	}

	accessibleSet := make(map[string]struct{}, len(accessibleMemoryIDs))
	for _, memoryID := range accessibleMemoryIDs {
		memoryID = strings.TrimSpace(memoryID)
		if memoryID != "" {
			accessibleSet[memoryID] = struct{}{}
		}
	}

	missingIDs := make([]string, 0)
	seenMissing := make(map[string]struct{})
	for _, memoryID := range requestedMemoryIDs {
		memoryID = strings.TrimSpace(memoryID)
		if memoryID == "" {
			continue
		}
		if _, ok := accessibleSet[memoryID]; ok {
			continue
		}
		if _, ok := seenMissing[memoryID]; ok {
			continue
		}
		missingIDs = append(missingIDs, memoryID)
		seenMissing[memoryID] = struct{}{}
	}
	return missingIDs
}

func memorySaveErrorMessage(res *QueueSaveResult) string {
	if res == nil {
		return ""
	}

	var b strings.Builder
	if len(res.NotFound) > 0 {
		b.WriteString(fmt.Sprintf("Memory %v not found.", res.NotFound))
	}
	for _, failed := range res.Failed {
		b.WriteString(fmt.Sprintf("Memory %s failed. Detail: %s", failed.MemoryID, failed.FailMsg))
	}
	return b.String()
}

func (s *MemoryService) UpdateMessageStatus(ctx context.Context, memoryID string, messageID int64, status bool) (bool, error) {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationUpdate)
	if err != nil {
		return false, err
	}

	if s.docEngine == nil {
		return false, errors.New("message store is not initialized")
	}

	messageDocID := fmt.Sprintf("%s_%d", memoryID, messageID)
	message, err := s.docEngine.GetChunk(ctx, MemoryIndexName(memory.TenantID), messageDocID, []string{memoryID})
	if err != nil {
		if isMessageDocumentNotFound(err) {
			return false, &ResourceNotFoundError{Resource: "Message", ID: messageDocID}
		}
		return false, fmt.Errorf("failed to load message before status update: %w", err)
	}
	if message == nil {
		return false, &ResourceNotFoundError{Resource: "Message", ID: messageDocID}
	}
	messageMap, _ := message.(map[string]interface{})
	messageType := strings.TrimSpace(memoryStringParam(messageMap["message_type"]))
	if !status && (messageType == "" || messageType == "raw") {
		if err := s.ensureSourceTasksSettledForMutation(ctx, memoryID, messageID); err != nil {
			return false, err
		}
	}
	statusValue := 0
	if status {
		statusValue = 1
	}
	updates := map[string]interface{}{
		"status": statusValue,
	}
	condition := map[string]interface{}{
		"id": messageDocID,
	}
	indexName := MemoryIndexName(memory.TenantID)
	if err = s.docEngine.UpdateChunks(ctx, condition, updates, indexName, memoryID); err != nil {
		if isMessageDocumentNotFound(err) {
			return false, &ResourceNotFoundError{Resource: "Message", ID: messageDocID}
		}
		return false, fmt.Errorf("failed to set status for message '%d' in memory '%s': %w", messageID, memoryID, err)
	}
	if !status && messageID > 0 {
		if messageType == "" || messageType == "raw" {
			if err = s.cascadeDerivedMessageUpdate(ctx, memory, messageID, map[string]interface{}{"status": 0}, false); err != nil {
				return false, fmt.Errorf("failed to cascade disable for message '%d' in memory '%s': %w", messageID, memoryID, err)
			}
		}
	}

	return true, nil
}

func (s *MemoryService) GetMessageContent(ctx context.Context, memoryID string, messageID int64) (map[string]interface{}, error) {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationRead)
	if err != nil {
		return nil, err
	}
	if s.docEngine == nil {
		return nil, errors.New("message store is not initialized")
	}

	indexName := MemoryIndexName(memory.TenantID)
	docID := fmt.Sprintf("%s_%d", memoryID, messageID)
	res, err := s.docEngine.GetChunk(ctx, indexName, docID, []string{memoryID})
	if err != nil {
		if isMessageDocumentNotFound(err) {
			return nil, &ResourceNotFoundError{Resource: "Message", ID: docID}
		}
		return nil, err
	}
	if res == nil {
		return nil, &ResourceNotFoundError{Resource: "Message", ID: docID}
	}

	message, ok := res.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected message content type %T", res)
	}
	if message["message_type"] == "raw" {
		message = maps.Clone(message)
		delete(message, "meta")
	}
	return common.ConvertFloatsToPyFormat(message).(map[string]interface{}), nil
}

// SearchMessages is the unified memory recall entry point for HTTP, Answer,
// and the retrieval bridge. Optional numbers preserve explicit zeroes when
// projecting into the search engine.
type MemorySearchRequest struct {
	MemoryIDs                                     []string
	Query                                         string
	Limit, Offset                                 int
	Types                                         []string
	AgentID, SessionID, UserID                    string
	AsOf, ValidAtFrom, ValidAtTo, QueryDate       string
	FactTraceID                                   string
	SimilarityThreshold, KeywordsSimilarityWeight *float64
	RawAgentChars                                 *int
	IncludeSourceSnippets                         bool
	Overrides                                     MemorySearchOverrides
}

type MemorySearchOverrides struct {
	Arms             *string
	Boosts           *string
	Fusion           *string
	TopicQuota       *int
	OverviewQuota    *int
	EntityQuota      *int
	TranscriptQuota  *int
	ObservationQuota *float64
	EvidenceFloor    *float64
	SupersededLast   *string
}

func (r MemorySearchRequest) scope() map[string]any {
	return map[string]any{"agent_id": strings.TrimSpace(r.AgentID), "session_id": strings.TrimSpace(r.SessionID), "user_id": strings.TrimSpace(r.UserID), "message_type": r.Types}
}

func (r MemorySearchRequest) validityParams() map[string]any {
	return map[string]any{"as_of": r.AsOf, "valid_at_from": r.ValidAtFrom, "valid_at_to": r.ValidAtTo}
}

func (r MemorySearchRequest) searchParams() map[string]any {
	p := r.validityParams()
	p["query"], p["top_n"], p["offset"] = r.Query, r.Limit, r.Offset
	p["fact_trace_id"], p["query_date"] = r.FactTraceID, r.QueryDate
	p["include_source_snippets"] = r.IncludeSourceSnippets
	p["fusion"] = "rrf"
	if r.RawAgentChars != nil {
		p["raw_agent_chars"] = *r.RawAgentChars
	}
	if r.SimilarityThreshold != nil {
		p["similarity_threshold"] = *r.SimilarityThreshold
	}
	if r.KeywordsSimilarityWeight != nil {
		p["keywords_similarity_weight"] = *r.KeywordsSimilarityWeight
	}
	o := r.Overrides
	if o.Arms != nil {
		p["arms"] = *o.Arms
	}
	if o.Boosts != nil {
		p["boosts"] = *o.Boosts
	}
	if o.Fusion != nil {
		p["fusion"] = *o.Fusion
	}
	if o.TopicQuota != nil {
		p["topic_quota"] = *o.TopicQuota
	}
	if o.OverviewQuota != nil {
		p["overview_quota"] = *o.OverviewQuota
	}
	if o.EntityQuota != nil {
		p["entity_quota"] = *o.EntityQuota
	}
	if o.TranscriptQuota != nil {
		p["transcript_quota"] = *o.TranscriptQuota
	}
	if o.ObservationQuota != nil {
		p["observation_quota"] = *o.ObservationQuota
	}
	if o.EvidenceFloor != nil {
		p["evidence_floor"] = *o.EvidenceFloor
	}
	if o.SupersededLast != nil {
		p["superseded_last"] = *o.SupersededLast
	}
	return p
}

// SearchMessages filters accessible memories first, browses without model work
// when the query is blank, and otherwise applies automatic per-memory type
// strategies before ranking, paging, and trimming Raw replies.
func (s *MemoryService) SearchMessages(ctx context.Context, req MemorySearchRequest) ([]map[string]interface{}, common.ErrorCode, error) {
	if err := ctx.Err(); err != nil {
		return nil, common.CodeServerError, err
	}
	params := req.searchParams()
	if req.Limit > maxMessageLimit || req.Limit < 0 {
		return nil, common.CodeArgumentError, fmt.Errorf("top_n must be between 1 and %d", maxMessageLimit)
	}
	if req.Offset < 0 {
		return nil, common.CodeArgumentError, errors.New("offset must be greater than or equal to 0")
	}
	if req.RawAgentChars != nil && *req.RawAgentChars < 0 {
		return nil, common.CodeArgumentError, errors.New("raw_agent_chars must be a non-negative integer")
	}
	for _, field := range []string{"similarity_threshold", "keywords_similarity_weight"} {
		if value, exists := params[field]; exists {
			number := memoryFloatParam(value, math.NaN())
			if math.IsNaN(number) || math.IsInf(number, 0) || number < 0 || number > 1 {
				return nil, common.CodeArgumentError, fmt.Errorf("%s must be a finite number between 0 and 1", field)
			}
		}
	}
	if err := validateMemorySearchOverrides(params); err != nil {
		return nil, common.CodeArgumentError, err
	}
	if err := ValidateMemoryArms(params["arms"]); err != nil {
		return nil, common.CodeArgumentError, err
	}
	requestedTypes, err := memoryMessageTypes(req.Types)
	if err != nil {
		return nil, common.CodeArgumentError, err
	}
	if err := validateMemoryQuotaOverrides(requestedTypes, params); err != nil {
		return nil, common.CodeArgumentError, err
	}
	validity, err := parseMemoryValidityFilter(params)
	if err != nil {
		return nil, common.CodeArgumentError, err
	}
	memories, err := s.filterAccessibleMemories(ctx, req.MemoryIDs)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	if len(memories) == 0 {
		return []map[string]interface{}{}, common.CodeSuccess, nil
	}
	sort.Slice(memories, func(i, j int) bool { return memories[i].ID < memories[j].ID })
	topN, offset := memorySearchPageBounds(params)
	question := strings.TrimSpace(req.Query)
	if question == "" {
		condition := s.memoryMessageCondition(memories, requestedTypes, req, validity)
		rows, code, err := s.searchMessageEngine(ctx, memories, condition, validity, "", topN, offset, params, false)
		if err != nil {
			return rows, code, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, common.CodeServerError, ctxErr
		}
		return rows, code, nil
	}
	if err := validateMemorySearchModels(memories); err != nil {
		return nil, common.CodeArgumentError, err
	}
	rows, code, err := s.searchMessageWithQuery(ctx, memories, requestedTypes, question, req, params, validity, topN, offset)
	if code != common.CodeSuccess || err != nil {
		return rows, code, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, common.CodeServerError, ctxErr
	}
	return applyMemorySearchRawAgentChars(rows, req.RawAgentChars), common.CodeSuccess, nil
}

func memorySearchPageBounds(params map[string]interface{}) (int, int) {
	topN := memoryIntParam(params["top_n"], defaultMessageTopN)
	if topN <= 0 {
		topN = defaultMessageTopN
	} else if topN > maxMessageLimit {
		topN = maxMessageLimit
	}
	offset := memoryIntParam(params["offset"], 0)
	if offset < 0 {
		offset = 0
	}
	return topN, offset
}

func applyMemorySearchRawAgentChars(rows []map[string]interface{}, rawChars *int) []map[string]interface{} {
	limit := memoryRawTranscriptDefaultChars
	if rawChars != nil {
		limit = *rawChars
	}
	if limit <= 0 {
		return rows
	}
	for i, row := range rows {
		if row["message_type"] == "raw" {
			rows[i] = maps.Clone(row)
			rows[i]["content"] = compactMemoryRaw(memoryStringParam(row["content"]), limit)
		}
	}
	return rows
}

func validateMemorySearchOverrides(params map[string]interface{}) error {
	if raw, exists := params["fusion"]; exists {
		value := strings.ToLower(strings.TrimSpace(memoryStringParam(raw)))
		if value != "rrf" && value != "weighted_sum" {
			return errors.New("fusion must be one of rrf, weighted_sum")
		}
		params["fusion"] = value
	}
	if raw, exists := params["superseded_last"]; exists {
		value := strings.ToLower(strings.TrimSpace(memoryStringParam(raw)))
		if value != "on" && value != "off" {
			return errors.New("superseded_last must be one of on, off")
		}
		params["superseded_last"] = value
	}
	for _, name := range []string{"topic_quota", "overview_quota", "entity_quota", "transcript_quota"} {
		if raw, exists := params[name]; exists {
			value := memoryIntParam(raw, -1)
			if value < 0 {
				return fmt.Errorf("%s must be a non-negative integer", name)
			}
		}
	}
	for _, name := range []string{"observation_quota", "evidence_floor"} {
		if raw, exists := params[name]; exists {
			value := memoryFloatParam(raw, math.NaN())
			if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
				return fmt.Errorf("%s must be a number between 0 and 1", name)
			}
		}
	}
	return nil
}

// memoryRawTranscriptDefaultChars bounds a raw transcript row when the caller
// did not choose a bound. Without it a types filter that includes raw returned
// whole conversations on the page.
const memoryRawTranscriptDefaultChars = 1200

func defaultMessageTypesFor(configured int64, ingest config.MemoryIngestConfig) []string {
	if configured&int64(dao.MemoryTypeFacts) != 0 {
		return []string{"memory_facts", memoryObservationType}
	}
	types := []string{"raw"}
	if ingest.WriteTranscript {
		types = append(types, memoryTranscriptMessageType)
	}
	if ingest.WriteTopics {
		types = append(types, memoryTopicsMessageType)
	}
	return types
}

func validateMemorySearchModels(memories []*entity.Memory) error {
	if len(memories) == 0 {
		return nil
	}
	firstKey := memorySearchEmbeddingKey(memories[0])
	for _, memory := range memories[1:] {
		if memorySearchEmbeddingKey(memory) != firstKey {
			return fmt.Errorf("memories use different embedding models")
		}
	}
	return nil
}

func memorySearchEmbeddingKey(memory *entity.Memory) string {
	return "embedding:" + strings.TrimSpace(memory.EmbdID)
}

// memoryMessageExclusions returns the must_not value that hides the rows a
// memory recall never considers: forgotten messages (forget_at is set), plus the
// derived rows — graph scaffolding (entity/link) and the session topic sequence —
// when the caller named no message type. Every memory retrieval skips both,
// whatever the backing engine.
//
// The exclusions are a list, not one merged map: must_not negates a condition
// as a whole, so {"message_type": ..., "exists": "forget_at"} would read
// NOT(scaffolding AND forgotten) and let every ordinary forgotten message
// through. Each element is negated on its own — ES/OpenSearch render one
// must_not clause per element, Infinity and the SQL engines build one NOT(...)
// per element.
// IsValidMemoryMessageType reports whether name is one of the seven canonical
// lowercase memory message types accepted at retrieval boundaries.
func IsValidMemoryMessageType(name string) bool {
	switch name {
	case "raw", "memory_facts", memoryObservationType, memoryTopicsMessageType,
		memoryTranscriptMessageType, memoryEntityMessageType, memoryLinkMessageType:
		return true
	default:
		return false
	}
}

// validateMemoryQuotaOverrides checks mutual exclusion and whitelist conflicts
// for the explicit supplemental-channel quotas.
func validateMemoryQuotaOverrides(requestedTypes []string, params map[string]interface{}) error {
	topicQuota := memoryTopicQuotaParam(params)
	overviewQuota := memoryOverviewQuotaParam(params)
	transcriptQuota := memoryTranscriptQuotaParam(params)
	entityQuota := memoryEntityQuotaParam(params)
	if topicQuota > 0 && overviewQuota > 0 {
		return errors.New("topic_quota and overview_quota cannot both be greater than 0")
	}
	if len(requestedTypes) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(requestedTypes))
	for _, name := range requestedTypes {
		allowed[name] = struct{}{}
	}
	if topicQuota > 0 {
		if _, ok := allowed[memoryTopicsMessageType]; !ok {
			return fmt.Errorf("topic_quota requires %s in types", memoryTopicsMessageType)
		}
	}
	if overviewQuota > 0 {
		if _, ok := allowed[memoryTopicsMessageType]; !ok {
			return fmt.Errorf("overview_quota requires %s in types", memoryTopicsMessageType)
		}
	}
	if transcriptQuota > 0 {
		if _, ok := allowed[memoryTranscriptMessageType]; !ok {
			return fmt.Errorf("transcript_quota requires %s in types", memoryTranscriptMessageType)
		}
	}
	if entityQuota > 0 {
		if _, ok := allowed[memoryEntityMessageType]; !ok {
			return fmt.Errorf("entity_quota requires %s in types", memoryEntityMessageType)
		}
	}
	return nil
}

// memoryDerivedTypeRequested reports whether the validated message types ask
// for a row type the recall arms never search. Those rows are read by type
// through the engine path, not four-arm recall.
func memoryDerivedTypeRequested(messageTypes []string) bool {
	for _, name := range messageTypes {
		switch name {
		case memoryTopicsMessageType, memoryTranscriptMessageType, memoryEntityMessageType, memoryLinkMessageType:
			return true
		}
	}
	return false
}

func memoryMessageExclusions(hideDerivedRows bool) []interface{} {
	exclusions := []interface{}{
		map[string]interface{}{"exists": "forget_at"},
	}
	if hideDerivedRows {
		// topic rows are a reading aid, not evidence: an answer quotes a
		// statement, and a sequence position is meaningless outside its session.
		exclusions = append(exclusions, map[string]interface{}{
			"message_type": []string{
				memoryEntityMessageType, memoryLinkMessageType, memoryTopicsMessageType,
				memoryTranscriptMessageType,
			},
		})
	}
	return exclusions
}

func (s *MemoryService) memoryMessageCondition(memories []*entity.Memory, messageTypes []string, req MemorySearchRequest, validity memoryValidityFilter) map[string]interface{} {
	memoryIDs := make([]string, 0, len(memories))
	condition := make(map[string]interface{})
	for _, memory := range memories {
		if memory == nil {
			continue
		}
		memoryIDs = append(memoryIDs, memory.ID)
	}
	condition["memory_id"] = memoryIDs
	if len(messageTypes) > 0 {
		condition["message_type"] = messageTypes
	}
	for key, value := range map[string]string{
		"agent_id":   strings.TrimSpace(req.AgentID),
		"session_id": strings.TrimSpace(req.SessionID),
		"user_id":    strings.TrimSpace(req.UserID),
	} {
		if value != "" {
			condition[key] = value
		}
	}
	condition["status"] = 1
	condition["must_not"] = memoryMessageExclusions(len(messageTypes) == 0)
	if memoryValidityPushdownSupported(s.docEngine) {
		for key, value := range validity.numericConditions(true) {
			condition[key] = value
		}
	}
	return condition
}

type memoryDefaultTypeGroup struct {
	types    []string
	memories []*entity.Memory
}

func memoryTypeSet(types []string) map[string]struct{} {
	if len(types) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(types))
	for _, name := range types {
		set[name] = struct{}{}
	}
	return set
}

func (s *MemoryService) defaultMemoryTypeGroups(memories []*entity.Memory) []memoryDefaultTypeGroup {
	ingest := s.effectiveIngestConfig()
	groups := make([]memoryDefaultTypeGroup, 0, 2)
	index := make(map[string]int)
	for _, memory := range memories {
		if memory == nil {
			continue
		}
		types := defaultMessageTypesFor(memory.MemoryType, ingest)
		key := strings.Join(types, "\x00")
		position, exists := index[key]
		if !exists {
			position = len(groups)
			index[key] = position
			groups = append(groups, memoryDefaultTypeGroup{types: types})
		}
		groups[position].memories = append(groups[position].memories, memory)
	}
	return groups
}

func (s *MemoryService) searchMessageWithQuery(ctx context.Context, memories []*entity.Memory, requestedTypes []string, question string, req MemorySearchRequest, params map[string]interface{}, validity memoryValidityFilter, topN, offset int) ([]map[string]interface{}, common.ErrorCode, error) {
	if len(requestedTypes) > 0 {
		condition := s.memoryMessageCondition(memories, requestedTypes, req, validity)
		opts := memoryFactsSearchOptions{rerank: s.memoryRerankOption(ctx, memories)}
		return s.searchMemoryStrategy(ctx, memories, requestedTypes, condition, memoryTypeSet(requestedTypes), true, validity, question, topN, offset, params, opts)
	}
	groups := s.defaultMemoryTypeGroups(memories)
	if len(groups) == 1 {
		group := groups[0]
		condition := s.memoryMessageCondition(group.memories, group.types, req, validity)
		opts := memoryFactsSearchOptions{rerank: s.memoryRerankOption(ctx, group.memories)}
		return s.searchMemoryStrategy(ctx, group.memories, group.types, condition, nil, false, validity, question, topN, offset, params, opts)
	}
	if option, ok := s.commonMemoryRerank(ctx, memories); ok {
		return s.searchHeterogeneousWithRerank(ctx, memories, groups, question, req, params, validity, topN, offset, option)
	}
	return s.searchCommonBaseFallback(ctx, memories, question, req, params, validity, topN, offset, nil)
}

func (s *MemoryService) memoryRerankOption(ctx context.Context, memories []*entity.Memory) memoryFactsRerankOption {
	if len(memories) == 1 {
		return memoryFactsRerankOption{mode: memoryRerankSingle}
	}
	if option, ok := s.commonMemoryRerank(ctx, memories); ok {
		return option
	}
	return memoryFactsRerankOption{mode: memoryRerankDisabled}
}

// commonMemoryRerank requires every memory to configure the same non-empty
// Reranker reference and each tenant to resolve it. Decision models are
// deliberately not consulted: they are a single-memory fallback, not a shared
// reranker for heterogeneous libraries. memories are sorted by ID by the caller,
// so carrier selection does not depend on request order.
func (s *MemoryService) commonMemoryRerank(ctx context.Context, memories []*entity.Memory) (memoryFactsRerankOption, bool) {
	if len(memories) == 0 {
		return memoryFactsRerankOption{}, false
	}
	var ref string
	for _, memory := range memories {
		current := memoryRerankRef(memory)
		if current == "" {
			return memoryFactsRerankOption{}, false
		}
		if ref == "" {
			ref = current
		} else if current != ref {
			return memoryFactsRerankOption{}, false
		}
	}
	for _, memory := range memories {
		if _, err := NewModelFactory().resolveConfig(permission.WithTenantID(ctx, memory.TenantID), entity.ModelTypeRerank, ref); err != nil {
			common.Warn("memory: shared rerank reference is unavailable: " + err.Error())
			return memoryFactsRerankOption{}, false
		}
	}
	return memoryFactsRerankOption{mode: memoryRerankShared, carrier: memories[0], ref: ref}, true
}

func (s *MemoryService) searchMemoryStrategy(ctx context.Context, memories []*entity.Memory, messageTypes []string, condition map[string]interface{}, allowedTypes map[string]struct{}, explicitTypes bool, validity memoryValidityFilter, question string, topN, offset int, params map[string]interface{}, opts memoryFactsSearchOptions) ([]map[string]interface{}, common.ErrorCode, error) {
	if s.docEngine == nil {
		return nil, common.CodeServerError, errors.New("message store is not initialized")
	}
	if question != "" && memorySearchFusionMode(params) == "rrf" && !memoryDerivedTypeRequested(messageTypes) {
		if explicitTypes && len(messageTypes) > 0 {
			allowedTypes = memoryTypeSet(messageTypes)
		}
		return s.searchFactsWithArmsWithOptions(ctx, memories, condition, allowedTypes, validity, question, topN, offset, params, opts)
	}
	return s.searchMessageEngine(ctx, memories, condition, validity, question, topN, offset, params, false)
}

func (s *MemoryService) searchHeterogeneousWithRerank(ctx context.Context, memories []*entity.Memory, groups []memoryDefaultTypeGroup, question string, req MemorySearchRequest, params map[string]interface{}, validity memoryValidityFilter, topN, offset int, option memoryFactsRerankOption) ([]map[string]interface{}, common.ErrorCode, error) {
	if s.docEngine == nil {
		return nil, common.CodeServerError, errors.New("message store is not initialized")
	}
	trace := startMemoryFactTrace(s.config.TraceDir, params, topN, offset)
	defer trace.write()
	unionTypes := make([]string, 0, 4)
	seenTypes := make(map[string]struct{})
	for _, group := range groups {
		for _, name := range group.types {
			if _, exists := seenTypes[name]; exists {
				continue
			}
			seenTypes[name] = struct{}{}
			unionTypes = append(unionTypes, name)
		}
	}
	// Group order decides round-robin turns below; sort by the group's type
	// signature so it never depends on the caller's memory_id order.
	orderedGroups := slices.Clone(groups)
	slices.SortStableFunc(orderedGroups, func(a, b memoryDefaultTypeGroup) int {
		return strings.Compare(strings.Join(a.types, "\x00"), strings.Join(b.types, "\x00"))
	})
	// Rank the same bounded pool on every page. Expanding it with the offset
	// lets new high-scoring candidates push earlier hits onto later pages.
	depth := s.effectiveRetrievalConfig().RerankPoolCap
	groupPools := make([][]*memoryFusionScore, 0, len(orderedGroups))
	for _, group := range orderedGroups {
		if err := ctx.Err(); err != nil {
			return nil, common.CodeServerError, err
		}
		groupCondition := s.memoryMessageCondition(group.memories, group.types, req, validity)
		if memorySearchFusionMode(params) == "rrf" && !memoryDerivedTypeRequested(group.types) {
			candidates, code, err := s.collectFactsWithArmsCandidates(ctx, group.memories, groupCondition, nil, validity, question, depth, params, trace)
			if code != common.CodeSuccess || err != nil {
				return nil, code, err
			}
			groupPools = append(groupPools, candidates)
			continue
		}
		rows, code, err := s.searchMessageEngine(ctx, group.memories, groupCondition, validity, question, depth, 0, params, true)
		if code != common.CodeSuccess || err != nil {
			return nil, code, err
		}
		groupPools = append(groupPools, memoryFusionScoresFromRows(rows))
	}
	merged := mergeHeterogeneousGroupCandidates(groupPools, depth)
	if question != "" && len(merged) >= 2 {
		reranked, err := s.rerankWithModel(ctx, option.carrier, option.ref, question, merged)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, common.CodeServerError, ctxErr
			}
			common.Warn("memory: unified rerank failed, falling back to common base types: " + err.Error())
			return s.searchCommonBaseFallback(ctx, memories, question, req, params, validity, topN, offset, trace)
		}
		merged = reranked
	}
	conditionAll := s.memoryMessageCondition(memories, unionTypes, req, validity)
	threshold := memoryFloatParam(params["similarity_threshold"], 0.2)
	return s.finalizeFactsWithArmsPage(ctx, memories, conditionAll, memoryTypeSet(unionTypes), validity, question, topN, offset, params, trace, merged, nil, threshold)
}

func memoryFusionScoresFromRows(rows []map[string]interface{}) []*memoryFusionScore {
	entries := make([]*memoryFusionScore, 0, len(rows))
	for _, row := range rows {
		row = maps.Clone(row)
		if strings.TrimSpace(memoryStringParam(row["id"])) == "" {
			row["id"] = memoryStringParam(row["memory_id"]) + ":" + memoryStringParam(row["message_id"])
		}
		entries = append(entries, &memoryFusionScore{Row: row, Score: memoryRowRawScore(row)})
	}
	return entries
}

// mergeHeterogeneousGroupCandidates builds one bounded pool for the shared
// reranker from per-group candidate lists. Each group's own order (RRF rank or
// engine rank) is kept; raw scores are never compared across strategies.
// Round-robin turns give every group a fair share, and when a group runs out of
// candidates its unused turns are backfilled from the remaining groups so spare
// pool budget is never wasted.
func mergeHeterogeneousGroupCandidates(groupPools [][]*memoryFusionScore, depth int) []*memoryFusionScore {
	if depth <= 0 || len(groupPools) == 0 {
		return nil
	}
	pool := make([]*memoryFusionScore, 0, depth)
	seen := make(map[string]struct{}, depth)
	cursors := make([]int, len(groupPools))
	for len(pool) < depth {
		advanced := false
		for groupIndex, candidates := range groupPools {
			if len(pool) >= depth {
				break
			}
			for cursor := cursors[groupIndex]; cursor < len(candidates); cursor++ {
				entry := candidates[cursor]
				cursors[groupIndex] = cursor + 1
				if entry == nil || entry.Row == nil {
					continue
				}
				key := memoryRowKey(entry.Row)
				if key != "" {
					if _, duplicate := seen[key]; duplicate {
						continue
					}
					seen[key] = struct{}{}
				}
				pool = append(pool, entry)
				advanced = true
				break
			}
		}
		if !advanced {
			break
		}
	}
	return pool
}

func memoryPhysicalBaseTypes(memory *entity.Memory) []string {
	if memory == nil {
		return nil
	}
	// Raw parent rows are written for every memory, including Facts-enabled ones.
	types := []string{"raw"}
	if memory.MemoryType&int64(dao.MemoryTypeFacts) != 0 {
		types = append(types, "memory_facts", memoryObservationType)
	}
	return types
}

func commonMemoryBaseTypes(memories []*entity.Memory) []string {
	if len(memories) == 0 {
		return nil
	}
	common := memoryTypeSet(memoryPhysicalBaseTypes(memories[0]))
	for _, memory := range memories[1:] {
		next := memoryTypeSet(memoryPhysicalBaseTypes(memory))
		for name := range common {
			if _, exists := next[name]; !exists {
				delete(common, name)
			}
		}
	}
	order := []string{"raw", "memory_facts", memoryObservationType}
	types := make([]string, 0, len(common))
	for _, name := range order {
		if _, exists := common[name]; exists {
			types = append(types, name)
		}
	}
	return types
}

func (s *MemoryService) searchCommonBaseFallback(ctx context.Context, memories []*entity.Memory, question string, req MemorySearchRequest, params map[string]interface{}, validity memoryValidityFilter, topN, offset int, trace *memoryFactTrace) ([]map[string]interface{}, common.ErrorCode, error) {
	commonTypes := commonMemoryBaseTypes(memories)
	if len(commonTypes) == 0 {
		return []map[string]interface{}{}, common.CodeSuccess, nil
	}
	condition := s.memoryMessageCondition(memories, commonTypes, req, validity)
	opts := memoryFactsSearchOptions{
		rerank: memoryFactsRerankOption{mode: memoryRerankDisabled},
		trace:  trace,
	}
	return s.searchMemoryStrategy(ctx, memories, commonTypes, condition, memoryTypeSet(commonTypes), true, validity, question, topN, offset, params, opts)
}

func (s *MemoryService) searchMessageEngine(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, validity memoryValidityFilter, question string, topN, offset int, params map[string]interface{}, relevanceOrder bool) ([]map[string]interface{}, common.ErrorCode, error) {
	if s.docEngine == nil {
		return nil, common.CodeServerError, errors.New("message store is not initialized")
	}
	if err := ctx.Err(); err != nil {
		return nil, common.CodeServerError, err
	}
	if len(memories) == 0 || memories[0] == nil {
		return []map[string]interface{}{}, common.CodeSuccess, nil
	}
	similarityThreshold := memoryFloatParam(params["similarity_threshold"], 0.2)
	keywordsSimilarityWeight := memoryFloatParam(params["keywords_similarity_weight"], 0.7)
	question = strings.TrimSpace(question)

	// The over-fetch is only the safety margin for rows the companions do not
	// cover; with them present the engine already narrowed the candidate set.
	fetchLimit := topN
	if validity.active() {
		fetchLimit = memoryFetchLimitForValidity(offset, topN)
	}

	matchExprs := make([]interface{}, 0, 3)
	if question != "" {
		matchText := memoryMessageTextExpr(question, similarityThreshold, fetchLimit)
		matchDense, err := s.memoryMessageDenseExpr(ctx, question, memories[0], topN, similarityThreshold)
		if err != nil {
			return nil, common.CodeServerError, err
		}
		fusionExpr := &enginetypes.FusionExpr{
			Method: "weighted_sum",
			TopN:   topN,
			FusionParams: map[string]interface{}{
				"weights": memoryFusionWeights(keywordsSimilarityWeight),
			},
		}
		matchExprs = append(matchExprs, matchText, matchDense, fusionExpr)
	}

	selectFields := memoryMessageSelectFields()
	includeSources, _ := params["include_source_snippets"].(bool)
	if includeSources {
		selectFields = append(selectFields, "meta")
	}
	searchReq := &enginetypes.SearchRequest{
		IndexNames:   memorySearchIndexNames(memories, s.docEngine),
		Offset:       0,
		Limit:        fetchLimit,
		SelectFields: selectFields,
		Filter:       conditionDict,
		MatchExprs:   matchExprs,
	}
	if !relevanceOrder {
		// Candidate recall for the shared reranker keeps engine relevance order;
		// direct non-RRF pages keep their chronological page contract.
		searchReq.OrderBy = (&enginetypes.OrderByExpr{}).Desc("valid_at")
	}
	if !validity.active() {
		searchReq.Offset = offset
	}

	searchResult, err := s.docEngine.Search(ctx, searchReq)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	if err := ctx.Err(); err != nil {
		return nil, common.CodeServerError, err
	}
	if searchResult == nil || searchResult.Total == 0 {
		return []map[string]interface{}{}, common.CodeSuccess, nil
	}

	messages := make([]map[string]interface{}, 0, len(searchResult.Chunks))
	for _, chunk := range searchResult.Chunks {
		if validity.active() && !validity.matches(chunk) {
			continue
		}
		message := make(map[string]interface{}, len(memoryMessageSelectFields()))
		for _, field := range memoryMessageSelectFields() {
			if value, ok := chunk[field]; ok {
				message[field] = value
			}
		}
		if includeSources && message["message_type"] == "memory_facts" {
			if sources := decodeMemoryRowMeta(chunk["meta"]).Sources; len(sources) > 0 {
				message["sources"] = sources
			}
		}
		messages = append(messages, message)
	}
	if validity.active() {
		// Offset applies after filtering so a page is never short-changed by
		// rows the validity window rejected.
		if offset >= len(messages) {
			messages = messages[:0]
		} else {
			messages = messages[offset:]
		}
		if len(messages) > topN {
			messages = messages[:topN]
		}
	}
	return common.ConvertFloatsToPyFormat(messages).([]map[string]interface{}), common.CodeSuccess, nil
}

// memoryMessageTypes validates the message_type filter against the seven
// canonical lowercase row types. Query strings accept comma-separated tokens;
// slices require each element to be a single canonical lowercase value.
func memoryMessageTypes(value interface{}) ([]string, error) {
	if value == nil {
		return nil, nil
	}
	out := make([]string, 0)
	seen := make(map[string]struct{})
	appendCanonical := func(raw string) error {
		if !IsValidMemoryMessageType(raw) {
			return fmt.Errorf("message_type '%s' is not supported", raw)
		}
		if _, dup := seen[raw]; dup {
			return nil
		}
		seen[raw] = struct{}{}
		out = append(out, raw)
		return nil
	}
	switch typed := value.(type) {
	case string:
		for _, part := range strings.Split(typed, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			if err := appendCanonical(trimmed); err != nil {
				return nil, err
			}
		}
	case []string:
		for _, item := range typed {
			if err := appendCanonical(item); err != nil {
				return nil, err
			}
		}
	case []interface{}:
		for _, raw := range typed {
			item, ok := raw.(string)
			if !ok {
				return nil, fmt.Errorf("message_type '%v' is not supported", raw)
			}
			if err := appendCanonical(item); err != nil {
				return nil, err
			}
		}
	default:
		return nil, fmt.Errorf("message_type '%v' is not supported", value)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// FactOnlyMessageTypes returns the message types that identify derived
// knowledge: every built-in extraction pipeline plus the observations those rows
// were consolidated into. Raw conversations are the only thing left out.
func FactOnlyMessageTypes() []string {
	types := make([]string, 0, len(dao.MemoryTypeMap)+1)
	for _, name := range dao.MemoryTypeNames() {
		if name == "raw" {
			continue
		}
		types = append(types, name)
	}
	return append(types, memoryObservationType)
}

// memoryValidityFilter is the temporal predicate over a message's
// valid_at/invalid_at window. The window is the analogue of Hindsight's
// occurred_start/occurred_end: valid_at is when the fact became true,
// invalid_at when it stopped being true (empty = still true).
type memoryValidityFilter struct {
	asOf    time.Time
	hasAsOf bool
	from    time.Time
	hasFrom bool
	to      time.Time
	hasTo   bool
}

func (f memoryValidityFilter) active() bool { return f.hasAsOf || f.hasFrom || f.hasTo }

// memoryNumericTimeArms keeps rows with older or non-positive companions for
// the Go check. If a usable text bound is required, keep only fallback rows
// that carry the corresponding timestamp field.
func memoryNumericTimeArms(field string, bounds map[string]interface{}, absentColumn bool, requiredText string, keepSentinel bool) []interface{} {
	fallback := func(clause map[string]interface{}) map[string]interface{} {
		if requiredText == "" {
			return clause
		}
		return map[string]interface{}{"and": []interface{}{
			map[string]interface{}{"exists": requiredText}, clause,
		}}
	}
	arms := []interface{}{
		map[string]interface{}{field: bounds},
		fallback(map[string]interface{}{field: map[string]interface{}{"lte": 0}}),
	}
	if absentColumn {
		arms = append(arms, fallback(map[string]interface{}{
			"must_not": map[string]interface{}{"exists": field},
		}))
	}
	if keepSentinel {
		arms = append(arms, fallback(map[string]interface{}{
			field: map[string]interface{}{
				"gte": float64(memoryOpenEndEpochSeconds), "lte": float64(memoryOpenEndEpochSeconds),
			},
		}))
	}
	return arms
}

// memoryLocalSentinelDiffers reports when a real stored timestamp with the
// sentinel's spelling denotes a different instant from its numeric companion.
func memoryLocalSentinelDiffers() bool {
	local, ok := memoryParseStoredTime(memoryOpenEndText)
	return ok && local.Unix() != memoryOpenEndEpochSeconds
}

// numericConditions prefilters on numeric companions while keeping rows the
// Go predicate might accept. Only document stores need an absent-field arm.
func (f memoryValidityFilter) numericConditions(absentColumn bool) map[string]interface{} {
	if !f.active() {
		return nil
	}
	clauses := make([]interface{}, 0, 4)
	keepStartSentinel := memoryLocalSentinelDiffers() && f.matches(map[string]interface{}{"valid_at": memoryOpenEndText})
	if f.hasAsOf {
		bound := float64(f.asOf.Unix())
		start := memoryNumericTimeArms("valid_at_flt", map[string]interface{}{"lte": bound, "gt": 0}, absentColumn, "", keepStartSentinel)
		// The sentinel also represents an open end after the year 2100.
		end := memoryNumericTimeArms("invalid_at_flt", map[string]interface{}{"gt": bound}, absentColumn, "", bound >= memoryOpenEndEpochSeconds)
		clauses = append(clauses, map[string]interface{}{"or": start}, map[string]interface{}{"or": end})
	}
	if f.hasFrom {
		bound := float64(f.from.Unix())
		start := memoryNumericTimeArms("valid_at_flt", map[string]interface{}{"gte": bound, "gt": 0}, absentColumn, "", keepStartSentinel)
		clauses = append(clauses, map[string]interface{}{"or": start})
	}
	if f.hasTo {
		bound := float64(f.to.Unix())
		start := memoryNumericTimeArms("valid_at_flt", map[string]interface{}{"lte": bound, "gt": 0}, absentColumn, "valid_at", keepStartSentinel)
		clauses = append(clauses, map[string]interface{}{"or": start})
	}
	return map[string]interface{}{"and": clauses}
}

func (f memoryValidityFilter) matches(row map[string]interface{}) bool {
	validAt, validOK := memoryParseStoredTime(row["valid_at"])
	invalidAt, invalidOK := memoryParseStoredTime(row["invalid_at"])
	if f.hasAsOf {
		// A fact is true at asOf when it had become true and has not ended.
		if validOK && validAt.After(f.asOf) {
			return false
		}
		if invalidOK && !invalidAt.After(f.asOf) {
			return false
		}
	}
	if f.hasFrom {
		if validOK && validAt.Before(f.from) {
			return false
		}
	}
	if f.hasTo {
		if !validOK || validAt.After(f.to) {
			return false
		}
	}
	return true
}

// parseMemoryValidityFilter builds the predicate from as_of / valid_at_from /
// valid_at_to. Timeless facts (empty valid_at) stay visible for as_of/from and
// are excluded by an explicit upper bound, which is the only reading that keeps
// "facts before T" meaningful.
func parseMemoryValidityFilter(params map[string]interface{}) (memoryValidityFilter, error) {
	var filter memoryValidityFilter
	for _, spec := range []struct {
		key    string
		target *time.Time
		seen   *bool
	}{
		{key: "as_of", target: &filter.asOf, seen: &filter.hasAsOf},
		{key: "valid_at_from", target: &filter.from, seen: &filter.hasFrom},
		{key: "valid_at_to", target: &filter.to, seen: &filter.hasTo},
	} {
		value := strings.TrimSpace(memoryStringParam(params[spec.key]))
		if value == "" {
			continue
		}
		parsed, err := memoryParseFilterTime(value)
		if err != nil {
			return memoryValidityFilter{}, fmt.Errorf("%s must be a timestamp (YYYY-MM-DD HH:MM:SS or RFC3339)", spec.key)
		}
		*spec.target = parsed
		*spec.seen = true
	}
	return filter, nil
}

// memoryParseFilterTime accepts the stored layout and RFC3339, in server-local
// time, matching how valid_at is stamped.
func memoryParseFilterTime(value string) (time.Time, error) {
	if parsed, err := time.ParseInLocation(memoryTimeLayout, value, time.Local); err == nil {
		return parsed, nil
	}
	return time.Parse(time.RFC3339, value)
}

// memoryParseStoredTime reads a stored valid_at/invalid_at value. Empty or
// unparseable values report ok=false: an unusable bound must not hide the row.
func memoryParseStoredTime(value interface{}) (time.Time, bool) {
	text := strings.TrimSpace(memoryStringParam(value))
	if text == "" {
		return time.Time{}, false
	}
	parsed, err := memoryParseFilterTime(text)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

func (s *MemoryService) filterAccessibleMemories(ctx context.Context, memoryIDs []string) ([]*entity.Memory, error) {
	memoryIDs = splitFilterValues(memoryIDs)
	if len(memoryIDs) == 0 {
		return []*entity.Memory{}, nil
	}

	refs := make([]permission.ResourceRef, 0, len(memoryIDs))
	for _, memoryID := range memoryIDs {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindMemory, ID: memoryID})
	}
	accessible, err := permission.NewDatabaseChecker(s.db).FilterResources(ctx, refs, permission.OperationUse)
	if err != nil {
		return nil, err
	}
	accessibleIDs := make([]string, 0, len(accessible))
	for _, ref := range accessible {
		accessibleIDs = append(accessibleIDs, ref.ID)
	}
	if len(accessibleIDs) == 0 {
		return []*entity.Memory{}, nil
	}
	return s.memoryDAO.GetByIDs(ctx, s.db, accessibleIDs)
}

func splitFilterValues(values interface{}) []string {
	if values == nil {
		return []string{}
	}

	var list []string

	switch v := values.(type) {
	case string:
		list = []string{v}
	case []string:
		list = v
	case []interface{}:
		for _, x := range v {
			if s, ok := x.(string); ok {
				list = append(list, s)
			}
		}
	default:
		return []string{}
	}

	res := make([]string, 0)
	for _, item := range list {
		if item == "" {
			continue
		}
		parts := strings.Split(item, ",")
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				res = append(res, p)
			}
		}
	}
	return res
}

func memoryStringParam(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case fmt.Stringer:
		return typed.String()
	default:
		if typed == nil {
			return ""
		}
		return fmt.Sprintf("%v", typed)
	}
}

func memoryFloatParam(value interface{}, fallback float64) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64); err == nil {
			return parsed
		}
	}
	return fallback
}

func memoryIntParam(value interface{}, fallback int) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(typed)); err == nil {
			return parsed
		}
	}
	return fallback
}

func memoryMessageSelectFields() []string {
	return []string{
		"message_id", "message_type", "source_id", "memory_id", "user_id", "agent_id", "session_id",
		"valid_at", "mentioned_at", "invalid_at", "occurred_start", "occurred_end",
		"forget_at", "status", "content",
	}
}

// MemoryIndexName returns the message index shared by a tenant's memories.
func MemoryIndexName(tenantID string) string {
	prefix := strings.TrimSpace(common.GetEnv(common.EnvESIndexPrefix))
	if prefix == "" {
		return fmt.Sprintf("memory_%s", tenantID)
	}
	return fmt.Sprintf("memory_%s_%s", prefix, tenantID)
}

func memorySearchIndexNames(memories []*entity.Memory, docEngine engine.DocEngine) []string {
	seen := make(map[string]struct{}, len(memories))
	indexNames := make([]string, 0, len(memories))
	for _, memory := range memories {
		if memory == nil {
			continue
		}
		indexName := MemoryIndexName(memory.TenantID)
		if docEngine != nil && docEngine.GetType() == "infinity" {
			indexName = fmt.Sprintf("%s_%s", indexName, memory.ID)
		}
		if _, ok := seen[indexName]; ok {
			continue
		}
		seen[indexName] = struct{}{}
		indexNames = append(indexNames, indexName)
	}
	return indexNames
}

func memoryMessageTextExpr(question string, similarityThreshold float64, topN int) *enginetypes.MatchTextExpr {
	matchText := &enginetypes.MatchTextExpr{
		Fields:       []string{"content"},
		MatchingText: question,
		TopN:         topN,
		ExtraOptions: map[string]interface{}{"original_query": question},
	}

	queryBuilder := nlp.GetQueryBuilder()
	if queryBuilder == nil {
		queryBuilder = nlp.NewQueryBuilder()
	}
	if built, _ := queryBuilder.Question(question, "messages", similarityThreshold, ""); built != nil {
		matchText.MatchingText = built.MatchingText
		matchText.ExtraOptions = built.ExtraOptions
		if matchText.ExtraOptions == nil {
			matchText.ExtraOptions = map[string]interface{}{}
		}
		matchText.ExtraOptions["original_query"] = question
	}
	matchText.Fields = []string{"content"}
	matchText.TopN = topN
	return matchText
}

// memoryFusionWeights formats FusionExpr weights, whose slot order is [text, vector]:
// the Elasticsearch, OceanBase and SereneDB adapters all read slot 1 as the vector
// weight, and Elasticsearch then boosts the text query by 1 - that value. The keyword
// weight is the text weight, so it belongs in slot 0. Sending it to slot 1 gave every
// memory search the inverse of the requested hybrid balance.
//
// Six significant digits rather than %g for the same reason serenedb's formatWeight
// rounds: 1 - 0.7 would otherwise render as 0.30000000000000004.
func memoryFusionWeights(keywordsSimilarityWeight float64) string {
	textWeight := keywordsSimilarityWeight
	vectorWeight := 1 - keywordsSimilarityWeight
	return fmt.Sprintf("%.6g,%.6g", textWeight, vectorWeight)
}

// Preserve whether lookup failed before getting to the provider.
type memoryQueryEmbeddingError struct{ error }

func (e memoryQueryEmbeddingError) Unwrap() error { return e.error }

func (s *MemoryService) memoryMessageDenseExpr(ctx context.Context, question string, memory *entity.Memory, topN int, similarityThreshold float64) (*enginetypes.MatchDenseExpr, error) {
	if err := memoryTaskContextError(ctx); err != nil {
		return nil, err
	}
	embeddingModel, err := NewModelFactory().NewEmbeddingModel(permission.WithTenantID(ctx, memory.TenantID), memory.EmbdID)
	if err != nil {
		return nil, err
	}
	// Query: true — the memory store is searched by question.
	if err := memoryTaskContextError(ctx); err != nil {
		return nil, err
	}
	embeddings, err := embeddingModel.Embed(ctx, models.EmbedRequest{Texts: []string{question}, Query: true}, &models.EmbeddingConfig{Dimension: 0}, nil, models.ModelCallTaskMemoryEmbedding)
	if err != nil {
		return nil, memoryQueryEmbeddingError{err}
	}
	if len(embeddings) == 0 || len(embeddings[0].Embedding) == 0 {
		return nil, errors.New("embedding response is empty")
	}

	vector := embeddings[0].Embedding
	return &enginetypes.MatchDenseExpr{
		VectorColumnName:  common.VectorColumnName(len(vector)),
		EmbeddingData:     vector,
		EmbeddingDataType: "float",
		DistanceType:      "cosine",
		TopN:              topN,
		ExtraOptions:      map[string]interface{}{"similarity": similarityThreshold},
	}, nil
}

func (s *MemoryService) GetMessages(ctx context.Context, memoryIDs []string, agentID, sessionID string, limit int) ([]map[string]interface{}, common.ErrorCode, error) {
	memories, err := s.filterAccessibleMemories(ctx, memoryIDs)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	if len(memories) == 0 {
		return []map[string]interface{}{}, common.CodeSuccess, nil
	}
	return s.getRecentMessage(ctx, memories, agentID, sessionID, limit)
}

func (s *MemoryService) getRecentMessage(ctx context.Context, memories []*entity.Memory, agentID, sessionID string, limit int) ([]map[string]interface{}, common.ErrorCode, error) {
	if s.docEngine == nil {
		return nil, common.CodeServerError, errors.New("doc engine is nil")
	}
	if limit <= 0 {
		limit = defaultMessageLimit
	} else if limit > maxMessageLimit {
		limit = maxMessageLimit
	}
	indexNames := memorySearchIndexNames(memories, s.docEngine)
	memoryIDs := make([]string, 0, len(memories))
	for _, memory := range memories {
		if memory == nil || strings.TrimSpace(memory.ID) == "" {
			continue
		}
		memoryIDs = append(memoryIDs, memory.ID)
	}

	conditionDict := map[string]interface{}{
		"memory_id": memoryIDs,
		"status":    1,
	}
	if agentID = strings.TrimSpace(agentID); agentID != "" {
		conditionDict["agent_id"] = agentID
	}
	if sessionID = strings.TrimSpace(sessionID); sessionID != "" {
		conditionDict["session_id"] = sessionID
	}
	// Hide forgotten and derived rows (entity, link, topics, transcript) from
	// the recent-message feed: it is what the writer reads before answering.
	conditionDict["must_not"] = memoryMessageExclusions(true)
	req := &enginetypes.SearchRequest{
		IndexNames:   indexNames,
		Offset:       0,
		Limit:        limit,
		SelectFields: memoryMessageSelectFields(),
		Filter:       conditionDict,
		MatchExprs:   []interface{}{},
		OrderBy:      (&enginetypes.OrderByExpr{}).Desc("valid_at"),
	}

	result, err := s.docEngine.Search(ctx, req)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	if result == nil || result.Total == 0 {
		return []map[string]interface{}{}, common.CodeSuccess, nil
	}

	messages := make([]map[string]interface{}, 0, len(result.Chunks))
	for _, chunk := range result.Chunks {
		msg := make(map[string]interface{}, len(chunk))
		for _, field := range memoryMessageSelectFields() {
			if val, ok := chunk[field]; ok {
				msg[field] = val
			}
		}
		messages = append(messages, msg)
	}
	return common.ConvertFloatsToPyFormat(messages).([]map[string]interface{}), common.CodeSuccess, nil
}

func isMessageDocumentNotFound(err error) bool {
	return errors.Is(err, enginetypes.ErrDocumentNotFound)
}

func (s *MemoryService) memoryWithAccess(ctx context.Context, memoryID string, operation permission.Operation) (*entity.Memory, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := permission.NewDatabaseChecker(s.db).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindMemory, ID: memoryID}, operation); err != nil {
		return nil, err
	}
	memory, err := s.memoryDAO.GetByIDWithContext(ctx, s.db, memoryID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, permission.ErrResourceNotFound
		}
		return nil, fmt.Errorf("failed to get memory '%s': %w", memoryID, err)
	}
	return memory, nil
}

// ListMemories retrieves a paginated list of memories visible to the caller,
// then applies optional owner and business filters.
//
// Parameters:
//   - ownerIDs: Optional resource owner user IDs to filter the caller's authorized memories by
//   - memoryTypes: Array of memory type names to filter by (empty means all types)
//   - storageType: Storage type to filter by (empty means all types)
//   - keywords: Keywords to search in memory names (empty means no keyword filter)
//   - page: Page number (1-based)
//   - pageSize: Number of items per page
//   - accessUserID: Optional resource owner whose permissions must also allow access
//
// Returns:
//   - *ListMemoryResponse: Contains memory list and total count
//   - error: Error if query fails
//
// Example:
//
//	resp, err := service.ListMemories(ctx, []string{}, []string{"semantic"}, "table", "test", 1, 10, "", 0)
func (s *MemoryService) ListMemories(ctx context.Context, ownerIDs []string, memoryTypes []string, storageType string, keywords string, page int, pageSize int, accessUserID string, permissionFilter int32) (*ListMemoryResponse, error) {

	checker := permission.NewDatabaseChecker(s.db)
	scope, err := queryScopeForAccessUser(ctx, checker, permission.ScopeQuery{
		Kind:      permission.ResourceKindMemory,
		Operation: permission.OperationRead,
	}, accessUserID)
	if err != nil {
		return nil, err
	}
	if permissionFilter != 0 && permission.ResourcePermissionFilterEnabled() {
		permissionScope, filterErr := checker.QueryScope(ctx, permission.ScopeQuery{
			Kind:             permission.ResourceKindMemory,
			Operation:        permission.OperationRead,
			PermissionFilter: permissionFilter,
		})
		if filterErr != nil {
			return nil, filterErr
		}
		scope = permissionScope.Intersect(scope)
	}
	query := scope.Apply(s.db.WithContext(ctx).Model(&entity.Memory{}))
	memories, total, err := s.memoryDAO.ListByQuery(query, ownerIDs, memoryTypes, storageType, keywords, page, pageSize)
	if err != nil {
		return nil, err
	}

	refs := make([]permission.ResourceRef, 0, len(memories))
	for _, memory := range memories {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindMemory, ID: memory.ID})
	}
	accesses, err := checker.ResolveAccesses(ctx, refs)
	if err != nil {
		return nil, err
	}
	memoryList := make([]map[string]interface{}, 0, len(memories))
	modelNameCache := make(map[string]string)
	for i, m := range memories {
		ref := refs[i]
		access, ok := accesses[ref]
		if !ok {
			access, err = checker.ResolveAccess(ctx, ref)
			if err != nil {
				return nil, err
			}
		}
		resp := formatRetDataFromMemoryListItem(m)
		var createDateStr *string
		if resp.CreateTime != nil {
			createDateStr = formatDateToString(*resp.CreateTime)
		}
		nickname := ""
		if resp.OwnerName != nil {
			nickname = *resp.OwnerName
		}
		memoryMap := map[string]interface{}{
			"id":                  resp.ID,
			"user_id":             resp.UserID,
			"llm_id":              ResolveTenantModelDisplayName(ctx, s.db, resp.LLMID, resp.LLMID, modelNameCache),
			"embd_id":             ResolveTenantModelDisplayName(ctx, s.db, resp.EmbdID, resp.EmbdID, modelNameCache),
			"name":                resp.Name,
			"avatar":              resp.Avatar,
			"tenant_id":           resp.TenantID,
			"nickname":            nickname,
			"memory_type":         resp.MemoryType,
			"storage_type":        resp.StorageType,
			"permissions":         resp.Permissions,
			"operator_permission": access.PermissionMask,
			"description":         resp.Description,
			"create_time":         resp.CreateTime,
			"create_date":         createDateStr,
		}
		memoryList = append(memoryList, memoryMap)
	}

	return &ListMemoryResponse{
		MemoryList: memoryList,
		TotalCount: total,
	}, nil
}

// ResolveTenantModelDisplayName turns a tenant_model ID into
// modelName@instance@provider. rawModelID is the API-facing fallback
// stored on memory.llm_id / memory.embd_id / knowledgebase.embd_id.
func ResolveTenantModelDisplayName(ctx context.Context, db *gorm.DB, tenantModelID, rawModelID string, cache map[string]string) string {
	tenantModelID = strings.TrimSpace(tenantModelID)
	rawModelID = strings.TrimSpace(rawModelID)
	if tenantModelID == "" || strings.Contains(tenantModelID, "@") {
		return rawModelID
	}

	if displayName, ok := cache[tenantModelID]; ok {
		return displayName
	}

	displayName := rawModelID
	defer func() {
		cache[tenantModelID] = displayName
	}()

	model, err := dao.NewTenantModelDAO().GetByID(ctx, db, tenantModelID)
	if err != nil {
		return displayName
	}
	instance, err := dao.NewTenantModelInstanceDAO().GetByID(ctx, db, model.InstanceID)
	if err != nil {
		return displayName
	}
	provider, err := dao.NewTenantModelProviderDAO().GetByID(ctx, db, model.ProviderID)
	if err != nil {
		return displayName
	}

	displayName = fmt.Sprintf("%s@%s@%s", model.ModelName, instance.InstanceName, provider.ProviderName)
	return displayName
}

// GetMemoryConfig retrieves the full configuration of a memory by ID after
// verifying the caller's access.
//
// Parameters:
//   - memoryID: The ID of the memory to retrieve
//
// Returns:
//   - *CreateMemoryResponse: The memory configuration details
//   - error: Error if memory not found or access denied
//
// Example:
//
//	resp, err := service.GetMemoryConfig(ctx, "memory456")
func (s *MemoryService) GetMemoryConfig(ctx context.Context, memoryID string) (*CreateMemoryResponse, error) {
	if _, err := s.memoryWithAccess(ctx, memoryID, permission.OperationRead); err != nil {
		return nil, err
	}
	response, err := s.getMemoryConfig(ctx, memoryID)
	if err != nil {
		return nil, err
	}
	access, err := permission.NewDatabaseChecker(s.db).ResolveAccess(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindMemory,
		ID:   memoryID,
	})
	if err != nil {
		return nil, err
	}
	response.OperatorPermission = access.PermissionMask
	return s.withResolvedModelDisplayNames(ctx, response), nil
}

// getMemoryConfig retrieves the full configuration of a memory without access
// control checks or display-name reverse lookups. This is for trusted internal
// callers such as queue processing.
func (s *MemoryService) getMemoryConfig(ctx context.Context, memoryID string) (*CreateMemoryResponse, error) {
	memory, err := s.memoryDAO.GetWithOwnerNameByID(ctx, s.db, memoryID)
	if err != nil {
		return nil, fmt.Errorf("get memory %q: %w", memoryID, err)
	}
	return formatRetDataFromMemoryListItem(memory), nil
}

func (s *MemoryService) GetMemoryMessages(ctx context.Context, memoryID string, agentIDs []string, keywords string, page int, pageSize int) (map[string]interface{}, error) {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationRead)
	if err != nil {
		return nil, err
	}

	messages, err := s.listMemoryMessages(ctx, memory, agentIDs, keywords, page, pageSize)
	if err != nil {
		return nil, err
	}

	rawMessages, _ := messages["message_list"].([]map[string]interface{})
	agentNames := map[string]string{}
	tasks := map[string]map[string]interface{}{}
	if len(rawMessages) > 0 {
		agentNames, err = s.memoryMessageAgentNames(rawMessages)
		if err != nil {
			return nil, err
		}
		tasks, err = s.memoryMessageTasks(memoryID)
		if err != nil {
			return nil, err
		}
	}

	for _, message := range rawMessages {
		agentID, _ := message["agent_id"].(string)
		message["agent_name"] = "Unknown"
		if name, ok := agentNames[agentID]; ok {
			message["agent_name"] = name
		}
		message["task"] = map[string]interface{}{}
		if task, ok := tasks[memoryMessageKey(message["message_id"])]; ok {
			message["task"] = task
		}
		if extracts, ok := message["extract"].([]map[string]interface{}); ok {
			for _, extract := range extracts {
				extractAgentID, _ := extract["agent_id"].(string)
				extract["agent_name"] = "Unknown"
				if name, ok := agentNames[extractAgentID]; ok {
					extract["agent_name"] = name
				}
			}
		}
	}

	observations, err := s.listMemoryObservations(ctx, memory, 50)
	if err != nil {
		return nil, err
	}

	return common.ConvertFloatsToPyFormat(map[string]interface{}{
		"messages":      messages,
		"storage_type":  memory.StorageType,
		"observations":  observations,
		"consolidation": s.consolidationView(ctx, memory),
		"tasks":         s.memoryTaskProgress(ctx, memory),
	}).(map[string]interface{}), nil
}

// memoryTaskProgress reports extraction and consolidation tasks without a
// terminal state. Ingestion is asynchronous: the write returns before a worker
// claims the task, and during that window the memory still has no facts, so a
// client that only watches the row set concludes "settled" while the memory is
// empty. This count is what makes that window visible.
func (s *MemoryService) memoryTaskProgress(ctx context.Context, memory *entity.Memory) map[string]interface{} {
	view := map[string]interface{}{"outstanding": int64(0)}
	if s == nil || s.db == nil || memory == nil {
		return view
	}
	outstanding, err := dao.NewMemoryTaskDAO().CountOutstanding(ctx, s.db, memory.ID)
	if err != nil {
		common.Warn("memory: count outstanding tasks for " + memory.ID + ": " + err.Error())
		return view
	}
	view["outstanding"] = outstanding
	return view
}

func (s *MemoryService) listMemoryMessages(ctx context.Context, memory *entity.Memory, agentIDs []string, keywords string, page int, pageSize int) (map[string]interface{}, error) {
	if s.docEngine == nil {
		return nil, errors.New("message store is not initialized")
	}
	if page <= 0 {
		page = common.DefaultPage
	}
	if pageSize <= 0 {
		pageSize = common.DefaultPageSize
	} else if pageSize > maxMessageLimit {
		pageSize = maxMessageLimit
	}

	memoryID := memory.ID
	selectFields := memoryMessageListFields()
	filter := map[string]interface{}{
		"message_type": "raw",
	}
	if len(agentIDs) > 0 {
		filter["agent_id"] = agentIDs
	}
	if keywords = strings.TrimSpace(keywords); keywords != "" {
		filter["session_id_contains"] = keywords
	}
	filter["memory_id"] = []string{memoryID}
	indexNames := memorySearchIndexNames([]*entity.Memory{memory}, s.docEngine)

	rawReq := &enginetypes.SearchRequest{
		IndexNames:   indexNames,
		Offset:       (page - 1) * pageSize,
		Limit:        pageSize,
		SelectFields: selectFields,
		Filter:       filter,
		MatchExprs:   []interface{}{},
		OrderBy:      (&enginetypes.OrderByExpr{}).Desc("valid_at").Desc("message_id"),
	}
	rawResult, err := s.docEngine.Search(ctx, rawReq)
	if err != nil {
		return nil, err
	}

	messages := map[string]interface{}{
		"message_list": []map[string]interface{}{},
		"total_count":  int64(0),
	}
	if rawResult != nil {
		messages["total_count"] = rawResult.Total
	}
	if rawResult == nil || rawResult.Total == 0 {
		return messages, nil
	}

	rawMessages := make([]map[string]interface{}, 0, len(rawResult.Chunks))
	sourceIDs := make([]interface{}, 0, len(rawResult.Chunks))
	for _, chunk := range rawResult.Chunks {
		message := memoryMessageFromChunk(chunk, selectFields)
		decorateMemoryMessageTimes(message)
		message["extract"] = []map[string]interface{}{}
		if messageID, ok := message["message_id"]; ok {
			sourceIDs = append(sourceIDs, messageID)
		}
		rawMessages = append(rawMessages, message)
	}

	if len(sourceIDs) > 0 {
		extractReq := &enginetypes.SearchRequest{
			IndexNames:   indexNames,
			Offset:       0,
			Limit:        512,
			SelectFields: selectFields,
			Filter: map[string]interface{}{
				"memory_id": []string{memoryID},
				"source_id": sourceIDs,
				"must_not": []interface{}{
					map[string]interface{}{"message_type": []string{memoryTranscriptMessageType}},
				},
			},
			MatchExprs: []interface{}{},
			OrderBy:    (&enginetypes.OrderByExpr{}).Desc("valid_at"),
		}
		extractResult, err := s.docEngine.Search(ctx, extractReq)
		if err != nil {
			return nil, err
		}
		if extractResult != nil && extractResult.Total > 0 {
			groupedExtracts := make(map[string][]map[string]interface{})
			for _, chunk := range extractResult.Chunks {
				message := memoryMessageFromChunk(chunk, selectFields)
				decorateMemoryMessageTimes(message)
				sourceID := memoryMessageKey(message["source_id"])
				groupedExtracts[sourceID] = append(groupedExtracts[sourceID], message)
			}
			for _, extracts := range groupedExtracts {
				sortMemoryExtractMessages(extracts)
			}
			for _, message := range rawMessages {
				messageID := memoryMessageKey(message["message_id"])
				if extracts, ok := groupedExtracts[messageID]; ok {
					message["extract"] = extracts
				}
			}
		}
	}

	messages["message_list"] = rawMessages
	return messages, nil
}

func memoryMessageListFields() []string {
	return []string{
		"message_id", "message_type", "source_id", "memory_id", "user_id", "agent_id", "session_id",
		"valid_at", "invalid_at", "forget_at", "valid_at_flt", "invalid_at_flt", "status",
		"consolidated_at", "meta",
	}
}

// decorateMemoryMessageTimes adds millisecond timestamps so the client can
// render the stored wall-clock strings in the browser's timezone.
func decorateMemoryMessageTimes(message map[string]interface{}) {
	if message == nil {
		return
	}
	if ms, ok := memoryEpochMillisFromSeconds(message["valid_at_flt"]); ok {
		message["valid_at_time"] = ms
	} else if parsed, ok := memoryParseStoredTime(message["valid_at"]); ok {
		message["valid_at_time"] = parsed.UnixMilli()
	}
	if ms, ok := memoryEpochMillisFromSeconds(message["invalid_at_flt"]); ok {
		message["invalid_at_time"] = ms
	} else if text := strings.TrimSpace(memoryStringParam(message["invalid_at"])); text != "" && text != memoryOpenEndText {
		if parsed, ok := memoryParseStoredTime(text); ok {
			message["invalid_at_time"] = parsed.UnixMilli()
		}
	}
	if parsed, ok := memoryParseStoredTime(message["forget_at"]); ok {
		message["forget_at_time"] = parsed.UnixMilli()
	}
	delete(message, "valid_at_flt")
	delete(message, "invalid_at_flt")
}

func memoryEpochMillisFromSeconds(value interface{}) (int64, bool) {
	seconds := memoryFloatParam(value, 0)
	if seconds <= 0 || int64(seconds) == memoryOpenEndEpochSeconds {
		return 0, false
	}
	return int64(seconds * 1000), true
}

// memoryMessageFromChunk projects one stored row onto the list fields. The row's
// per-scheme state lives in the generic meta column; the list reports the value
// it has always reported from it and drops the raw JSON.
func memoryMessageFromChunk(chunk map[string]interface{}, fields []string) map[string]interface{} {
	message := make(map[string]interface{}, len(fields))
	for _, field := range fields {
		if value, ok := chunk[field]; ok {
			message[field] = value
		}
	}
	if raw, ok := message["meta"]; ok {
		delete(message, "meta")
		if observationID := decodeMemoryRowMeta(raw).ObservationID; observationID != "" {
			message["observation_id"] = observationID
		}
	}
	return message
}

func (s *MemoryService) memoryMessageAgentNames(messages []map[string]interface{}) (map[string]string, error) {
	agentIDSet := make(map[string]struct{})
	for _, message := range messages {
		agentID, _ := message["agent_id"].(string)
		if agentID != "" {
			agentIDSet[agentID] = struct{}{}
		}
	}
	if len(agentIDSet) == 0 {
		return map[string]string{}, nil
	}

	agentIDs := make([]string, 0, len(agentIDSet))
	for agentID := range agentIDSet {
		agentIDs = append(agentIDs, agentID)
	}

	var agents []struct {
		ID    string  `gorm:"column:id"`
		Title *string `gorm:"column:title"`
	}
	if err := s.db.Model(&entity.UserCanvas{}).Select("id, title").Where("id IN ?", agentIDs).Scan(&agents).Error; err != nil {
		return nil, err
	}
	agentNames := make(map[string]string, len(agents))
	for _, agent := range agents {
		if agent.Title != nil {
			agentNames[agent.ID] = *agent.Title
		}
	}
	return agentNames, nil
}

func (s *MemoryService) memoryMessageTasks(memoryID string) (map[string]map[string]interface{}, error) {
	var tasks []struct {
		SourceID    int64   `gorm:"column:source_id"`
		ID          string  `gorm:"column:id"`
		DocID       string  `gorm:"column:doc_id"`
		FromPage    int64   `gorm:"column:from_page"`
		Progress    float64 `gorm:"column:progress"`
		ProgressMsg *string `gorm:"column:progress_msg"`
		Digest      *string `gorm:"column:digest"`
		ChunkIDs    *string `gorm:"column:chunk_ids"`
		CreateTime  *int64  `gorm:"column:create_time"`
	}
	if err := s.db.Model(&entity.Task{}).
		Select("task.id, task.doc_id, task.from_page, task.progress, task.progress_msg, task.digest, task.chunk_ids, task.create_time, mt.source_id").
		Joins("JOIN memory_task mt ON mt.task_id = task.id AND mt.memory_id = task.doc_id").
		Where("task.doc_id = ? AND mt.kind IN ?", memoryID, []string{entity.MemoryTaskKindRaw, entity.MemoryTaskKindExtract}).
		Order("CASE WHEN mt.kind = 'extract' THEN 1 ELSE 0 END, task.id").
		Scan(&tasks).Error; err != nil {
		return nil, err
	}

	taskByMessageID := make(map[string]map[string]interface{}, len(tasks))
	for _, task := range tasks {
		if task.Digest == nil {
			continue
		}
		digest := strings.TrimSpace(*task.Digest)
		if digest != fmt.Sprint(task.SourceID) {
			continue
		}
		var progressMsg interface{}
		if task.ProgressMsg != nil {
			progressMsg = *task.ProgressMsg
		}
		var progressEvents []map[string]interface{}
		if task.ProgressMsg != nil {
			progressEvents = parseMemoryProgressEvents(*task.ProgressMsg)
		}
		var chunkIDs interface{}
		if task.ChunkIDs != nil {
			chunkIDs = *task.ChunkIDs
		}
		var createTime interface{}
		if task.CreateTime != nil {
			createTime = *task.CreateTime
		}
		taskMap := map[string]interface{}{
			"id":              task.ID,
			"doc_id":          task.DocID,
			"from_page":       task.FromPage,
			"progress":        task.Progress,
			"progress_msg":    progressMsg,
			"progress_events": progressEvents,
			"digest":          digest,
			"chunk_ids":       chunkIDs,
			"create_time":     createTime,
		}
		taskByMessageID[digest] = taskMap
	}
	return taskByMessageID, nil
}

func memoryMessageKey(value interface{}) string {
	return strings.TrimSpace(fmt.Sprint(value))
}

// sortMemoryExtractMessages orders the extracts grouped under one raw message
// by the combined key (valid_at desc, message_id asc). The engine query only
// sorts by valid_at, so facts sharing a second-granularity valid_at — the
// common case, since extraction stamps them with the conversation time — come
// back in storage order, which reshuffles whenever a document is rewritten
// (e.g. an enable/disable toggle). Two stable passes apply the tie-breaker
// ascending first, then the primary key descending.
func sortMemoryExtractMessages(extracts []map[string]interface{}) {
	sort.SliceStable(extracts, func(i, j int) bool {
		return memoryMessageIDSortKey(extracts[i]["message_id"]) < memoryMessageIDSortKey(extracts[j]["message_id"])
	})
	sort.SliceStable(extracts, func(i, j int) bool {
		return memoryValidAtSortKey(extracts[i]["valid_at"]) > memoryValidAtSortKey(extracts[j]["valid_at"])
	})
}

// memoryMessageIDSortKey renders a message_id as a number for ordering.
// Elasticsearch returns it as a JSON number and Infinity as a string, so a
// plain string comparison would order "10" before "9". Missing or unparseable
// values sort first (-1).
func memoryMessageIDSortKey(value interface{}) int64 {
	switch v := value.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case string:
		if id, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			return id
		}
	}
	return -1
}

// memoryValidAtSortKey renders valid_at as a comparable string. Timestamps
// are stored normalized as "YYYY-MM-DD HH:mm:ss", so lexicographic order is
// chronological order. Missing values become "", sorting oldest.
func memoryValidAtSortKey(value interface{}) string {
	if value == nil {
		return ""
	}
	if s, ok := value.(string); ok {
		return s
	}
	return fmt.Sprint(value)
}

// formatRetDataFromMemory converts a Memory model to CreateMemoryResponse format
// This is a utility function for formatting memory data for API responses
//
// Parameters:
//   - memory: The Memory model to format
//
// Returns:
//   - *CreateMemoryResponse: Formatted memory response with human-readable types and dates
//
// Example:
//
//	resp := formatRetDataFromMemory(memoryModel)
func formatRetDataFromMemory(memory *entity.Memory) *CreateMemoryResponse {
	memoryTypes := dao.GetMemoryTypeHuman(memory.MemoryType)

	resp := &CreateMemoryResponse{
		Memory:     *memory,
		OwnerName:  nil,
		MemoryType: memoryTypes,
	}
	return resp
}

// withResolvedModelDisplayNames restores caller-facing model references on a
// memory response. The authoritative *_id columns hold resolved tenant_model
// row IDs, so create/update/config responses need the same reverse lookup the
// list path already performs.
func (s *MemoryService) withResolvedModelDisplayNames(ctx context.Context, resp *CreateMemoryResponse) *CreateMemoryResponse {
	if resp == nil {
		return nil
	}
	cache := make(map[string]string, 2)
	resp.LLMID = ResolveTenantModelDisplayName(ctx, s.db, resp.LLMID, resp.LLMID, cache)
	resp.EmbdID = ResolveTenantModelDisplayName(ctx, s.db, resp.EmbdID, resp.EmbdID, cache)
	return resp
}

func formatDateToString(t int64) *string {
	if t == 0 {
		return nil
	}
	// Database stores timestamps in milliseconds, convert to seconds
	if t > 1e10 {
		t = t / 1000
	}
	timeObj := time.Unix(t, 0)
	s := timeObj.Format(time.RFC3339)
	return &s
}

// parseMemoryProgressEvents splits the stamped progress_msg lines into
// timestamped events so the client can render them in the browser timezone.
func parseMemoryProgressEvents(text string) []map[string]interface{} {
	events := make([]map[string]interface{}, 0)
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		event := map[string]interface{}{
			"id":         len(events) + 1,
			"ts":         int64(0),
			"event_type": 0,
			"component":  "",
			"phase":      0,
			"message":    line,
		}
		if len(line) > len(memoryTimeLayout)+1 {
			if parsed, err := time.ParseInLocation(memoryTimeLayout, line[:len(memoryTimeLayout)], time.Local); err == nil {
				event["ts"] = parsed.UnixMilli()
				event["message"] = strings.TrimSpace(line[len(memoryTimeLayout):])
			}
		}
		events = append(events, event)
	}
	return events
}

// formatRetDataFromMemoryListItem converts a MemoryListItem to CreateMemoryResponse
// This function is used for both list and detail memory responses where owner_name is from JOIN query
//
// Parameters:
//   - memory: MemoryListItem pointer with owner_name from JOIN
//
// Returns:
//   - *CreateMemoryResponse: Formatted response with owner_name populated
//
// Example:
//
//	resp := formatRetDataFromMemoryListItem(memoryItem)
func formatRetDataFromMemoryListItem(memory *entity.MemoryListItem) *CreateMemoryResponse {
	memoryTypes := dao.GetMemoryTypeHuman(memory.MemoryType)
	resp := &CreateMemoryResponse{
		Memory:     memory.Memory,
		OwnerName:  memory.OwnerName,
		MemoryType: memoryTypes,
	}
	return resp
}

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

package chunk

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"maps"
	"math"
	"slices"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/license"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/service/datasetversion"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "image/gif"
	_ "image/png"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/dao/transaction"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/engine/types"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/knowledge_compile"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/service/document"
	"ragflow/internal/service/nlp"
	"ragflow/internal/storage"
	"ragflow/internal/tokenizer"
	"ragflow/internal/utility"
)

var chunkImageLocks = struct {
	sync.Mutex
	locks map[string]*chunkImageLock
}{locks: make(map[string]*chunkImageLock)}

type chunkImageLock struct {
	mu   sync.Mutex
	refs int
}

func searchConfigMap(value interface{}) (map[string]interface{}, bool) {
	switch typed := value.(type) {
	case entity.JSONMap:
		return map[string]interface{}(typed), true
	case map[string]interface{}:
		return typed, true
	default:
		return nil, false
	}
}

// ChunkService chunk service
type ChunkService struct {
	docEngine        engine.DocEngine
	embeddingCache   *utility.EmbeddingLRU
	kbDAO            *dao.KnowledgebaseDAO
	documentDAO      *dao.DocumentDAO
	taskDAO          *dao.TaskDAO
	ingestionTaskDAO *dao.IngestionTaskDAO
	searchService    *service.SearchService

	checkDatasetAccessFunc   func(string) error
	getKnowledgebaseByIDFunc func(string) (*entity.Knowledgebase, error)
	getDocumentsByIDsFunc    func([]string) ([]*entity.Document, error)
	// startParseDocumentsFunc overrides the DSL start-parse flow. Production
	// uses service.DocumentService.StartParseDocuments; tests inject a fake
	// to avoid the MQ publisher.
	startParseDocumentsFunc func(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase, opts document.StartParseOptions) error
	// cancelIngestionTaskFunc overrides the document-parsing cancellation.
	// Production uses service.DocumentService.CancelDocParse; tests inject
	// a fake to avoid the MQ publisher.
	cancelIngestionTaskFunc func(ctx context.Context, doc *entity.Document) error
	incrementChunkStatsFunc func(string, string, int64, int64, float64) error
	decrementChunkStatsFunc func(string, string, int64, int64, float64) error
	storeChunkImageFunc     func(string, string, string, []byte, string) (string, error)
	removeChunkImageFunc    func(string, string) error
	markWikiDirtyFunc       func(tenantID, datasetID, documentID string, chunkIDs []string, sourceVersion int64)
	tokenizeFunc            func(text, language string) (string, error)
	fineGrainedTokenizeFunc func(text, language string) (string, error)
	numTokensFunc           func(string) int

	// post-process seams (shared DSL-driven Extractor/Tokenizer stage).
	postChunkFactoryFunc func(name string, params map[string]any) (runtime.Component, error)
	loadPipelineDSLFunc  func(ctx context.Context, isPipeline bool, parserID string, pipelineID, versionID *string) ([]byte, error)
	// postProcessDerivedFunc computes derived fields from the document's DSL
	// node chain; nil means use deriveFieldsFromDSL.
	postProcessDerivedFunc func(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase, language string, d, existing map[string]interface{}) error
	postChunkDirectFunc    func(ctx context.Context, req component.PostChunkDirectRequest) (map[string]any, error)
}

// NewChunkService creates chunk service
func NewChunkService() *ChunkService {
	return &ChunkService{
		docEngine:        engine.Get(),
		embeddingCache:   utility.NewEmbeddingLRU(1000), // default capacity
		kbDAO:            dao.NewKnowledgebaseDAO(),
		documentDAO:      dao.NewDocumentDAO(),
		taskDAO:          dao.NewTaskDAO(),
		ingestionTaskDAO: dao.NewIngestionTaskDAO(),
		searchService:    service.NewSearchService(),
	}
}

// RetrievalTest performs retrieval test for a given question against specified knowledge bases.
//
// Flow:
//  1. Validate kbs permissions and embedding model
//  2. Apply metadata filter if specified (auto/semi_auto uses LLM, manual uses provided conditions)
//  3. Apply cross_languages transformation if requested (translate question)
//  4. Apply keyword extraction if requested (append keywords to question)
//  5. Get rank features via LabelQuestion() - tag-based weights or pagerank_fld fallback
//  6. Call RetrievalService.Retrieval() which:
//     - Computes query embedding
//     - Performs hybrid search (text + vector) with rank features
//     - Reranks results
//     - Builds doc_aggs by aggregating chunks per document
//  7. Apply retrieval by children to group child chunks under parent chunks
func (s *ChunkService) RetrievalTest(ctx context.Context, req *service.RetrievalTestRequest) (*service.RetrievalTestResponse, error) {
	common.Info("RetrievalTest started", zap.String("userID", permission.UserIDFromContext(ctx)), zap.Any("kbID", req.Datasets), zap.String("question", req.Question))

	common.Debug(fmt.Sprintf("RetrievalTest request:\n"+
		"    kbID=%v\n"+
		"    question=%s\n"+
		"    page=%v, size=%v\n"+
		"    docIDs=%v\n"+
		"    topK=%v\n"+
		"    crossLanguages=%v\n"+
		"    searchID=%v\n"+
		"    filter=%v\n"+
		"    rerankID=%v\n"+
		"    keyword=%v\n"+
		"    similarityThreshold=%v, vectorSimilarityWeight=%v",
		req.Datasets, req.Question,
		common.PtrString(req.Page), common.PtrString(req.Size), req.DocIDs,
		common.PtrString(req.TopK), req.CrossLanguages, common.PtrString(req.SearchID),
		req.Filter,
		common.PtrString(req.RerankID),
		common.PtrString(req.Keyword),
		common.PtrString(req.SimilarityThreshold), common.PtrString(req.VectorSimilarityWeight)))

	if req.Question == "" {
		return nil, fmt.Errorf("question is required")
	}
	if len(req.Datasets) == 0 {
		return nil, fmt.Errorf("dataset_ids is required")
	}
	modelFactory := service.NewModelFactory()

	var tenantIDs []string
	var kbRecords []*entity.Knowledgebase
	for _, datasetID := range req.Datasets {
		if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{
			Kind: permission.ResourceKindDataset,
			ID:   datasetID,
		}, permission.OperationUse); err != nil {
			_, permissionErr := permissionresponse.NormalizeHidden(err)
			return nil, permissionErr
		}
		kb, err := s.getKnowledgebaseByID(ctx, datasetID)
		if err != nil {
			return nil, fmt.Errorf("failed to load dataset %s: %w", datasetID, err)
		}
		if kb == nil {
			return nil, fmt.Errorf("dataset %s not found", datasetID)
		}
		common.Debug("Found knowledge base in database",
			zap.String("datasetID", datasetID),
			zap.String("tenantID", kb.TenantID),
			zap.String("kbName", kb.Name),
			zap.String("embdID", kb.EmbdID))
		tenantIDs = append(tenantIDs, kb.TenantID)
		kbRecords = append(kbRecords, kb)
	}

	// Check if all kbs resolve to the same base embedding model
	if len(kbRecords) > 1 {
		embdNames := transaction.NewEmbeddingBaseNameResolver(dao.NewKnowledgebaseDAO().EmbeddingBaseName)
		firstEmbeddingKey := knowledgebaseEmbeddingKey(ctx, dao.DB, kbRecords[0], tenantIDs[0], embdNames)
		for i := 1; i < len(kbRecords); i++ {
			if knowledgebaseEmbeddingKey(ctx, dao.DB, kbRecords[i], tenantIDs[i], embdNames) != firstEmbeddingKey {
				return nil, fmt.Errorf("cannot retrieve across datasets with different embedding models")
			}
		}
	}

	// Determine meta_data_filter
	var chatID string
	var filterChatRef *service.ChatModelRef
	// Filled by the search_id block below, then used to resolve retrieval
	// parameters.
	var searchConfig map[string]interface{}
	var searchTenantID string
	filter := req.Filter
	rerankID := req.RerankID
	// tenant_rerank_id is still accepted from older callers; the authoritative
	// rerank_id wins whenever both are present.
	tenantRerankID := req.TenantRerankID
	rerankCandidatesCount := 64
	if req.RerankCandidatesCount != nil {
		rerankCandidatesCount = *req.RerankCandidatesCount
	}

	if req.SearchID != nil && *req.SearchID != "" {
		// If search_id is set, get meta_data_filter and chat_id from search_config
		if s.searchService == nil {
			return nil, fmt.Errorf("search service not configured")
		}
		executionCtx, searchDetail, err := s.searchService.ResolveExecution(ctx, *req.SearchID)
		if err != nil {
			return nil, fmt.Errorf("failed to get search app %s: %w", *req.SearchID, err)
		}
		ctx = executionCtx
		if cfg, ok := searchConfigMap(searchDetail["search_config"]); ok && cfg != nil {
			searchConfig = cfg
			searchTenantID, _ = searchDetail["tenant_id"].(string)
			if req.RerankCandidatesCount == nil || *req.RerankCandidatesCount == 0 {
				rerankCandidatesCount = 100
				if configuredRerankCandidatesCount, ok := common.GetInt(searchConfig["rerank_candidates_count"]); ok {
					rerankCandidatesCount = configuredRerankCandidatesCount
				}
			}
			if searchMetaFilter, ok := searchConfigMap(searchConfig["meta_data_filter"]); ok {
				filter = searchMetaFilter
			}
			if rerankID == nil || strings.TrimSpace(*rerankID) == "" {
				if configuredRerankID, ok := searchConfig["rerank_id"].(string); ok && strings.TrimSpace(configuredRerankID) != "" {
					rerankID = &configuredRerankID
				}
			}
			if tenantRerankID == nil || strings.TrimSpace(*tenantRerankID) == "" {
				if configuredTenantRerankID, ok := searchConfig["tenant_rerank_id"].(string); ok && strings.TrimSpace(configuredTenantRerankID) != "" {
					tenantRerankID = &configuredTenantRerankID
				}
			}
			chatID, _ = searchConfig["chat_id"].(string)
		} else {
			common.Warn("No search_config found in search detail", zap.String("searchID", *req.SearchID))
		}
	}

	// If meta_data_filter method is auto/semi_auto, resolve the chat model
	// reference for the filter's LLM call (gp- group failover applies).
	if filter != nil {
		method, _ := filter["method"].(string)
		if method == "auto" || method == "semi_auto" {
			filterChatRef = &service.ChatModelRef{TenantID: tenantIDs[0], Ref: strings.TrimSpace(chatID), Factory: modelFactory}
		}
	}
	var getErr error

	// Apply meta_data_filter to get filtered doc_ids (filter by metadata before retrieval)
	candidateDocIDs, datasetProductIDs := nlp.SplitRetrievalDocIDs([]string(req.Datasets), req.DocIDs)
	docIDs, getErr := service.ListReadableDocumentIDs(ctx, []string(req.Datasets), candidateDocIDs)
	if getErr != nil {
		return nil, fmt.Errorf("failed to resolve readable documents: %w", getErr)
	}
	if len(docIDs) == 0 && len(datasetProductIDs) == 0 {
		emptyLabels := map[string]float64{}
		return &service.RetrievalTestResponse{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Labels: &emptyLabels, Total: 0}, nil
	}
	if filter != nil && len(docIDs) > 0 {
		// The metadata store is read lazily, and a failed read must not silently
		// drop the filter: the user's conditions would then be ignored and the
		// search could return the documents they explicitly excluded.
		common.Info("metadata filter conditions", zap.Any("filter", filter))
		datasetIDs := []string(req.Datasets)
		filteredDocIDs, filterErr := service.ApplyMetaDataFilterWithLoader(ctx, filter,
			service.NewMetadataService().Loader(datasetIDs),
			req.Question, filterChatRef, docIDs, datasetIDs)
		if filterErr != nil {
			return nil, fmt.Errorf("failed to load document metadata: %w", filterErr)
		}
		// nil means no metadata narrowing: search the caller's scope
		// unfiltered rather than scoping to nothing.
		if filteredDocIDs != nil {
			docIDs = filteredDocIDs
		}
		common.Info("metadata filter result", zap.Strings("docIDs", docIDs))
	}
	for _, datasetProductID := range datasetProductIDs {
		docIDs = append(docIDs, datasetProductID)
	}
	if len(docIDs) == 0 {
		emptyLabels := map[string]float64{}
		return &service.RetrievalTestResponse{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Labels: &emptyLabels, Total: 0}, nil
	}

	// Apply cross_languages and keyword extraction with the tenant default
	// chat model (gp- group failover applies to both LLM calls).
	modifiedQuestion := req.Question
	auxChatRef := &service.ChatModelRef{TenantID: tenantIDs[0], Factory: modelFactory}

	// Apply cross_languages on the question (translate question)
	if len(req.CrossLanguages) > 0 {
		translated, err := service.CrossLanguages(ctx, tenantIDs[0], "", req.Question, req.CrossLanguages)
		if err != nil {
			common.Warn("Failed to translate question", zap.Error(err))
		} else {
			modifiedQuestion = translated
		}
	}

	// Apply keyword extraction on the question (append keywords to question)
	if req.Keyword != nil && *req.Keyword {
		var extractedKeywords string
		if err := auxChatRef.Invoke(ctx, func(ctx context.Context, chatModel *models.ChatModel) error {
			kw, kwErr := service.KeywordExtraction(ctx, chatModel, modifiedQuestion, 3)
			extractedKeywords = kw
			return kwErr
		}); err != nil {
			common.Warn("Failed to extract keywords from question", zap.Error(err))
		} else {
			modifiedQuestion = service.AppendKeywords(modifiedQuestion, extractedKeywords)
		}
	}

	if modifiedQuestion != req.Question {
		common.Info("Modified question after transformations",
			zap.String("originalQuestion", req.Question),
			zap.String("modifiedQuestion", modifiedQuestion),
			zap.Strings("crossLanguages", req.CrossLanguages),
			zap.Bool("keywordExtraction", req.Keyword != nil && *req.Keyword))
	}

	// Get tag-based rank features via LabelQuestion. The result is logged inside
	// LabelQuestion (info on match, debug when skipped), so no log here.
	metadataSvc := service.NewMetadataService()
	labels := metadataSvc.LabelQuestion(ctx, modifiedQuestion, kbRecords)

	// Resolved here because search_config is only known after the search_id
	// block above.
	similarityThreshold, vectorSimilarityWeight, topK := resolveSearchbotRetrievalParams(req, searchConfig)

	// Effective embedding and rerank references. The group failover keys on
	// these; an empty reference (tenant default fallback) stays single-attempt.
	embdRef := kbRecords[0].EmbdID
	rerankField := "rerank_id"
	selectedRerankID := rerankID
	if selectedRerankID == nil || strings.TrimSpace(*selectedRerankID) == "" {
		if tenantRerankID != nil && strings.TrimSpace(*tenantRerankID) != "" {
			selectedRerankID = tenantRerankID
			rerankField = "tenant_rerank_id"
		}
	}
	var rerankRef string
	rerankTenantID := tenantIDs[0]
	var usesSavedRerank bool
	if selectedRerankID != nil && *selectedRerankID != "" {
		rerankRef = *selectedRerankID
		// AskService may already have copied the saved reference into the request.
		if saved, ok := searchConfig[rerankField].(string); ok && strings.TrimSpace(saved) == strings.TrimSpace(rerankRef) {
			usesSavedRerank = true
			rerankTenantID = strings.TrimSpace(searchTenantID)
		}
	}

	// Each gp- group gets its own failover layer: an embedding failure flips
	// and cascades the embedding group, a rerank failure flips and cascades the
	// rerank group. The pipeline is read-only, so replay is safe.
	targets := nlp.RetrievalFailoverTargets(embdRef, rerankRef, tenantIDs[0], rerankTenantID)

	resolveEmbedding := func(ctx context.Context) (*models.EmbeddingModel, error) {
		var embeddingModel *models.EmbeddingModel
		var resolveErr error
		if kbRecords[0].EmbdID != "" {
			embeddingModel, resolveErr = modelFactory.NewEmbeddingModel(permission.WithTenantID(ctx, tenantIDs[0]), kbRecords[0].EmbdID)
			if resolveErr != nil {
				return nil, fmt.Errorf("failed to get embedding model by embd_id: %w", resolveErr)
			}
		} else {
			embeddingModel, resolveErr = modelFactory.NewDefaultEmbeddingModel(permission.WithTenantID(ctx, tenantIDs[0]))
			if resolveErr != nil {
				return nil, fmt.Errorf("failed to get tenant default embedding model: %w", resolveErr)
			}
		}
		if embeddingModel == nil {
			return nil, fmt.Errorf("no embedding model found for tenant %s", tenantIDs[0])
		}
		modelName := ""
		if info := embeddingModel.Info(); info != nil {
			modelName = info.Name
		}
		common.Info("Fetched embedding model for retrieval",
			zap.String("tenantID", tenantIDs[0]),
			zap.String("modelName", modelName))
		return embeddingModel, nil
	}

	resolveRerank := func(ctx context.Context) (*models.RerankModel, error) {
		if rerankRef == "" {
			return nil, nil
		}
		rerankCtx := permission.WithTenantID(ctx, rerankTenantID)
		if usesSavedRerank {
			if rerankTenantID == "" {
				return nil, fmt.Errorf("search %s has no tenant", *req.SearchID)
			}
			rerankCtx = permission.WithIdentity(ctx, permission.UserIDFromContext(ctx), rerankTenantID)
		}
		rerankModel, resolveErr := modelFactory.NewRerankModel(rerankCtx, rerankRef)
		if resolveErr != nil {
			return nil, fmt.Errorf("failed to get rerank model by %s: %w", rerankField, resolveErr)
		}
		return rerankModel, nil
	}

	runRetrieval := func(ctx context.Context, embeddingModel *models.EmbeddingModel, rerankModel *models.RerankModel) (*service.RetrievalTestResponse, error) {
		retrievalReq := &nlp.RetrievalRequest{
			TenantIDs:                  tenantIDs,
			Question:                   modifiedQuestion,
			KbIDs:                      []string(req.Datasets),
			DocIDs:                     docIDs,
			DocumentPermissionsChecked: true,
			Page:                       common.CoalesceInt(req.Page, common.DefaultPage),
			PageSize:                   common.CoalesceInt(req.Size, common.DefaultPageSize),
			RerankCandidatesCount:      &rerankCandidatesCount,
			KNNTopK:                    &topK,
			SimilarityThreshold:        &similarityThreshold,
			VectorSimilarityWeight:     &vectorSimilarityWeight,
			RerankModel:                rerankModel,
			RankFeature:                &labels,
			EmbeddingModel:             embeddingModel,
			Highlight:                  req.Highlight,
			Language:                   entity.KnowledgebasesLanguage(kbRecords),
		}

		retrievalResult, retrievalErr := nlp.NewRetrievalService(s.docEngine, s.documentDAO).Retrieval(ctx, retrievalReq)
		if retrievalErr != nil {
			return nil, fmt.Errorf("retrieval search failed: %w", retrievalErr)
		}

		filteredChunks := retrievalResult.Chunks

		// Apply retrieval_by_children - aggregate child chunks into parent chunks
		filteredChunks = nlp.RetrievalByChildren(filteredChunks, tenantIDs, s.docEngine, ctx)

		if engine.Type(s.docEngine) == engine.EngineOpenGauss {
			kbinfos := map[string]any{"chunks": filteredChunks}
			if _, err := service.HydrateChunkVectors(ctx, kbinfos, tenantIDs, req.Datasets, retrievalResult.VectorDimension, s.docEngine); err != nil {
				common.Warn("hydrate retrieval vectors failed", zap.Error(err))
			}
		} else {
			hydrateChunkVectors(ctx, s.docEngine, filteredChunks, req.Datasets, tenantIDs)
		}

		common.Info("RetrievalTest completed", zap.String("userID", permission.UserIDFromContext(ctx)), zap.Any("kbID", req.Datasets), zap.String("question", req.Question), zap.Int64("chunkCount", int64(len(filteredChunks))))

		return &service.RetrievalTestResponse{
			Chunks:  filteredChunks,
			DocAggs: retrievalResult.DocAggs,
			Labels:  &labels,
			Total:   retrievalResult.Total,
		}, nil
	}

	if len(targets) == 0 {
		embeddingModel, resolveErr := resolveEmbedding(ctx)
		if resolveErr != nil {
			return nil, resolveErr
		}
		rerankModel, resolveErr := resolveRerank(ctx)
		if resolveErr != nil {
			return nil, resolveErr
		}
		return runRetrieval(ctx, embeddingModel, rerankModel)
	}

	resolveModels := func(ctx context.Context) (*nlp.RetrievalModels, error) {
		embeddingModel, resolveErr := resolveEmbedding(ctx)
		if resolveErr != nil {
			return nil, resolveErr
		}
		rerankModel, resolveErr := resolveRerank(ctx)
		if resolveErr != nil {
			return nil, resolveErr
		}
		return &nlp.RetrievalModels{Embedding: embeddingModel, Rerank: rerankModel}, nil
	}
	var result *service.RetrievalTestResponse
	ferr := nlp.InvokeRetrievalWithFailover(ctx, dao.DB, targets, resolveModels,
		func(ctx context.Context, resolved *nlp.RetrievalModels) error {
			resp, invErr := runRetrieval(ctx, resolved.Embedding, resolved.Rerank)
			if invErr != nil {
				return invErr
			}
			result = resp
			return nil
		})
	if ferr != nil {
		return nil, ferr
	}
	return result, nil
}

// Endpoint defaults for the searchbot retrieval_test path, used when neither
// the request nor the saved search_config provides a value.
const (
	searchbotDefaultSimilarityThreshold    = 0.0
	searchbotDefaultVectorSimilarityWeight = 0.3
	searchbotDefaultTopK                   = 1024
)

// resolveSearchbotRetrievalParams resolves similarity_threshold,
// vector_similarity_weight and top_k from the request, falling back to the
// search app's saved search_config and then to the endpoint defaults. A nil
// pointer means the field was omitted, so an explicit zero is kept — it is how
// a caller disables the threshold floor or selects a zero vector weight.
// searchConfig may be nil.
//
// vector_similarity_weight also derives from keywords_similarity_weight
// (vector = 1 - keywords) when the config carries only the keyword form.
func resolveSearchbotRetrievalParams(req *service.RetrievalTestRequest, searchConfig map[string]interface{}) (similarityThreshold, vectorSimilarityWeight float64, topK int) {
	similarityThreshold = searchbotDefaultSimilarityThreshold
	if req.SimilarityThreshold != nil {
		similarityThreshold = *req.SimilarityThreshold
	} else if configured, ok := common.ToFloat(searchConfig["similarity_threshold"]); ok {
		similarityThreshold = configured
	}

	vectorSimilarityWeight = searchbotDefaultVectorSimilarityWeight
	if req.VectorSimilarityWeight != nil {
		vectorSimilarityWeight = *req.VectorSimilarityWeight
	} else if configured, ok := common.ToFloat(searchConfig["vector_similarity_weight"]); ok {
		vectorSimilarityWeight = configured
	} else if keywords, ok := common.ToFloat(searchConfig["keywords_similarity_weight"]); ok {
		vectorSimilarityWeight = 1 - keywords
	}

	topK = searchbotDefaultTopK
	if req.TopK != nil {
		topK = *req.TopK
	} else if configured, ok := common.GetInt(searchConfig["top_k"]); ok {
		topK = configured
	}
	return similarityThreshold, vectorSimilarityWeight, topK
}

// knowledgebaseEmbeddingKey groups datasets by their resolved base embedding
// model name (e.g. "BAAI/bge-m3") so datasets pointing at the same model
// through different provider instances or storage forms (tenant_model id vs
// legacy composite name) retrieve together.
func knowledgebaseEmbeddingKey(ctx context.Context, db *gorm.DB, kb *entity.Knowledgebase, tenantID string, names *transaction.EmbeddingBaseNameResolver) string {
	if strings.TrimSpace(kb.EmbdID) == "" {
		return fmt.Sprintf("default:%s", tenantID)
	}
	return "embd:" + names.Resolve(ctx, db, kb)
}

// hydrateChunkVectors replaces zero (placeholder) vectors in chunks with real
// vectors fetched from the engine.  Infinity and OceanBase already ship real
// vectors with chunks, so this is a no-op for those engines; for ES it queries
// the engine by chunk ID list.  No if/else on engine type — just replaces
// whatever is missing or zero.
func hydrateChunkVectors(ctx context.Context, engine engine.DocEngine, chunks []map[string]interface{}, kbIDs []string, tenantIDs []string) {
	if len(chunks) == 0 {
		return
	}

	// Collect chunk IDs whose vectors are missing or all-zero.
	var missingIDs []string
	missingIdx := make(map[string]int)
	for i, ck := range chunks {
		id, _ := ck["id"].(string)
		if id == "" {
			continue
		}
		v, _ := ck["vector"].([]float64)
		if len(v) == 0 || common.IsZeroVector(v) {
			missingIDs = append(missingIDs, id)
			missingIdx[id] = i
		}
	}
	if len(missingIDs) == 0 {
		return
	}

	dim := 0
	for _, ck := range chunks {
		if v, _ := ck["vector"].([]float64); len(v) > 0 {
			dim = len(v)
			break
		}
	}
	if dim == 0 {
		return
	}

	vectors := FetchChunkVectors(ctx, engine, missingIDs, tenantIDs, kbIDs, dim)
	for id, v := range vectors {
		if idx, ok := missingIdx[id]; ok && !common.IsZeroVector(v) {
			chunks[idx]["vector"] = v
		}
	}
}

// Get retrieves a chunk by ID
func (s *ChunkService) Get(ctx context.Context, req *service.GetChunkRequest) (*service.GetChunkResponse, error) {
	if s.docEngine == nil {
		return nil, fmt.Errorf("doc engine not initialized")
	}

	if req.ChunkID == "" {
		return nil, fmt.Errorf("chunk_id is required")
	}

	kb, err := s.getAccessibleKnowledgebase(ctx, req.DatasetID, permission.OperationRead)
	if err != nil {
		return nil, err
	}
	targetTenantID := kb.TenantID

	// Verify the document belongs to the requested dataset.
	doc, err := dao.NewDocumentDAO().GetByID(ctx, dao.DB, req.DocumentID)
	if err != nil || doc == nil {
		return nil, fmt.Errorf("document not found")
	}
	if doc.KbID != req.DatasetID {
		return nil, fmt.Errorf("document does not belong to this dataset")
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: doc.ID}, permission.OperationRead); err != nil {
		return nil, err
	}

	// The lookup stays inside the dataset named in the route, and the row must
	// resolve to the document named in the route: a chunk id alone is not
	// authority to read another dataset's (or another document's) chunk.
	indexName := fmt.Sprintf("ragflow_%s", targetTenantID)
	rawChunk, err := s.docEngine.GetChunk(ctx, indexName, req.ChunkID, []string{req.DatasetID})
	if err != nil {
		// A transient engine failure (e.g. ES no_shard_available) is a server
		// fault, not a missing resource. Keep it uncoded so the handler still
		// maps it to 500 and monitoring can see the outage.
		return nil, err
	}
	chunk, ok := rawChunk.(map[string]interface{})
	if !ok || chunk == nil {
		return nil, chunkNotFoundError{message: "chunk not found"}
	}
	if documentID, _ := chunk["doc_id"].(string); documentID != req.DocumentID {
		return nil, chunkNotFoundError{message: "chunk not found"}
	}
	if !utility.IsEmpty(chunk["compile_kwd"]) {
		return nil, chunkNotFoundError{message: "chunk not found"}
	}

	// Return the stored row without tokenized/vector runtime fields.
	result := make(map[string]interface{}, len(chunk))
	for k, v := range chunk {
		if isChunkRuntimeField(k) {
			continue
		}
		if k == "extra" && v != nil {
			v = types.StripChunkEmbeddingInput(v)
			if v == nil {
				continue
			}
		}
		result[k] = v
	}
	// The body has two spellings, and a row can carry both with different values
	// once anything rewrote only one of them. The editor feeds this response
	// straight into its form and submits every field back, and its payload
	// builder prefers `content` over `content_with_weight` - so handing back a
	// second copy of the text makes the edit revert itself, without even opening
	// a version, because the stored text then already matches. Only the live
	// field is named; a row that has nothing but `content` keeps it, since that
	// is the only text it has.
	if _, ok := result["content_with_weight"]; ok {
		delete(result, "content")
	}
	entity.ProjectChunkImageRefs(result)
	return &service.GetChunkResponse{Chunk: result}, nil
}

// isChunkRuntimeField identifies internal fields omitted from chunk responses.
// The _vec suffix is anchored at the end; token field names use substring matches.
func isChunkRuntimeField(name string) bool {
	return strings.HasSuffix(name, "_vec") ||
		strings.Contains(name, "_sm_") ||
		strings.Contains(name, "_tks") ||
		strings.Contains(name, "_ltks")
}

const (
	docStopParsingInvalidStateMessage   = "Can't stop parsing document that has not started or already completed"
	docStopParsingInvalidStateErrorCode = "DOC_STOP_PARSING_INVALID_STATE"
)

func (s *ChunkService) cancelAllTasksOfDoc(ctx context.Context, doc *entity.Document) error {
	cancel := s.cancelIngestionTaskFunc
	if cancel == nil {
		cancel = document.NewDocumentService().CancelDocParse
	}
	return cancel(ctx, doc)
}

func (s *ChunkService) StopParsing(ctx context.Context, datasetID string, req service.StopParsingRequest) (*service.StopParsingResponse, common.ErrorCode, error) {
	if len(req.DocumentIDs) == 0 {
		return nil, common.CodeDataError, fmt.Errorf("`document_ids` is required")
	}

	_, err := s.getKnowledgebaseByID(ctx, datasetID)
	if err != nil {
		return nil, common.CodeDataError, fmt.Errorf("you don't own the dataset %s", datasetID)
	}

	docIDs, duplicateMessages := service.CheckDuplicateIDs(req.DocumentIDs, "document")
	docs := make([]*entity.Document, 0, len(docIDs))
	for _, docID := range docIDs {
		doc, err := s.documentDAO.GetByDocumentIDAndDatasetID(ctx, dao.DB, docID, datasetID)
		if err != nil || doc == nil {
			return nil, common.CodeDataError, fmt.Errorf("you don't own the document %s", docID)
		}
		if err := service.CheckDocumentWrite(ctx, docID, datasetID, permission.OperationRun, ""); err != nil {
			code, permissionErr := permissionresponse.Normalize(err)
			return nil, code, permissionErr
		}
		docs = append(docs, doc)
	}
	successCount := 0

	for _, doc := range docs {
		if err = s.cancelAllTasksOfDoc(ctx, doc); err != nil {
			if errors.Is(err, document.ErrParseNotRunning) {
				return &service.StopParsingResponse{
					Data: map[string]interface{}{"error_code": docStopParsingInvalidStateErrorCode},
				}, common.CodeDataError, fmt.Errorf("%s", docStopParsingInvalidStateMessage)
			}
			return nil, common.CodeServerError, err
		}
		// CancelDocParse (inside cancelAllTasksOfDoc) already issues
		// RequestStop (STOPPING). Defer destruction (chunk deletion, counter
		// reset) until the worker detects STOPPING and reaches a terminal state.

		successCount++
	}

	if len(duplicateMessages) > 0 {
		if successCount > 0 {
			return &service.StopParsingResponse{
				Message: fmt.Sprintf("Partially stopped %d documents with %d errors", successCount, len(duplicateMessages)),
				Data: map[string]interface{}{
					"success_count": successCount,
					"errors":        duplicateMessages,
				},
			}, common.CodeSuccess, nil
		}
		return nil, common.CodeDataError, fmt.Errorf("%s", strings.Join(duplicateMessages, ";"))
	}

	return nil, common.CodeSuccess, nil
}

func checkDuplicateIDs(documentIDs []string, idTypes string) ([]string, []string) {
	idCount := make(map[string]int, len(documentIDs))
	duplicateMessages := make([]string, 0)
	uniqueDocIDs := make([]string, 0, len(documentIDs))

	for _, id := range documentIDs {
		idCount[id]++
	}
	for id, count := range idCount {
		if count > 1 {
			duplicateMessages = append(duplicateMessages, fmt.Sprintf("Duplicate %s ids: %s ", idTypes, id))
		}
		uniqueDocIDs = append(uniqueDocIDs, id)
	}
	return uniqueDocIDs, duplicateMessages
}

func (s *ChunkService) checkDatasetAccess(ctx context.Context, datasetID string, operation permission.Operation) error {
	if s.checkDatasetAccessFunc != nil {
		return s.checkDatasetAccessFunc(datasetID)
	}
	return permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, operation)
}

func (s *ChunkService) getKnowledgebaseByID(ctx context.Context, datasetID string) (*entity.Knowledgebase, error) {
	if s.getKnowledgebaseByIDFunc != nil {
		return s.getKnowledgebaseByIDFunc(datasetID)
	}
	return s.kbDAO.GetByID(ctx, dao.DB, datasetID)
}

func (s *ChunkService) getAccessibleKnowledgebase(ctx context.Context, datasetID string, operation permission.Operation) (*entity.Knowledgebase, error) {
	if err := s.checkDatasetAccess(ctx, datasetID, operation); err != nil {
		return nil, err
	}
	kb, err := s.getKnowledgebaseByID(ctx, datasetID)
	if err != nil || kb == nil {
		return nil, fmt.Errorf("knowledge base not found")
	}
	return kb, nil
}

func (s *ChunkService) getDocumentsByIDs(ctx context.Context, docIDs []string) ([]*entity.Document, error) {
	if s.getDocumentsByIDsFunc != nil {
		return s.getDocumentsByIDsFunc(docIDs)
	}
	return s.documentDAO.GetByIDs(ctx, dao.DB, docIDs)
}

func (s *ChunkService) Parse(ctx context.Context, datasetID string, req *service.ParseFileRequest) (map[string]interface{}, common.ErrorCode, error) {
	if req == nil || len(req.DocumentIDs) == 0 {
		return nil, common.CodeDataError, fmt.Errorf("`document_ids` is required")
	}

	kb, err := s.getKnowledgebaseByID(ctx, datasetID)
	if err != nil || kb == nil {
		return nil, common.CodeDataError, fmt.Errorf("dataset not found")
	}

	docIDs, duplicateMessages := checkDuplicateIDs(req.DocumentIDs, "document")
	notFound := make([]string, 0)

	docs, err := s.getDocumentsByIDs(ctx, docIDs)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	docByID := make(map[string]*entity.Document, len(docs))
	for _, doc := range docs {
		docByID[doc.ID] = doc
	}
	for _, docID := range docIDs {
		doc := docByID[docID]
		if doc == nil || doc.KbID != datasetID {
			notFound = append(notFound, docID)
			continue
		}
		if err := service.CheckDocumentWrite(ctx, docID, datasetID, permission.OperationRun, ""); err != nil {
			code, permissionErr := permissionresponse.Normalize(err)
			return nil, code, permissionErr
		}
	}
	if len(notFound) > 0 {
		return nil, common.CodeDataError, fmt.Errorf("documents not found: %v", notFound)
	}
	for _, docID := range docIDs {
		if err := document.RequireDocumentParserFeature(ctx, docByID[docID]); err != nil {
			if errors.Is(err, license.ErrFeatureDisabled) {
				return nil, common.CodeForbidden, err
			}
			return nil, common.CodeServerError, err
		}
	}

	// Batch pre-check: refuse the whole request if any document's ingestion
	// task is non-terminal (RUNNING/STOPPING), so we never partially clean.
	if err = (document.NewDocumentService().AssertIngestionTasksTerminal(ctx, docIDs)); err != nil {
		return nil, common.CodeDataError, err
	}

	startParse := s.startParseDocumentsFunc
	if startParse == nil {
		docSvc := document.NewDocumentService()
		startParse = docSvc.StartParseDocuments
	}

	successCount := 0

	for _, docID := range docIDs {
		doc := docByID[docID]
		if err = startParse(ctx, doc, kb, document.StartParseOptions{
			RerunWithDelete:         true,
			ContinueOnRequestCancel: true,
		}); err != nil {
			if errors.Is(err, license.ErrFeatureDisabled) {
				return nil, common.CodeForbidden, err
			}
			return nil, common.CodeServerError, err
		}
		successCount++
	}

	// A parse request rewrites the document's chunks, but its version is recorded
	// when the pipeline finishes writing them, not here: a version is a restore
	// anchor, and one taken now would precede every chunk it claims to describe.
	// See PipelineExecutor.recordParseVersion.

	if len(duplicateMessages) > 0 {
		if successCount > 0 {
			return map[string]interface{}{
				"success_count": successCount,
				"errors":        duplicateMessages,
			}, common.CodeSuccess, fmt.Errorf("partially parsed %d documents with %d errors", successCount, len(duplicateMessages))
		}
		return nil, common.CodeDataError, fmt.Errorf("%s", strings.Join(duplicateMessages, ";"))
	}
	return nil, common.CodeSuccess, nil
}

// List retrieves chunks for a document
func (s *ChunkService) List(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error) {
	if s.docEngine == nil {
		return nil, fmt.Errorf("doc engine not initialized")
	}

	if req.DocID == "" {
		return nil, fmt.Errorf("doc_id is required")
	}

	// Get document to find its tenant
	docDAO := dao.NewDocumentDAO()
	doc, err := docDAO.GetByID(ctx, dao.DB, req.DocID)
	if err != nil || doc == nil {
		return nil, fmt.Errorf("document not found")
	}
	if req.DatasetID != "" && doc.KbID != req.DatasetID {
		return nil, fmt.Errorf("document not found")
	}

	kb, err := s.getAccessibleKnowledgebase(ctx, doc.KbID, permission.OperationRead)
	if err != nil {
		return nil, err
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: doc.ID}, permission.OperationRead); err != nil {
		return nil, err
	}
	targetTenantID := kb.TenantID

	indexName := fmt.Sprintf("ragflow_%s", targetTenantID)

	page := common.CoalesceInt(req.Page, common.DefaultPage)
	size := common.CoalesceInt(req.Size, common.DefaultPageSize)
	keywords := strings.TrimSpace(req.Keywords)
	var orderBy *types.OrderByExpr
	matchExprs := make([]interface{}, 0, 1)
	if keywords == "" {
		orderBy = (&types.OrderByExpr{}).
			Asc("chunk_order_int").
			Asc("page_num_int").
			Asc("top_int").
			Desc("create_timestamp_flt")
	} else {
		queryBuilder := nlp.GetQueryBuilder()
		if queryBuilder == nil {
			queryBuilder = nlp.NewQueryBuilder()
		}
		minMatch := 0.3
		if engine.Type(s.docEngine) == engine.EngineInfinity {
			// Infinity counts synonyms and field expansions as separate clauses.
			// A keyword in any searchable field is enough to list the chunk.
			minMatch = 0
		}
		if matchText, _ := queryBuilder.Question(keywords, "", minMatch, datasetLanguageOf(kb)); matchText != nil {
			matchExprs = append(matchExprs, matchText)
		}
	}

	// An unusable prefix matches nothing. Ignoring it would answer with the whole
	// document, which reads as a successful search.
	rawPrefix := strings.TrimSpace(req.ChunkIDPrefix)
	prefix := service.NormalizeChunkIDPrefix(rawPrefix)
	invalidPrefix := rawPrefix != "" && prefix == ""

	// Build search request - same as retrieval test but filtered by doc_id.
	// KbIDs is pinned to the document's own dataset: searching every KB of the
	// tenant also returned rows whose KB context is a different dataset (chunks
	// carry img_id "<kb_id>-<chunk_id>"), so a document of dataset A could list
	// dataset B's chunks.
	searchReq := &types.SearchRequest{
		IndexNames:         []string{indexName},
		MatchExprs:         matchExprs,
		KbIDs:              []string{doc.KbID},
		Offset:             (page - 1) * size,
		Limit:              size,
		OrderBy:            orderBy,
		IncludeUnavailable: req.AvailableInt == nil,
		SelectFields: []string{
			"id",
			"content_with_weight",
			"img_id",
			"mom_id",
			"extra",
			"position_int",
			// Read back only to emit the `available` boolean.
			"available_int",
			// Call for the ES field names: Elasticsearch does not translate
			// SelectFields (see elasticsearch/chunk.go), while Infinity's
			// convertSelectFields maps these names onto its own docnm /
			// important_keywords / questions columns. Asking for the Python-style
			// aliases here returned no document name at all on ES.
			"docnm_kwd",
			"important_kwd",
			"question_kwd",
			"entities_kwd",
			"entity_kwd",
			"entity_type_kwd",
			"from_entity_kwd",
			"name_kwd",
			"raptor_kwd",
			"removed_kwd",
			"source_id",
			"tag_kwd",
			"to_entity_kwd",
			"toc_kwd",
			"doc_type_kwd",
		},
		Filter: map[string]interface{}{
			"doc_id":   req.DocID,
			"must_not": map[string]interface{}{"exists": "compile_kwd"},
		},
	}
	if len(req.ChunkIDs) > 0 {
		searchReq.Filter["id"] = req.ChunkIDs
	}
	// Only the engine can match a prefix before the page window is cut. The filter
	// keeps the list shape, so the one prefix stays a degenerate list.
	if prefix != "" {
		searchReq.Filter["id_prefix"] = []string{prefix}
	}

	// Add available_int filter if specified
	if req.AvailableInt != nil {
		searchReq.Filter["available_int"] = *req.AvailableInt
	}

	// Execute search through unified engine interface. An unusable prefix is
	// answered as the empty set without asking the engine.
	var searchResp *types.SearchResult
	if invalidPrefix {
		searchResp = &types.SearchResult{}
	} else {
		var searchErr error
		searchResp, searchErr = s.docEngine.Search(ctx, searchReq)
		if searchErr != nil {
			return nil, fmt.Errorf("search failed: %w", searchErr)
		}
	}

	chunks := make([]map[string]interface{}, 0, len(searchResp.Chunks))
	for _, chunk := range searchResp.Chunks {
		// Inline formatChunkForList
		result := make(map[string]interface{})
		// `available`: available_int=0 → false, missing → true; the frontend uses
		// it to render disabled chunks, incl. parent rows.
		availableInt := 1
		if stored, ok := common.GetInt(chunk["available_int"]); ok {
			availableInt = stored
		}
		result["available"] = availableInt != 0
		if refs, id := entity.StoredChunkImages(chunk); id != "" {
			result["source_image_id"] = id
			result["mom_id"] = common.FirstEngineString(chunk["mom_id"])
		} else if len(refs) > 0 {
			result[entity.ChunkImageRefsKey] = refs
		}
		skipFields := map[string]bool{
			"_id": true, "authors": true, "_score": true, "SCORE": true, "available_int": true,
			"important_kwd_empty_count": true, "kb_id": true, "mom_id": true, "page_num_int": true, "extra": true,
		}
		for k, v := range chunk {
			if skipFields[k] || strings.HasSuffix(k, "_vec") || strings.Contains(k, "_sm_") || strings.HasSuffix(k, "_ltks") || strings.HasSuffix(k, "_tks") {
				continue
			}
			switch k {
			case "img_id":
				if strVal, ok := v.(string); ok {
					result["image_id"] = strVal
				} else {
					result["image_id"] = ""
				}
			case "position_int":
				result["positions"] = v
			case "id":
				result["chunk_id"] = v
			case "content_with_weight":
				result["content"] = v
			case "content":
				if _, ok := result["content"]; !ok {
					result["content"] = v
				}
			case "docnm":
				result["docnm_kwd"] = v
			case "important_keywords":
				utility.SetFieldArray(result, "important_kwd", v)
			case "questions":
				utility.SetFieldArray(result, "question_kwd", v)
			case "entities_kwd", "entity_kwd", "entity_type_kwd", "from_entity_kwd",
				"name_kwd", "raptor_kwd", "removed_kwd",
				"source_id", "tag_kwd", "to_entity_kwd", "toc_kwd", "doc_type_kwd":
				if utility.IsEmpty(v) {
					result[k] = []interface{}{}
				} else {
					result[k] = v
				}
			default:
				// Handle _kwd fields that need "###" splitting
				if strings.HasSuffix(k, "_kwd") && k != "knowledge_graph_kwd" {
					if strVal, ok := v.(string); ok && strings.Contains(strVal, "###") {
						parts := strings.Split(strVal, "###")
						var filtered []interface{}
						for _, p := range parts {
							if p != "" {
								filtered = append(filtered, p)
							}
						}
						result[k] = filtered
					} else {
						result[k] = v
					}
				} else {
					result[k] = v
				}
			}
		}
		result["id"] = result["chunk_id"]
		utility.SetFieldArray(result, "important_keywords", result["important_kwd"])
		utility.SetFieldArray(result, "questions", result["question_kwd"])
		result["document_id"] = req.DocID
		result["dataset_id"] = doc.KbID
		chunks = append(chunks, result)
	}

	taskDAO := s.ingestionTaskDAO
	if taskDAO == nil {
		taskDAO = dao.NewIngestionTaskDAO()
	}
	task, err := taskDAO.GetByDocumentID(ctx, dao.DB, doc.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get ingestion task for document %s: %w", doc.ID, err)
	}
	taskStatus := ""
	if task != nil && task.Status != "" {
		taskStatus = task.Status
	}
	// Only the empty-parse marker distinguishes an empty parse from no parse.
	if doc.RestoredVersion != nil && doc.ChunkNum == 0 {
		if known, err := chunkversion.HasEmptyParseMarker(ctx, dao.DB, doc.ID); err == nil && known {
			doc.RestoredFromParse = true
		}
	}
	ingestionStatus := doc.IngestionStatusWith(taskStatus)

	// Build document info using API response field names:
	// kb_id→dataset_id, parser_id→chunk_method, token_num→token_count,
	// chunk_num→chunk_count.
	timeFormat := "2006-01-02T15:04:05"
	docInfo := map[string]interface{}{
		"id":               doc.ID,
		"thumbnail":        doc.Thumbnail,
		"dataset_id":       doc.KbID,
		"chunk_method":     doc.ParserID,
		"pipeline_id":      doc.PipelineID,
		"parser_config":    pipelinepkg.NormalizeBuiltinParserConfig(doc.ParserID, doc.PipelineID, doc.ParserConfig),
		"source_type":      doc.SourceType,
		"type":             doc.Type,
		"created_by":       doc.CreatedBy,
		"name":             doc.Name,
		"location":         doc.Location,
		"size":             doc.Size,
		"token_count":      doc.TokenNum,
		"chunk_count":      doc.ChunkNum,
		"progress":         utility.JSONFloat64(doc.Progress),
		"progress_msg":     doc.ProgressMsg,
		"process_begin_at": utility.FormatTimeToString(doc.ProcessBeginAt, timeFormat),
		"process_duration": doc.ProcessDuration,
		"content_hash":     doc.ContentHash,
		"suffix":           doc.Suffix,
		"ingestion_status": ingestionStatus,
		"status":           doc.Status,
		"create_time":      doc.CreateTime,
		"create_date":      utility.FormatTimeToString(doc.CreateDate, timeFormat),
		"update_time":      doc.UpdateTime,
		"update_date":      utility.FormatTimeToString(doc.UpdateDate, timeFormat),
	}

	// The list shows which version of a chunk the text shown is; an edition
	// without a chunk history leaves every row at its parser version 0.
	s.annotateChunkVersionsEE(ctx, chunks)

	return &service.ListChunksResponse{
		Total:  searchResp.Total,
		Chunks: chunks,
		Doc:    docInfo,
	}, nil
}

// chunkSwitchTarget is one chunk a bulk visibility toggle addresses, with the
// row the engine returned before the switch. The row is kept whole because a
// version that stored only the availability would blank the chunk on the way
// back: a replay rebuilds an engine row from its snapshot alone.
type chunkSwitchTarget struct {
	chunkID  string
	existing map[string]interface{}
}

// chunkSwitchSnapshot is one moving chunk's pre-toggle row and the row the
// toggle produces, both as full snapshots: the version a switch writes has to be
// replayable on its own, and a snapshot holding only the availability would
// blank the chunk on the way back.
type chunkSwitchSnapshot struct {
	chunkID  string
	previous entity.JSONMap
	next     entity.JSONMap
}

// chunkSnapshotAvailability reads visibility: 0 hides, an absent key means 1.
// It lives here rather than beside the history writer because both editions
// decide "does this row move" with it.
func chunkSnapshotAvailability(snapshot map[string]interface{}) int {
	if value, ok := common.GetInt(snapshot["available_int"]); ok && value == 0 {
		return 0
	}
	return 1
}

func (s *ChunkService) SwitchChunks(ctx context.Context, datasetID, documentID string, availableInt int, chunkIDs []string) error {
	if s.docEngine == nil {
		return fmt.Errorf("doc engine not initialized")
	}

	if availableInt != 0 && availableInt != 1 {
		return fmt.Errorf("available_int should be 0 or 1")
	}

	if chunkIDs == nil || len(chunkIDs) == 0 {
		return fmt.Errorf("req is null")
	}

	docDAO := dao.NewDocumentDAO()
	doc, err := docDAO.GetByID(ctx, dao.DB, documentID)
	if err != nil || doc == nil {
		return fmt.Errorf("document not found")
	}
	if doc.KbID != datasetID {
		return fmt.Errorf("document does not belong to this dataset")
	}
	if err := service.CheckDocumentWrite(ctx, documentID, datasetID, permission.OperationUpdate, permission.OperationUpdate); err != nil {
		return err
	}
	kb, err := s.getKnowledgebaseByID(ctx, datasetID)
	if err != nil || kb == nil {
		return fmt.Errorf("knowledge base not found")
	}
	targetTenantID := kb.TenantID

	indexName := fmt.Sprintf("ragflow_%s", targetTenantID)

	// The rows are read before the dataset version is taken: the snapshot a
	// version stores is the pre-toggle row, and a chunk already in the requested
	// state is not a change at all. A replay rebuilds an engine row from its
	// snapshot alone, so a version storing only the availability would blank the
	// chunk on the way back - the whole row is needed. A failed read only costs
	// the history entry: the toggle itself must still be applied, so it is
	// logged instead of returned.
	targets := make([]chunkSwitchTarget, 0, len(chunkIDs))
	moved := make(map[string]bool, len(chunkIDs))
	for _, cid := range chunkIDs {
		existingChunk, getErr := s.docEngine.GetChunk(ctx, indexName, cid, []string{datasetID})
		var existing map[string]interface{}
		if getErr != nil {
			common.Warn("Chunk switch: failed to read the chunk before toggling it",
				zap.String("dataset_id", datasetID),
				zap.String("chunk_id", cid),
				zap.Error(getErr))
		} else {
			existing, _ = existingChunk.(map[string]interface{})
		}
		targets = append(targets, chunkSwitchTarget{chunkID: cid, existing: existing})
		if chunkSwitchMoves(existing, availableInt) {
			moved[cid] = true
		}
	}

	// The change records the direction of the switch, not a plain edit: the
	// timeline line reads "Enabled chunk X" or "Disabled chunk X", and the kind
	// beside it is derived from the same action. A toggle that moves no chunk
	// records none - a switch the chunk is already in is not a change.
	switchAction := entity.DatasetVersionChangeActionEnable
	if availableInt == 0 {
		switchAction = entity.DatasetVersionChangeActionDisable
	}
	// The version and the history rows of every chunk that moves are written
	// first and commit only after the engine writes land. Writing the version
	// before the switch (the old order) let a toggle that failed midway leave a
	// timeline entry naming chunks it never reached; this way a failure rolls the
	// version back and puts back the rows already flipped, so neither half can
	// describe a state the other never reached.
	historyVersion := int64(0)
	// The engine writes below move one chunk at a time, and the transaction that
	// records their version comes last: a process that dies in between would leave a
	// prefix switched with nothing in the history saying so. The notes written here
	// are what the sweep retries from (see BeginChunkAvailabilityIntents). A switch
	// an earlier process left unfinished is settled first, so this one builds on a
	// store that agrees with the history.
	document.SweepChunkAvailabilityIntents(ctx, s.docEngine, documentID)
	projections := make([]document.ChunkProjection, 0, len(targets))
	for _, target := range targets {
		if !moved[target.chunkID] || target.existing == nil {
			continue
		}
		projections = append(projections, document.ChunkProjection{
			ChunkID: target.chunkID,
			Before:  strconv.Itoa(chunkSnapshotAvailability(target.existing)),
			After:   strconv.Itoa(availableInt),
		})
	}
	intents, err := document.BeginChunkAvailabilityIntents(ctx, datasetID, targetTenantID, documentID, projections)
	if err != nil {
		return fmt.Errorf("the chunk switch could not be recorded: %w", err)
	}
	var finish func(error) error
	finish, historyVersion, err = s.beginChunkSwitchEE(ctx, datasetID, documentID, targets, moved, availableInt, switchAction,
		chunkSnapshotMeta(kb, datasetLanguageOf(kb)), intents)
	if err != nil {
		document.DiscardProjectionIntents(ctx, intents)
		return err
	}

	applied := make([]chunkSwitchTarget, 0, len(targets))
	for _, target := range targets {
		if err = s.docEngine.UpdateChunks(ctx, map[string]interface{}{
			"id":     target.chunkID,
			"doc_id": documentID,
		}, map[string]interface{}{
			"id":            target.chunkID,
			"available_int": availableInt,
		}, indexName, datasetID); err != nil {
			if finish != nil {
				_ = finish(err)
			}
			s.settleChunkSwitchFailure(ctx, indexName, datasetID, documentID, applied, intents)
			return err
		}
		if moved[target.chunkID] && target.existing != nil {
			applied = append(applied, target)
		}
	}
	if finish != nil {
		if commitErr := finish(nil); commitErr != nil {
			s.settleChunkSwitchFailure(ctx, indexName, datasetID, documentID, applied, intents)
			return fmt.Errorf("chunk switch was applied but its version was not recorded: %w", commitErr)
		}
	} else {
		document.DiscardProjectionIntents(ctx, intents)
	}
	s.markWikiDirty(ctx, targetTenantID, datasetID, documentID, chunkIDs, historyVersion)
	return nil
}

// settleChunkSwitchFailure reverts the chunks a toggle already flipped and then
// drops its notes, because there is nothing left to repair. A revert that could not
// finish keeps them: the sweep retries the rollback from the values they record,
// which is the only copy of them once the history row is gone.
func (s *ChunkService) settleChunkSwitchFailure(ctx context.Context, indexName, datasetID, documentID string, applied []chunkSwitchTarget, intents []string) {
	if err := s.revertChunkSwitches(ctx, indexName, datasetID, documentID, applied); err != nil {
		return
	}
	document.DiscardProjectionIntents(ctx, intents)
}

// chunkSwitchIntentsHook drops the notes of a toggle that records no version of its
// own: a successful toggle leaves nothing to repair, and a failed one keeps them so
// the sweep retries whatever the caller's revert could not finish.
func chunkSwitchIntentsHook(ctx context.Context, intents []string) func(error) error {
	return func(fail error) error {
		if fail == nil {
			document.DiscardProjectionIntents(context.WithoutCancel(ctx), intents)
		}
		return nil
	}
}

// revertChunkSwitches puts back the chunks a toggle had already flipped when the
// version could not be committed. The engine write is not part of the version
// transaction, so rolling the version back is not enough: without this the rows
// would stay in the new state with no history naming the change, and a restore
// could not reach them. The error is returned rather than swallowed: a revert that
// did not finish is what keeps the toggle's notes alive for the sweep.
func (s *ChunkService) revertChunkSwitches(ctx context.Context, indexName, datasetID, documentID string, applied []chunkSwitchTarget) error {
	if len(applied) == 0 {
		return nil
	}
	// The revert runs after the write that failed, which may itself have been
	// cancelled: it has to finish what it started, so the request's cancellation
	// is detached and only the revert's own deadline applies.
	revertCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	var failures []error
	for _, target := range applied {
		if err := s.docEngine.UpdateChunks(revertCtx, map[string]interface{}{
			"id":     target.chunkID,
			"doc_id": documentID,
		}, map[string]interface{}{
			"id":            target.chunkID,
			"available_int": chunkSnapshotAvailability(target.existing),
		}, indexName, datasetID); err != nil {
			common.Warn("Chunk switch: failed to put the chunk back after a toggle that could not be recorded",
				zap.String("dataset_id", datasetID),
				zap.String("chunk_id", target.chunkID),
				zap.Error(err))
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *ChunkService) UpdateChunk(ctx context.Context, req *service.UpdateChunkRequest) error {
	if s.docEngine == nil {
		return fmt.Errorf("doc engine not initialized")
	}

	if req.ChunkID == "" {
		return fmt.Errorf("chunk_id is required")
	}

	// Serialize concurrent edits to the same chunk: derivation includes DSL
	// loading and LLM calls, so two overlapping writes could otherwise finish
	// out of order and let the earlier one overwrite the later.
	lock, lockErr := acquireChunkEditLock(ctx, req.ChunkID)
	if lockErr != nil {
		return lockErr
	}
	defer releaseChunkEditLock(req.ChunkID)
	defer lock.unlock()

	// Verify document belongs to dataset
	docDAO := dao.NewDocumentDAO()
	doc, err := docDAO.GetByID(ctx, dao.DB, req.DocumentID)
	if err != nil || doc == nil {
		return fmt.Errorf("document not found")
	}
	if doc.KbID != req.DatasetID {
		return fmt.Errorf("document does not belong to this dataset")
	}
	if err := service.CheckDocumentWrite(ctx, req.DocumentID, req.DatasetID, permission.OperationUpdate, permission.OperationUpdate); err != nil {
		return err
	}
	if err := service.CheckDatasetReembedding(ctx, dao.DB, req.DatasetID); err != nil {
		return err
	}
	kb, err := s.getKnowledgebaseByID(ctx, req.DatasetID)
	if err != nil || kb == nil {
		return fmt.Errorf("knowledge base not found")
	}
	targetTenantID := kb.TenantID
	language := datasetLanguageOf(kb)

	// A write that died between its history and the engine left a note: apply it
	// before the row is read, or this edit snapshots the content the note was about
	// to put back and records it as the state the store holds.
	document.SweepChunkWriteIntents(ctx, s.docEngine, req.DocumentID)

	// Fetch existing chunk first
	indexName := fmt.Sprintf("ragflow_%s", targetTenantID)
	existingChunk, err := s.docEngine.GetChunk(ctx, indexName, req.ChunkID, []string{req.DatasetID})
	if err != nil {
		return fmt.Errorf("failed to get existing chunk: %w", err)
	}

	existing, ok := existingChunk.(map[string]interface{})
	if !ok || existing == nil {
		// The engine held no row for this id: either the caller is editing a
		// chunk that no longer exists (a restore removes the chunks a version
		// did not hold), or the page it is showing is older than the last
		// restore. Saying so beats "invalid chunk format", which reads as a bug
		// in the row rather than as a missing row.
		return fmt.Errorf("chunk not found: %s", req.ChunkID)
	}
	existingDocumentID, ok := existing["doc_id"].(string)
	if !ok || existingDocumentID != req.DocumentID {
		return fmt.Errorf("chunk not found")
	}

	// Build update dict
	d := make(map[string]interface{})

	// Content - use new value or existing. A new value must not smuggle in an
	// image reference the platform cannot serve (remote URL or data URI): the
	// upload path below is the only way an image enters a chunk.
	if req.Content != nil {
		if err := validateEditedContent(chunkStoredContent(existing), *req.Content); err != nil {
			return err
		}
		if err := validateChunkContentLength(*req.Content); err != nil {
			return err
		}
		d["content_with_weight"] = *req.Content
		reanchorChunkImages(existing, d)
	} else {
		d["content_with_weight"] = chunkStoredContent(existing)
	}

	// Blank terms are dropped here so a list that is blank-only counts as an
	// explicit clear in deriveFieldsFromDSL.
	if req.ImportantKwd != nil {
		d["important_kwd"] = filterTrimmedStrings(req.ImportantKwd)
	}
	if req.Questions != nil {
		d["question_kwd"] = filterTrimmedStrings(req.Questions)
	}

	// Available
	if req.Available != nil {
		if *req.Available {
			d["available_int"] = 1
		} else {
			d["available_int"] = 0
		}
	}

	// Positions. The coordinates say where the chunk came from in the source
	// document, not what it currently says, and editing the text in place does
	// not move that source region: a citation keeps opening the page the chunk
	// was parsed from. They are written only when the caller sends coordinates
	// (a re-parse of the document, not an edit), so an edit leaves position_int,
	// page_num_int and top_int exactly as the parser left them.
	if req.Positions != nil {
		d["position_int"] = req.Positions
	}

	if req.TagKwd != nil {
		d["tag_kwd"] = req.TagKwd
	}

	// Tag features
	if req.TagFeas != nil {
		tagFeas, err := validateTagFeatures(req.TagFeas)
		if err != nil {
			return updateChunkError{code: common.CodeArgumentError, message: "`tag_feas` " + err.Error()}
		}
		d["tag_feas"] = tagFeas
	}

	// Image (Python: chunk_api.update_chunk). The bytes are written under a
	// content-addressed object key before the index update, so a failed update
	// never points the index at a missing object and a new picture never
	// overwrites the object an older chunk version refers to.
	currentImageID, _ := existing["img_id"].(string)
	imageRemoved := false
	if req.ImageUpdateMode != nil || req.ImageBase64 != nil {
		imageMode, imageBinary, err := validateImageUpdateFields(req.ImageUpdateMode, req.ImageBase64)
		if err != nil {
			return updateChunkError{code: common.CodeDataError, message: err.Error()}
		}
		switch {
		case imageMode == imageUpdateModeRemove:
			d["img_id"] = ""
			// Keep the chunk's own kind. A table or a formula that carried a
			// preview image is still a table or a formula once the image is
			// gone; forcing "text" on every removal silently demoted it and the
			// chunk stopped answering table/formula queries. Only an image
			// block (or a row with no kind at all) degrades to text.
			if docType, _ := existing["doc_type_kwd"].(string); docType != "" && docType != "image" {
				d["doc_type_kwd"] = docType
			} else {
				d["doc_type_kwd"] = "text"
			}
			imageRemoved = true
		default:
			objectKey, storeErr := s.storeChunkImage(ctx, req.DatasetID, req.ChunkID, currentImageID, imageBinary, imageMode)
			if storeErr != nil {
				common.Error("Failed to store chunk image", storeErr,
					zap.String("dataset_id", req.DatasetID),
					zap.String("chunk_id", req.ChunkID),
					zap.String("mode", imageMode))
				return updateChunkError{code: common.CodeDataError, message: "Failed to store chunk image: " + storeErr.Error()}
			}
			d["img_id"] = fmt.Sprintf("%s-%s", req.DatasetID, objectKey)
			d["doc_type_kwd"] = "image"
		}
	}

	// Removing the image of a block whose text was only the image caption
	// leaves nothing to search: the row would keep matching by its doc name and
	// return an empty hit with a broken preview. Deactivate it — the chunk and
	// its history stay, so the image can be uploaded again later — unless the
	// caller explicitly states the chunk must stay available.
	if imageRemoved && req.Available == nil {
		if content, _ := d["content_with_weight"].(string); strings.TrimSpace(content) == "" {
			d["available_int"] = 0
		}
	}

	// Always include id
	d["id"] = req.ChunkID

	// The derived columns are produced before anything is written, for the same
	// reason the vector is: an engine row holding the new text with stale tokens
	// or a stale vector ranks by terms and semantics the chunk no longer has,
	// and nothing repairs it later (only a re-parse or a manual retry would).
	// Producing them here also lets the engine write below carry text, tokens
	// and vector in one shot.
	// The shared DSL-driven stage produces tokens, vector and extractor output
	// in one shot, the same way the ingestor pipeline re-derives fields for a
	// parse. A failure aborts before any write, so no partial row reaches the
	// engine. This is the single derivation path for every edit, regardless of
	// whether the document uses a BuiltIn parser or a custom canvas pipeline.
	derive := s.postProcessDerivedFunc
	if derive == nil {
		derive = s.deriveFieldsFromDSL
	}
	if err := derive(ctx, doc, kb, language, d, existing); err != nil {
		return updateChunkError{
			code:    common.CodeServerError,
			message: "failed to derive the edited content, nothing was saved: " + err.Error(),
		}
	}
	if chunkUpdateWritesVector(d) {
		// A body edit re-derives the chunk's vector with the model the dataset
		// is bound to. The embedding-model switch compares chunk_write_seq under
		// the row lock against the value its preflight scanned; without this
		// bump an edit landing after that scan would leave an old-space vector
		// the switch never compared. Advancing before the write keeps the guard
		// fail-closed: an edit that then fails costs only a retry.
		if err := s.advanceChunkWriteSeq(req.DatasetID); err != nil {
			return fmt.Errorf("failed to record the chunk vector write: %w", err)
		}
	}

	condition := map[string]any{"id": req.ChunkID, "doc_id": req.DocumentID}
	// An edit carrying expected_version CASes the chunk's history version: the
	// edition that keeps history locks the latest row, rejects a stale base version
	// before the chunk is touched, and commits the new version, its body and the
	// note of the engine write before the content is written. A refused content
	// write takes them back; a process that dies in between leaves the note, and
	// the sweep applies the recorded body. Editions without history answer with
	// no-op and keep recording after the write.
	finish, editVersionInt, err := s.beginChunkEditEE(ctx, req.DatasetID, kb.TenantID, req.DocumentID, req.ChunkID, req.ExpectedVersion, existing, d,
		chunkSnapshotMeta(kb, language))
	if err != nil {
		return chunkHistoryWriteError(ctx, "edit", req.DatasetID, req.DocumentID, req.ChunkID, err)
	}
	err = s.docEngine.UpdateChunks(ctx, condition, d, indexName, req.DatasetID)
	if err != nil {
		if finish != nil {
			_ = finish(err)
		}
		return fmt.Errorf("failed to update chunk: %w", err)
	}
	if finish != nil {
		// The version committed before the content write, so this hook has no
		// commit left to make; it drops the note the history came with, which is
		// what keeps the landed content from being applied a second time.
		_ = finish(nil)
	} else if chunkEditMovesDataset(existing, d) {
		// No chunk history on this deployment - the store cannot hold a version
		// body - so nothing above recorded the edit. The dataset keeps its own
		// history beside it, and a write that changes what the chunk is (its body
		// or its picture) is still a change to what the dataset contains:
		// recorded best-effort, after the content has landed. An annotation edit
		// (keywords, questions, tags, visibility) is not one here either, exactly
		// as in the history-recording path above.
		version, err := chunkHistoryVersion(ctx, req.DatasetID,
			[]entity.DatasetVersionChange{chunkVersionChange(entity.DatasetVersionChangeActionUpdate, req.DocumentID, req.ChunkID)})
		if err != nil {
			return err
		}
		editVersionInt = int(version)
	}
	editVersion := int64(editVersionInt)
	if req.Content != nil || req.Available != nil {
		s.markWikiDirty(ctx, targetTenantID, req.DatasetID, req.DocumentID, []string{req.ChunkID}, editVersion)
	}
	// The dataset version beside the chunk's own history was written by
	// beginChunkEditEE, in the same transaction as the chunk row it stamps: the
	// row's anchor is that version's number, so the two cannot be recorded apart.
	// A removed picture keeps its stored object: the version this edit just
	// recorded holds its ID, and restoring that version has to find the bytes.
	// The object is dropped with the history that refers to it, by the
	// removed-document cleanup.

	return nil
}

// chunkUpdateWritesVector reports whether the edit dict carries a fresh vector
// to store. A nil or empty vector column clears a stale vector instead of
// writing one.
func chunkUpdateWritesVector(d map[string]interface{}) bool {
	for key, value := range d {
		if !common.IsVectorColumn(key) || value == nil {
			continue
		}
		switch vector := value.(type) {
		case []float32:
			if len(vector) > 0 {
				return true
			}
		case []float64:
			if len(vector) > 0 {
				return true
			}
		case []interface{}:
			if len(vector) > 0 {
				return true
			}
		}
	}
	return false
}

// advanceChunkWriteSeq bumps the dataset's chunk write sequence, the counter an
// embedding-model switch compares against its preflight scan to reject a
// switch that raced a chunk write.
func (s *ChunkService) advanceChunkWriteSeq(kbID string) error {
	result := dao.DB.Model(&entity.Knowledgebase{}).
		Where("id = ?", kbID).
		Update("chunk_write_seq", gorm.Expr("chunk_write_seq + 1"))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("knowledgebase not found")
	}
	return nil
}

// chunkStringSlice normalizes a list field into the []string shape the engine
// writes use, mapping an absent or malformed value to an empty list.
func chunkStringSlice(value interface{}) []string {
	switch typed := value.(type) {
	case []string:
		out := make([]string, len(typed))
		copy(out, typed)
		return out
	case []interface{}:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return []string{}
	}
}

type chunkDeleteScope struct {
	descriptions []any
	unlock       func()
	ids          []string
	hidden       int64
	images       []entity.ImageRefOwner
}

// Only a parent holding image references needs ownership protection.
// Individual children can be deleted until the last one releases the parent.
func (s *ChunkService) resolveChunkDelete(ctx context.Context, index, kbID, docID string, ids []string) (chunkDeleteScope, error) {
	scope := chunkDeleteScope{ids: slices.Clone(ids)}
	// Read ownership under the deletion lock. An overlapping delete may
	// have already removed a hidden parent and counted it.
	key := "chunk-image-delete:" + docID
	local, err := acquireChunkEditLock(ctx, key)
	if err != nil {
		return scope, err
	}
	scope.unlock = func() { local.unlock(); releaseChunkEditLock(key) }
	if lock := kvrocks.NewDistributedLock(key, "", 2*time.Minute, 0); lock != nil {
		if err := lock.SpinAcquire(ctx); err != nil {
			return scope, err
		}
		release := scope.unlock
		scope.unlock = func() {
			defer release()
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			lock.Release(cleanup)
		}
	}

	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}

	// MaterializeParentChunks numbers every image owner in the parent range,
	// even for pipelines without a tokenizer.
	missing := map[string]bool{}
	parents := map[string][]entity.ImageRefOwner{}
	visible := map[string]bool{}
	req := &types.SearchRequest{IndexNames: []string{index}, KbIDs: []string{kbID}, IncludeUnavailable: true,
		SelectFields: []string{"id", "doc_id", "mom_id", "chunk_order_int", "extra"}}
	read := func(targets map[string]bool) error {
		req.Filter = map[string]any{"doc_id": docID}
		if len(ids) > 0 {
			req.Filter["id"] = slices.Collect(maps.Keys(targets))
		}
		return engine.WalkRows(ctx, s.docEngine, req, func(rows []map[string]any) error {
			for _, row := range rows {
				id := common.FirstEngineString(row["id"])
				if id == "" || (len(ids) > 0 && !targets[id]) || common.FirstEngineString(row["doc_id"]) != docID {
					continue
				}
				if (len(ids) == 0 || selected[id]) && entity.SourceImageID(row) != "" {
					scope.descriptions = append(scope.descriptions, id)
					continue
				}
				if len(ids) == 0 {
					scope.images = append(scope.images, entity.ChunkImageOwners(row)...)
					continue
				}
				if parent := common.FirstEngineString(row["mom_id"]); selected[id] && parent != "" && !selected[parent] {
					missing[parent] = true
				}
				refs := entity.ChunkImageOwners(row)
				order, _ := common.GetInt(row["chunk_order_int"])
				if len(refs) > 0 && (selected[id] || order >= common.ParentChunkOrderBase) {
					parents[id] = refs
					visible[id] = order < common.ParentChunkOrderBase
				}
			}
			return nil
		})
	}
	if err := read(selected); err != nil {
		if errors.Is(err, types.ErrIndexNotFound) {
			return scope, nil
		}
		return scope, err
	}
	if len(ids) == 0 {
		return scope, nil
	}
	if len(missing) > 0 {
		if err := read(missing); err != nil {
			return scope, err
		}
	}
	if len(parents) == 0 {
		return scope, nil
	}
	req.Filter = map[string]any{"doc_id": docID, "mom_id": slices.Collect(maps.Keys(parents))}
	req.SelectFields = []string{"id", "doc_id", "mom_id", "extra"}
	descriptions := map[string]bool{}
	err = engine.WalkRows(ctx, s.docEngine, req, func(rows []map[string]any) error {
		for _, row := range rows {
			parent := common.FirstEngineString(row["mom_id"])
			if len(parents[parent]) == 0 || common.FirstEngineString(row["doc_id"]) != docID || selected[common.FirstEngineString(row["id"])] {
				continue
			}
			// A visible source owns its description rows. A description
			// can be removed independently, but cannot outlive its source.
			isDescription := entity.SourceImageID(row) != ""
			if visible[parent] {
				if isDescription {
					id := common.FirstEngineString(row["id"])
					scope.ids = append(scope.ids, id)
					scope.descriptions = append(scope.descriptions, id)
				}
				continue
			}
			if selected[parent] {
				return service.ErrChunkHasChildren
			}
			if isDescription {
				descriptions[parent] = true
				continue
			}
			delete(parents, parent)
		}
		return nil
	})
	if err != nil {
		return scope, err
	}
	for _, id := range slices.Sorted(maps.Keys(parents)) {
		if descriptions[id] {
			// The last body cannot be removed while only generated children survive.
			return scope, service.ErrChunkHasChildren
		}
		if !selected[id] {
			scope.ids = append(scope.ids, id)
		}
		scope.images = append(scope.images, parents[id]...)
		if !visible[id] {
			scope.hidden++
		}
	}
	return scope, nil
}

func (s *ChunkService) RemoveChunks(ctx context.Context, req *service.RemoveChunksRequest) (int64, error) {
	if s.docEngine == nil {
		return 0, fmt.Errorf("doc engine not initialized")
	}

	if req.DatasetID == "" || req.DocID == "" {
		return 0, fmt.Errorf("dataset_id and doc_id are required")
	}

	// Bind deletion to the dataset and document named in the route.
	docDAO := dao.NewDocumentDAO()
	doc, err := docDAO.GetByID(ctx, dao.DB, req.DocID)
	if err != nil || doc == nil {
		return 0, fmt.Errorf("document not found")
	}
	if doc.KbID != req.DatasetID {
		return 0, permission.ErrResourceNotFound
	}

	if err = service.CheckDocumentWrite(ctx, req.DocID, doc.KbID, permission.OperationUpdate, permission.OperationUpdate); err != nil {
		return 0, err
	}
	if err = service.CheckDatasetReembedding(ctx, dao.DB, doc.KbID); err != nil {
		return 0, err
	}
	kb, err := s.getKnowledgebaseByID(ctx, doc.KbID)
	if err != nil || kb == nil {
		return 0, fmt.Errorf("knowledge base not found")
	}
	targetTenantID := kb.TenantID

	indexName := service.IndexName(targetTenantID)
	ids := req.ChunkIDs
	if len(ids) != 0 && req.DeleteAll {
		return 0, fmt.Errorf("chunk_ids and delete_all are mutually exclusive")
	}
	if len(ids) == 0 && !req.DeleteAll {
		return 0, nil
	}

	document.SweepChunkDeleteIntents(ctx, s.docEngine, req.DocID)
	removal, err := s.resolveChunkDelete(ctx, indexName, doc.KbID, doc.ID, ids)
	if removal.unlock != nil {
		defer removal.unlock()
	}
	if err != nil {
		return 0, err
	}
	if req.DeleteAll {
		// A concurrent deletion may have changed the visible count while we
		// waited for the lock. The engine count also includes hidden rows.
		doc, err = docDAO.GetByID(ctx, dao.DB, req.DocID)
		if err != nil || doc == nil || doc.KbID != req.DatasetID {
			return 0, fmt.Errorf("document not found")
		}
	}
	ids = removal.ids
	condition := map[string]any{"doc_id": doc.ID}
	if !req.DeleteAll {
		terms := make([]any, len(ids))
		for i, id := range ids {
			terms[i] = id
		}
		condition["id"] = terms
	}

	// The number is taken before the rows go: the version and the tombstones are
	// written afterwards, and they have to carry the number the removal belongs to
	// rather than whatever the head happens to be by then. It also lets the note
	// below name the version a sweep must record if this process dies.
	version, err := datasetversion.ReserveVersion(ctx, dao.DB, doc.KbID)
	if err != nil {
		return 0, fmt.Errorf("failed to reserve the version of the chunk removal: %w", err)
	}
	scope, scopeErr := document.EncodeChunkDeleteScope(ids)
	if scopeErr != nil {
		releaseChunkDeleteVersion(ctx, doc.KbID, version)
		return 0, scopeErr
	}
	// The note goes in before the first engine write, because that is the point
	// from which the store can be ahead of the history.
	intents, err := document.BeginChunkDeleteIntents(ctx, doc.KbID, targetTenantID, req.DocID, scope, version)
	if err != nil {
		// Nothing has left the metadata database yet, so the number goes back and
		// the removal is refused before it touches the engine.
		releaseChunkDeleteVersion(ctx, doc.KbID, version)
		return 0, fmt.Errorf("the chunk removal could not be recorded: %w", err)
	}

	// Delete dependents first. A partial engine failure must leave their
	// owners and images available. The intent above covers both writes.
	var removedDescriptions int64
	partialFailure := func(cause error) error {
		if removedDescriptions == 0 {
			return cause
		}
		return errors.Join(cause, s.decrementChunkStats(doc.ID, doc.KbID, 0, removedDescriptions, 0))
	}
	if len(removal.images) > 0 {
		for batch := range slices.Chunk(removal.descriptions, 512) {
			n, deleteErr := s.docEngine.DeleteChunks(ctx, map[string]any{"doc_id": doc.ID, "id": batch}, indexName, doc.KbID)
			removedDescriptions += n
			if deleteErr != nil {
				return 0, partialFailure(fmt.Errorf("delete image descriptions: %w", deleteErr))
			}
			if n != int64(len(batch)) {
				return 0, partialFailure(fmt.Errorf("deleted %d of %d image descriptions", n, len(batch)))
			}
		}
	}
	deletedCount, err := s.docEngine.DeleteChunks(ctx, condition, indexName, doc.KbID)
	deletedCount += removedDescriptions
	if len(removal.images) > 0 && (deletedCount > 0 || err != nil) {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if err := chunkversion.ReclaimImageRefs(cleanupCtx, s.docEngine, indexName, doc.KbID, doc.ID, removal.images); err != nil {
			common.Warn("Could not reclaim deleted chunk images", zap.Error(err))
		}
	}
	if err != nil {
		// The engine may have removed part of the scope before refusing, so the note
		// stays: the sweep finishes the removal the caller asked for instead of
		// leaving rows the history still believes in.
		return 0, partialFailure(fmt.Errorf("failed to delete chunks: %w", err))
	}
	if deletedCount == 0 {
		// Nothing was there to remove: the number is given back and the note
		// dropped, because a version describing no change would put an entry in the
		// timeline for something that never happened.
		releaseChunkDeleteVersion(ctx, doc.KbID, version)
		document.DiscardProjectionIntents(ctx, intents)
		return 0, nil
	}

	sourceCount := max(0, deletedCount-removal.hidden)
	if req.DeleteAll {
		sourceCount = min(sourceCount, doc.ChunkNum)
	}
	if err = s.decrementChunkStats(req.DocID, doc.KbID, 0, sourceCount, 0); err != nil {
		// The note stays for the same reason: the rows are gone and the version that
		// says so is not written yet.
		return deletedCount, fmt.Errorf("failed to update chunk stats: %w", err)
	}
	// The chunk history is kept: a dataset content version recorded before
	// this delete can put the chunk back from it. The removed-document cleanup
	// drops it when the owner deletes the removal row.
	//
	// The change set names the chunks that went away. Clearing a whole
	// document's chunks is one entry: the ids are in the engine, already gone
	// by the time the tombstones are written.
	changes := document.ChunkDeleteChanges(req.DocID, documentName(doc), ids, req.DeleteAll)
	// The version lands on the number reserved above, so the tombstones carry it:
	// they are anchored at the version the removal was recorded under.
	historyVersion, err := chunkHistoryVersionAt(ctx, req.DatasetID, version, changes)
	if err != nil {
		return deletedCount, err
	}
	// The removal is recorded as a tombstone so a replay knows the chunk did
	// not exist after this point; without it the last content version would
	// resurrect it. The tombstone names the user who removed it, so the chunk
	// history reads "deleted by <user>" instead of crediting the system for an
	// action someone took.
	tombstonesRecorded := true
	if historyVersion > 0 {
		deletedBy := permission.UserIDFromContext(ctx)
		var tombstoneErr error
		if req.DeleteAll {
			tombstoneErr = chunkversion.AppendDocumentTombstones(ctx, dao.DB, req.DatasetID, req.DocID, historyVersion, deletedBy)
		} else {
			tombstoneErr = chunkversion.AppendTombstones(ctx, dao.DB, req.DatasetID, req.DocID, historyVersion, ids, deletedBy)
		}
		if tombstoneErr != nil {
			// The version naming the removal is already written and the chunks are
			// already gone, so the removal is not failed over this. The note is kept
			// instead: the sweep re-reads the store and writes the tombstones the
			// removal owes (see finishChunkDeleteIntent), which is the only place
			// left that can. Dropping it here would leave a version whose change set
			// says "deleted" over history rows that still say "present" - a replay of
			// that version would rebuild the chunks it deleted.
			tombstonesRecorded = false
			common.Warn("Chunk delete: failed to record the removal tombstones; keeping the note for the sweep",
				zap.String("dataset_id", req.DatasetID),
				zap.String("document_id", req.DocID),
				zap.Int64("dataset_version", historyVersion),
				zap.Error(tombstoneErr))
		}
	}
	s.markWikiDirty(ctx, targetTenantID, doc.KbID, req.DocID, ids, historyVersion)
	// The note is dropped only once the version that describes the removal exists
	// and its tombstones landed - a removal the timeline cannot name, or one whose
	// deletions the history does not carry, is what the sweep is for.
	if tombstonesRecorded {
		document.DiscardProjectionIntents(ctx, intents)
	}

	return deletedCount, nil
}

// releaseChunkDeleteVersion gives back a number a removal reserved but recorded
// nothing under. A failure is logged rather than returned: the number is then a gap
// in the history, which nothing selects as an anchor, and failing the request over
// it would report an error for a removal that did not happen.
func releaseChunkDeleteVersion(ctx context.Context, datasetID string, version int64) {
	if err := datasetversion.ReleaseContentVersionAtVersion(ctx, datasetID, version, entity.DatasetVersionKindChunkDelete); err != nil {
		common.Warn("Chunk delete: failed to give back the reserved dataset version",
			zap.String("dataset_id", datasetID), zap.Int64("version", version), zap.Error(err))
	}
}

// nextSourceChunkOrder returns the chunk_order_int a newly added source chunk
// should carry: one past the highest order already used by the document's source
// chunks, so manual chunks append after the ingested ones. Parent rows live in
// the reserved range starting at common.ParentChunkOrderBase, so the new chunk
// still lists before every parent of the document — including when the document
// has been parsed (and its parents materialized) long before the chunk was added.
//
// The lookup asks the engine for the document's highest-numbered source chunk.
// doc_type_kwd separates the two ranges without a range condition: every chunker
// output carries it (itemDocType defaults to "text"), it survives the tokenizer,
// and this API writes it below, while parent rows never copy it — so descending
// by chunk_order_int among those rows lands on the last source chunk rather than
// on a parent. A pipeline that emits chunks without doc_type_kwd (custom
// pipelines that never set it) makes the lookup come back empty, and the new
// chunk falls back to order 0, still inside the source range.
func (s *ChunkService) nextSourceChunkOrder(ctx context.Context, indexName, datasetID, documentID string) int {
	// A small page rather than a single row: the lookup only needs the first row
	// that actually carries a source order, so being tolerant of rows without one
	// (products written after the tokenizer, e.g. RAPTOR summaries) keeps this
	// independent of how an engine orders rows missing the sort key in DESC.
	searchResp, err := s.docEngine.Search(ctx, &types.SearchRequest{
		IndexNames:         []string{indexName},
		KbIDs:              []string{datasetID},
		Limit:              16,
		IncludeUnavailable: true, // a disabled source chunk still holds its order
		SelectFields:       []string{"id", "chunk_order_int"},
		OrderBy:            (&types.OrderByExpr{}).Desc("chunk_order_int"),
		Filter: map[string]interface{}{
			"doc_id":   documentID,
			"exists":   "doc_type_kwd",
			"must_not": map[string]interface{}{"exists": "compile_kwd"},
		},
	})
	if err != nil || searchResp == nil {
		// The order only decides where the chunk lists: never fail a write over
		// it. 0 keeps the chunk inside the source range, ahead of the parents.
		return 0
	}
	for _, row := range searchResp.Chunks {
		order, ok := common.GetInt(row["chunk_order_int"])
		if !ok || order < 0 || order >= common.ParentChunkOrderBase {
			continue
		}
		return order + 1
	}
	return 0
}

// PrecheckAddChunk runs the synchronous, side-effect-free validation for an
// add request. The handler calls it before dispatching the write to the
// background so input/target errors reach the caller with their coded error
// instead of being swallowed after the "processing" acknowledgment.
func (s *ChunkService) PrecheckAddChunk(ctx context.Context, req *service.AddChunkRequest) error {
	if s.docEngine == nil {
		return addChunkError{code: common.CodeServerError, message: "doc engine not initialized"}
	}
	if req == nil {
		return addChunkError{code: common.CodeDataError, message: "invalid request payload"}
	}
	kb, err := s.getKnowledgebaseByID(ctx, req.DatasetID)
	if err != nil || kb == nil {
		return addChunkError{code: common.CodeNotFound, message: "Resource not found"}
	}
	doc, err := s.documentDAO.GetByDocumentIDAndDatasetID(ctx, dao.DB, req.DocumentID, req.DatasetID)
	if err != nil || doc == nil {
		return addChunkError{code: common.CodeDataError, message: fmt.Sprintf("you don't own the document %s", req.DocumentID)}
	}
	if err := service.CheckDocumentWrite(ctx, req.DocumentID, req.DatasetID, permission.OperationUpdate, permission.OperationUpdate); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return addChunkError{code: code, message: permissionErr.Error(), cause: permissionErr}
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return addChunkError{code: common.CodeDataError, message: "`content` is required"}
	}
	// A brand new chunk has no stored image reference to grandfather in, so any
	// external image source in its text is an addition: like an edit, it has to
	// upload the image through `image_base64`.
	if err := validateEditedContent("", req.Content); err != nil {
		return addChunkError{code: common.CodeArgumentError, message: err.Error()}
	}
	if len(content) > maxEditedChunkLength {
		return addChunkError{
			code:    common.CodeArgumentError,
			message: fmt.Sprintf("`content` exceeds %d bytes; split it into several chunks", maxEditedChunkLength),
		}
	}
	if req.TagFeas != nil {
		if _, err := validateTagFeatures(req.TagFeas); err != nil {
			return addChunkError{code: common.CodeDataError, message: "`tag_feas` " + err.Error()}
		}
	}
	// image_base64 is pure validation with no I/O; reject malformed input
	// inline instead of failing silently in the background write.
	if _, _, err := validateImageUpdateFields(nil, req.ImageBase64); err != nil {
		return addChunkError{code: common.CodeDataError, message: err.Error()}
	}
	// The background write derives fields through the document's DSL. A
	// pipeline with no reachable Tokenizer cannot derive a chunk's search
	// fields, so reject synchronously instead of acknowledging a write that
	// the background task can never complete.
	if err := s.checkChunkEditableDSL(ctx, doc); err != nil {
		return addChunkError{code: common.CodeArgumentError, message: "chunk add requires a pipeline with a reachable Tokenizer: " + err.Error()}
	}
	return nil
}

// chunkLookupState distinguishes a missing row (a deterministic error the
// precheck must report synchronously) from a read failure (transient; the
// background write re-reads authoritatively and reports it there).
type chunkLookupState int

const (
	chunkLookupSkipped chunkLookupState = iota // no engine or read failed: defer to write
	chunkLookupMissing                         // engine authoritatively has no row
	chunkLookupFound
)

// storedChunkForEdit reads the engine row of the chunk being edited so the
// synchronous precheck can (a) verify the row belongs to the requested
// document — a check the pre-async UpdateChunk did inline — and (b) apply the
// same external-image grandfather rule as the background write. One read
// serves both, keeping the foreground and background views consistent.
func (s *ChunkService) storedChunkForEdit(ctx context.Context, req *service.UpdateChunkRequest) (map[string]interface{}, chunkLookupState) {
	if s.docEngine == nil {
		return nil, chunkLookupSkipped
	}
	kb, err := s.getKnowledgebaseByID(ctx, req.DatasetID)
	if err != nil || kb == nil {
		return nil, chunkLookupSkipped
	}
	indexName := fmt.Sprintf("ragflow_%s", kb.TenantID)
	raw, err := s.docEngine.GetChunk(ctx, indexName, req.ChunkID, []string{req.DatasetID})
	if err != nil {
		return nil, chunkLookupSkipped
	}
	existing, ok := raw.(map[string]interface{})
	if !ok || existing == nil {
		return nil, chunkLookupMissing
	}
	return existing, chunkLookupFound
}

// PrecheckUpdateChunk validates an edit request synchronously. Content edits
// are checked against the stored row so an already-present external image is
// not rejected. Kept separate from the write so the handler can reject a bad
// request before dispatching it.
func (s *ChunkService) PrecheckUpdateChunk(ctx context.Context, req *service.UpdateChunkRequest) error {
	if req == nil || req.ChunkID == "" {
		return updateChunkError{code: common.CodeArgumentError, message: "chunk_id is required"}
	}
	docDAO := dao.NewDocumentDAO()
	doc, err := docDAO.GetByID(ctx, dao.DB, req.DocumentID)
	if err != nil || doc == nil {
		return updateChunkError{code: common.CodeDataError, message: "document not found"}
	}
	if doc.KbID != req.DatasetID {
		return updateChunkError{code: common.CodeDataError, message: "document does not belong to this dataset"}
	}
	if err := service.CheckDocumentWrite(ctx, req.DocumentID, req.DatasetID, permission.OperationUpdate, permission.OperationUpdate); err != nil {
		return err
	}
	// Verify ownership synchronously for every edit, not just edits that change
	// the body. UpdateChunk checks this against the engine row in the background;
	// without the same check here a PATCH aimed at another document's chunk is
	// acknowledged with code 0 and the rejection is only ever logged.
	existing, state := s.storedChunkForEdit(ctx, req)
	if state == chunkLookupMissing {
		return updateChunkError{code: common.CodeDataError, message: "chunk not found: " + req.ChunkID}
	}
	if state == chunkLookupFound {
		if docID, ok := existing["doc_id"].(string); !ok || docID != req.DocumentID {
			return updateChunkError{code: common.CodeDataError, message: "chunk not found"}
		}
	}
	if req.Content != nil {
		// Judge the edit against the chunk's stored body, exactly as UpdateChunk
		// does. Passing "" here would reject image sources an older parser left
		// in the row, trapping the chunk: the precheck would refuse the edit
		// before the background write (which tolerates those sources) ran.
		storedContent := ""
		if existing != nil {
			storedContent = chunkStoredContent(existing)
		}
		if err := validateEditedContent(storedContent, *req.Content); err != nil {
			return updateChunkError{code: common.CodeArgumentError, message: err.Error()}
		}
		if err := validateChunkContentLength(*req.Content); err != nil {
			return updateChunkError{code: common.CodeArgumentError, message: err.Error()}
		}
	}
	if req.TagFeas != nil {
		if _, err := validateTagFeatures(req.TagFeas); err != nil {
			return updateChunkError{code: common.CodeArgumentError, message: "`tag_feas` " + err.Error()}
		}
	}
	// Image mode/base64 are pure validations with no I/O; reject them inline
	// instead of acknowledging the edit and logging a failure in the background.
	if _, _, err := validateImageUpdateFields(req.ImageUpdateMode, req.ImageBase64); err != nil {
		return updateChunkError{code: common.CodeDataError, message: err.Error()}
	}
	// deterministic edition-level rejections that beginChunkEditEE would only
	// raise in the background must reach the caller synchronously.
	if err := s.precheckExpectedVersionEE(req.ExpectedVersion); err != nil {
		return err
	}
	// The background write derives fields through the document's DSL. Reject a
	// pipeline with no reachable Tokenizer here rather than after the ack.
	if err := s.checkChunkEditableDSL(ctx, doc); err != nil {
		return updateChunkError{code: common.CodeArgumentError, message: "chunk edit requires a pipeline with a reachable Tokenizer: " + err.Error()}
	}
	return nil
}

// noRefreshChunkInserter is the narrow interface an engine may implement to
// write chunks without forcing an index refresh. Mirrors the ingestion path's
// equivalent in internal/ingestion/task/pipeline_executor.go.
type noRefreshChunkInserter interface {
	InsertChunksNoRefresh(ctx context.Context, chunks []map[string]interface{}, baseName string, datasetID string, language string) ([]string, error)
}

// insertChunksForBackground is the write path for chunk add/edit work that runs
// off the request goroutine. The plain InsertChunks uses refresh=wait_for (the
// synchronous API contract, so a caller reading straight back sees the row);
// in a background task that refresh races the foreground polling the same
// index and can surface as a transient no_shard_available/500. Engines that
// offer a no-refresh insert (Elasticsearch/OpenSearch) use it; others fall back
// to the plain insert, since they have no forced refresh to race.
func insertChunksForBackground(eng engine.DocEngine, ctx context.Context, chunks []map[string]interface{}, baseName string, datasetID string, language string) ([]string, error) {
	if bulk, ok := eng.(noRefreshChunkInserter); ok {
		return bulk.InsertChunksNoRefresh(ctx, chunks, baseName, datasetID, language)
	}
	return eng.InsertChunks(ctx, chunks, baseName, datasetID, language)
}

func (s *ChunkService) AddChunk(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error) {
	if err := s.PrecheckAddChunk(ctx, req); err != nil {
		return nil, err
	}
	if err := service.CheckDatasetReembedding(ctx, dao.DB, req.DatasetID); err != nil {
		return nil, err
	}
	kb, err := s.getKnowledgebaseByID(ctx, req.DatasetID)
	if err != nil || kb == nil {
		return nil, addChunkError{code: common.CodeNotFound, message: "Resource not found"}
	}
	doc, err := s.documentDAO.GetByDocumentIDAndDatasetID(ctx, dao.DB, req.DocumentID, req.DatasetID)
	if err != nil || doc == nil {
		return nil, addChunkError{code: common.CodeDataError, message: fmt.Sprintf("you don't own the document %s", req.DocumentID)}
	}

	var tagFeas map[string]float64
	if req.TagFeas != nil {
		tagFeas, err = validateTagFeatures(req.TagFeas)
		if err != nil {
			return nil, addChunkError{code: common.CodeDataError, message: "`tag_feas` " + err.Error()}
		}
	}

	chunkID := common.ChunkID(req.DocumentID, req.Content)
	// Serialize concurrent writes to the same chunk (see UpdateChunk).
	lock, lockErr := acquireChunkEditLock(ctx, chunkID)
	if lockErr != nil {
		return nil, lockErr
	}
	defer releaseChunkEditLock(chunkID)
	defer lock.unlock()
	indexName := fmt.Sprintf("ragflow_%s", kb.TenantID)
	language := datasetLanguageOf(kb)
	questionKwd := filterTrimmedStrings(req.Questions)

	now := time.Now()
	docName := ""
	if doc.Name != nil {
		docName = *doc.Name
	}
	importantKeywords := filterTrimmedStrings(req.ImportantKeywords)

	// Append the manual chunk after the document's existing source chunks. The
	// value stays inside the source range [0, common.ParentChunkOrderBase) so the
	// new chunk keeps listing before the parent rows MaterializeParentChunks
	// created for this document.
	chunkOrder := s.nextSourceChunkOrder(ctx, indexName, req.DatasetID, req.DocumentID)

	// Only engine-owned and identity fields are set here. Derived fields
	// (tokens, keyword token columns, vector) come from the SAME post-chunker
	// stage an edit uses, so a manually added chunk is indexed identically to a
	// parsed one. Keep important_kwd/question_kwd: the projection hands them to
	// the Tokenizer, which exports them back with their token columns.
	chunkData := map[string]interface{}{
		"id":                   chunkID,
		"content_with_weight":  req.Content,
		"doc_type_kwd":         "text", // default to text; the image branch below overrides it
		"chunk_order_int":      chunkOrder,
		"important_kwd":        importantKeywords,
		"question_kwd":         questionKwd,
		"create_time":          now.Format("2006-01-02 15:04:05"),
		"create_timestamp_flt": float64(now.UnixNano()) / float64(time.Second),
		"kb_id":                req.DatasetID,
		"docnm_kwd":            docName,
		"doc_id":               req.DocumentID,
	}
	if req.TagKwd != nil {
		// Only persist `tag_kwd` when the caller actually supplied it so untagged
		// chunks do not carry an empty tag field at write time.
		chunkData["tag_kwd"] = req.TagKwd
	}
	if tagFeas != nil {
		chunkData["tag_feas"] = tagFeas
	}
	if kb.Pagerank != 0 {
		// Stamp the dataset's pagerank on a manually added chunk; skipping it
		// would leave the chunk ranked at 0 until the setting is re-saved.
		chunkData[common.PAGERANK_FLD] = kb.Pagerank
	}

	if req.ImageBase64 != nil {
		_, imageBinary, err := validateImageUpdateFields(nil, req.ImageBase64)
		if err != nil {
			return nil, addChunkError{code: common.CodeDataError, message: err.Error()}
		}
		objectKey, storeErr := s.storeChunkImage(ctx, req.DatasetID, chunkID, "", imageBinary, imageUpdateModeAppend)
		if storeErr != nil {
			common.Error("Failed to store chunk image", storeErr,
				zap.String("dataset_id", req.DatasetID),
				zap.String("chunk_id", chunkID),
				zap.String("mode", imageUpdateModeAppend))
			return nil, addChunkError{code: common.CodeDataError, message: "Failed to store chunk image: " + storeErr.Error()}
		}
		chunkData["img_id"] = fmt.Sprintf("%s-%s", req.DatasetID, objectKey)
		chunkData["doc_type_kwd"] = "image"
	}

	// Derive tokens, keyword token columns and the vector through the shared
	// DSL-driven stage — the exact path UpdateChunk uses. A failure aborts
	// before any row is inserted, so no chunk is stored with missing derived
	// fields. existing is empty for a brand-new chunk.
	derive := s.postProcessDerivedFunc
	if derive == nil {
		derive = s.deriveFieldsFromDSL
	}
	if err := derive(ctx, doc, kb, language, chunkData, nil); err != nil {
		return nil, addChunkError{code: common.CodeServerError, message: "failed to derive the new chunk fields, nothing was saved: " + err.Error()}
	}

	ctx, cancel := context.WithTimeout(ctx, 600*time.Second)
	defer cancel()
	// A write that died between its history and the engine left a note; apply it
	// first, so the insert below lands on a store that agrees with the timeline.
	document.SweepChunkWriteIntents(ctx, s.docEngine, req.DocumentID)
	// The baseline is anchored at the dataset version the add produces, so both -
	// and the note of the engine write - commit before the insert lands. A restore
	// replays the chunk history and only knows the chunks its timeline has, so a
	// chunk without a baseline row would be missing from every restored version
	// that held it, and a version written only after the insert would leave a chunk
	// no timeline mentions. The order is the other half of that: an insert the
	// engine refused takes the version and its note back, and a process that dies
	// in between leaves the note for the sweep to apply the body from.
	finish, historyVersion, err := s.beginChunkAddEE(ctx, req.DatasetID, kb.TenantID, req.DocumentID, chunkID, chunkData,
		chunkSnapshotMeta(kb, datasetLanguageOf(kb)))
	if err != nil {
		return nil, chunkHistoryWriteError(ctx, "add", req.DatasetID, req.DocumentID, chunkID, err)
	}
	// Reserve the count before writing the vector, after the baseline is open:
	// the conditional update is the serialization point against an embedding
	// switch. Once this add has counted the chunk the dataset is no longer empty,
	// so a switch cannot commit in the window between writing the vector and
	// counting it. That removes the need to withdraw a row from the engine —
	// delete-by-query may miss a no-refresh insert, is process-local to guard,
	// and cannot be retried on a spent context. If the switch won first, the
	// reservation fails and no row is written at all.
	tokenNum := int64(s.numTokens(req.Content))
	if err = s.commitAddedChunk(req.DocumentID, req.DatasetID, kb.EmbdID, tokenNum); err != nil {
		if finish != nil {
			_ = finish(err)
		}
		return nil, addChunkError{code: common.CodeServerError, message: fmt.Sprintf("count the new chunk: %v", err)}
	}
	if _, err = insertChunksForBackground(s.docEngine, ctx, []map[string]interface{}{chunkData}, indexName, req.DatasetID, datasetLanguageOf(kb)); err != nil {
		// An error raised after the engine accepted the request does not prove
		// the row was left out, and the store cannot settle it either: a
		// no-refresh insert stays invisible to search until the next refresh.
		// Keep the reservation in that case, so the dataset stays non-empty and
		// an embedding switch cannot commit while a row carrying the old model's
		// vector may exist. The count then includes a chunk that may not be
		// stored; over-counting is recoverable, a stale vector behind a new
		// embedding binding is not.
		if errors.Is(err, types.ErrInsertOutcomeUnknown) {
			common.Warn("Kept the reserved chunk count after an insert with unknown outcome",
				zap.String("dataset_id", req.DatasetID), zap.String("document_id", req.DocumentID), zap.Error(err))
			if finish != nil {
				_ = finish(err)
			}
			return nil, addChunkError{code: common.CodeServerError, message: fmt.Sprintf("insert chunk: %v", err)}
		}
		// The engine rejected the write, so release the count with the same kind
		// of deterministic DB update that reserved it. No engine row was stored.
		if rbErr := s.decrementChunkStats(req.DocumentID, req.DatasetID, tokenNum, 1, 0); rbErr != nil {
			common.Warn("Failed to release the reserved chunk count after insert failure",
				zap.String("dataset_id", req.DatasetID), zap.String("document_id", req.DocumentID), zap.Error(rbErr))
		}
		if finish != nil {
			_ = finish(err)
		}
		return nil, addChunkError{code: common.CodeServerError, message: fmt.Sprintf("insert chunk: %v", err)}
	}
	// The version committed before the insert, so this hook has no commit left to
	// make; it drops the note the history came with, which is what keeps a landed
	// write from being applied a second time by a sweep.
	if finish != nil {
		_ = finish(nil)
	}

	s.markWikiDirty(ctx, kb.TenantID, req.DatasetID, req.DocumentID, []string{chunkID}, historyVersion)

	renamedChunk := map[string]interface{}{
		"id":                 chunkID,
		"content":            req.Content,
		"document_id":        req.DocumentID,
		"document":           docName,
		"important_keywords": importantKeywords,
		"questions":          questionKwd,
		"dataset_id":         req.DatasetID,
		"create_timestamp":   chunkData["create_timestamp_flt"],
		"create_time":        chunkData["create_time"],
	}
	if tagKwd, ok := chunkData["tag_kwd"]; ok {
		renamedChunk["tag_kwd"] = tagKwd
	}
	if imgID, ok := chunkData["img_id"]; ok {
		renamedChunk["image_id"] = imgID
	}

	return &service.AddChunkResponse{Chunk: renamedChunk}, nil
}

func (s *ChunkService) markWikiDirty(ctx context.Context, tenantID, datasetID, documentID string, chunkIDs []string, sourceVersion int64) {
	if s.markWikiDirtyFunc != nil {
		s.markWikiDirtyFunc(tenantID, datasetID, documentID, chunkIDs, sourceVersion)
		return
	}
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := knowledge_compile.MarkWikiDocumentDirty(markCtx, tenantID, datasetID, documentID, chunkIDs, sourceVersion); err != nil {
		common.Warn("chunk mutation: failed to schedule Wiki refresh",
			zap.String("document_id", documentID), zap.Error(err))
	}
}

// chunkNotFoundError marks a chunk that is not visible to the requested
// route. It is a missing resource (404), not a server fault: the handler can
// map it to CodeNotFound instead of the blanket 500 that previously surfaced
// as a "chunk not found" error toast to the user.
type chunkNotFoundError struct {
	message string
}

func (e chunkNotFoundError) Error() string {
	return e.message
}

func (e chunkNotFoundError) Code() common.ErrorCode {
	return common.CodeNotFound
}

type addChunkError struct {
	code    common.ErrorCode
	message string
	cause   error
}

type updateChunkError struct {
	code    common.ErrorCode
	message string
}

func (e updateChunkError) Error() string {
	return e.message
}

func (e updateChunkError) Code() common.ErrorCode {
	return e.code
}

func (e addChunkError) Error() string {
	return e.message
}

func (e addChunkError) Unwrap() error {
	return e.cause
}

func (e addChunkError) Code() common.ErrorCode {
	return e.code
}

// chunkHistoryWriteError reports a chunk write its version history stopped.
//
// The history commits before the content, so a failure here means the engine was
// never called and nothing changed: the call can simply be retried. The message
// says that outright, because the same failure status also covers a refused
// engine write, and the two send a reader to opposite systems - the metadata
// database against the document engine.
//
// A cause that carries its own code is not that failure and is returned as it is:
// a stale expected_version is a 409 the caller must read against its own page, and
// a negative one is a 400. Both are refused before the history is touched, so
// calling either a history write failure would misname the answer and put an
// error in the log every time two users save the same chunk.
func chunkHistoryWriteError(ctx context.Context, action, datasetID, documentID, chunkID string, cause error) error {
	var coded interface{ Code() common.ErrorCode }
	if errors.As(cause, &coded) {
		return cause
	}
	common.ErrorCtx(ctx, "Chunk "+action+": failed to record the version history, the content was not written",
		cause,
		zap.String("dataset_id", datasetID),
		zap.String("document_id", documentID),
		zap.String("chunk_id", chunkID))
	return fmt.Errorf("chunk %s rejected: the version history write failed, so nothing was written to the content store and the document engine was never called: %w",
		action, cause)
}

func validateTagFeatures(raw interface{}) (map[string]float64, error) {
	parsed, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("must be an object mapping string tags to finite numeric scores")
	}
	cleaned := make(map[string]float64, len(parsed))
	for key, value := range parsed {
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, fmt.Errorf("keys must be non-empty strings")
		}
		switch typed := value.(type) {
		case float64:
			if math.IsNaN(typed) || math.IsInf(typed, 0) || typed <= 0 {
				return nil, fmt.Errorf("values must be finite numbers greater than 0")
			}
			cleaned[key] = typed
		case float32:
			if math.IsNaN(float64(typed)) || math.IsInf(float64(typed), 0) || typed <= 0 {
				return nil, fmt.Errorf("values must be finite numbers greater than 0")
			}
			cleaned[key] = float64(typed)
		case int:
			if typed <= 0 {
				return nil, fmt.Errorf("values must be finite numbers greater than 0")
			}
			cleaned[key] = float64(typed)
		case int8:
			if typed <= 0 {
				return nil, fmt.Errorf("values must be finite numbers greater than 0")
			}
			cleaned[key] = float64(typed)
		case int16:
			if typed <= 0 {
				return nil, fmt.Errorf("values must be finite numbers greater than 0")
			}
			cleaned[key] = float64(typed)
		case int32:
			if typed <= 0 {
				return nil, fmt.Errorf("values must be finite numbers greater than 0")
			}
			cleaned[key] = float64(typed)
		case int64:
			if typed <= 0 {
				return nil, fmt.Errorf("values must be finite numbers greater than 0")
			}
			cleaned[key] = float64(typed)
		default:
			return nil, fmt.Errorf("values must be finite numbers greater than 0")
		}
	}
	return cleaned, nil
}

func decodeChunkImageBase64(raw string) ([]byte, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("`image_base64` must be a non-empty string")
	}
	imageBinary, err := base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid `image_base64`")
	}
	if len(imageBinary) == 0 {
		return nil, fmt.Errorf("`image_base64` is empty")
	}
	return imageBinary, nil
}

const (
	imageUpdateModeAppend  = "append"
	imageUpdateModeReplace = "replace"
	imageUpdateModeRemove  = "remove"
)

// parseImageUpdateMode resolves the image update mode, defaulting to append
// when the caller leaves it out (Python: chunk_api._parse_image_update_mode).
func parseImageUpdateMode(raw *string) (string, error) {
	if raw == nil {
		return imageUpdateModeAppend, nil
	}
	switch mode := strings.ToLower(strings.TrimSpace(*raw)); mode {
	case imageUpdateModeAppend, imageUpdateModeReplace, imageUpdateModeRemove:
		return mode, nil
	default:
		return "", fmt.Errorf("`image_update_mode` must be one of: append, replace, remove")
	}
}

// validateImageUpdateFields checks caller-supplied image fields without any
// I/O and returns the resolved mode plus decoded bytes. It is the single
// source of truth for image validation: the synchronous precheck calls it to
// reject malformed input inline, and the background write calls it again to
// obtain the bytes to store. Both paths therefore agree on what is valid.
func validateImageUpdateFields(mode, imageBase64 *string) (string, []byte, error) {
	if mode == nil && imageBase64 == nil {
		return imageUpdateModeAppend, nil, nil
	}
	resolved, err := parseImageUpdateMode(mode)
	if err != nil {
		return "", nil, err
	}
	// remove drops the stored image; it never needs bytes and ignores any
	// image_base64 the caller may also have sent.
	if resolved == imageUpdateModeRemove {
		return resolved, nil, nil
	}
	if imageBase64 == nil {
		return "", nil, fmt.Errorf("`image_base64` is required when `image_update_mode` is `append` or `replace`")
	}
	imageBinary, err := decodeChunkImageBase64(*imageBase64)
	if err != nil {
		return "", nil, err
	}
	return resolved, imageBinary, nil
}

func filterTrimmedStrings(values []string) []string {
	filtered := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			filtered = append(filtered, trimmed)
		}
	}
	return filtered
}

func (s *ChunkService) numTokens(text string) int {
	if s.numTokensFunc != nil {
		return s.numTokensFunc(text)
	}
	return tokenizer.NumTokensFromString(text)
}

// errDatasetEmbeddingChanged reports that the dataset switched its embedding
// model while a chunk was being added, so the vector derived for that chunk
// belongs to a model the dataset no longer uses.
var errDatasetEmbeddingChanged = errors.New("the dataset's embedding model changed while the chunk was being added; retry the request")

// commitAddedChunk moves the chunk counters for a chunk that is already written
// to the engine, but only while the dataset is still bound to the model that
// derived its vector. The conditional update is the serialisation point against
// commitEmbeddingBinding, which updates the same row and only matches a dataset
// with no chunks: a switch that committed first leaves a different embd_id here
// and the add reports errDatasetEmbeddingChanged, while an add that commits
// first leaves a non-zero chunk count there and the switch reports the dataset
// as no longer empty.
func (s *ChunkService) commitAddedChunk(docID, kbID, embdID string, tokenNum int64) error {
	if s.incrementChunkStatsFunc != nil {
		return s.incrementChunkStatsFunc(docID, kbID, tokenNum, 1, 0)
	}
	return dao.DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&entity.Knowledgebase{}).
			Where("id = ? AND embd_id = ?", kbID, embdID).
			Updates(map[string]interface{}{
				"token_num":       gorm.Expr("token_num + ?", tokenNum),
				"chunk_num":       gorm.Expr("chunk_num + ?", 1),
				"chunk_write_seq": gorm.Expr("chunk_write_seq + 1"),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			var found int64
			if err := tx.Model(&entity.Knowledgebase{}).Where("id = ?", kbID).Count(&found).Error; err != nil {
				return err
			}
			if found == 0 {
				return fmt.Errorf("knowledgebase not found")
			}
			return errDatasetEmbeddingChanged
		}
		result = tx.Model(&entity.Document{}).
			Where("id = ? AND kb_id = ?", docID, kbID).
			Updates(map[string]interface{}{
				"token_num": gorm.Expr("token_num + ?", tokenNum),
				"chunk_num": gorm.Expr("chunk_num + ?", 1),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("document not found")
		}
		return nil
	})
}

func (s *ChunkService) incrementChunkStats(docID, kbID string, tokenNum, chunkNum int64, duration float64) error {
	if s.incrementChunkStatsFunc != nil {
		return s.incrementChunkStatsFunc(docID, kbID, tokenNum, chunkNum, duration)
	}
	return dao.DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&entity.Document{}).
			Where("id = ? AND kb_id = ?", docID, kbID).
			Updates(map[string]interface{}{
				"token_num":        gorm.Expr("token_num + ?", tokenNum),
				"chunk_num":        gorm.Expr("chunk_num + ?", chunkNum),
				"process_duration": gorm.Expr("process_duration + ?", duration),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("document not found")
		}

		kbUpdates := map[string]interface{}{
			"token_num": gorm.Expr("token_num + ?", tokenNum),
			"chunk_num": gorm.Expr("chunk_num + ?", chunkNum),
		}
		if chunkNum != 0 {
			// A chunk reservation also advances the write sequence the model
			// switch compares, so a delete and an add that restore the count
			// still read as a change.
			kbUpdates["chunk_write_seq"] = gorm.Expr("chunk_write_seq + 1")
		}
		result = tx.Model(&entity.Knowledgebase{}).
			Where("id = ?", kbID).
			Updates(kbUpdates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("knowledgebase not found")
		}
		return nil
	})
}

func (s *ChunkService) decrementChunkStats(docID, kbID string, tokenNum, chunkNum int64, duration float64) error {
	if s.decrementChunkStatsFunc != nil {
		return s.decrementChunkStatsFunc(docID, kbID, tokenNum, chunkNum, duration)
	}
	return dao.DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&entity.Document{}).
			Where("id = ? AND kb_id = ?", docID, kbID).
			Updates(map[string]interface{}{
				"token_num":        gorm.Expr("CASE WHEN token_num - ? >= 0 THEN token_num - ? ELSE 0 END", tokenNum, tokenNum),
				"chunk_num":        gorm.Expr("CASE WHEN chunk_num - ? >= 0 THEN chunk_num - ? ELSE 0 END", chunkNum, chunkNum),
				"process_duration": gorm.Expr("CASE WHEN process_duration + ? >= 0 THEN process_duration + ? ELSE 0 END", duration, duration),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("document not found")
		}

		result = tx.Model(&entity.Knowledgebase{}).
			Where("id = ?", kbID).
			Updates(map[string]interface{}{
				"token_num": gorm.Expr("CASE WHEN token_num - ? >= 0 THEN token_num - ? ELSE 0 END", tokenNum, tokenNum),
				"chunk_num": gorm.Expr("CASE WHEN chunk_num - ? >= 0 THEN chunk_num - ? ELSE 0 END", chunkNum, chunkNum),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("knowledgebase not found")
		}
		return nil
	})
}

// chunkImageObjectKey names the object an image payload is stored under. The
// digest makes the key content-addressed: writing a different picture produces
// a new object instead of overwriting the one an older chunk version points at,
// which is what lets a version restore bring the earlier picture back.
func chunkImageObjectKey(chunkID string, imageBinary []byte) string {
	sum := sha256.Sum256(imageBinary)
	return chunkID + "-" + hex.EncodeToString(sum[:8])
}

// An image ID ("<bucket>-<object key>") names its storage key through
// chunkversion.ImageObjectName: the picture store here and the version purge in the
// dataset cleanup have to derive the same key.

// storeChunkImage writes imageBinary to object storage and returns the object
// key it can be fetched from. In append mode the chunk's current picture
// (currentImageID) is stacked above the new one; replace mode writes the new
// picture alone (Python: api/utils/image_utils.store_chunk_image). Keys are
// content-addressed, so neither mode touches the object an older version
// refers to. Every mode holds the same per-chunk lock: a replace landing
// between an append's read and write would otherwise be overwritten by the
// merged image.
func (s *ChunkService) storeChunkImage(ctx context.Context, bucket, chunkID, currentImageID string, imageBinary []byte, mode string) (string, error) {
	if s.storeChunkImageFunc != nil {
		return s.storeChunkImageFunc(bucket, chunkID, currentImageID, imageBinary, mode)
	}
	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		return "", fmt.Errorf("storage not initialized")
	}
	lockKey := bucket + "/" + chunkID
	lock := acquireChunkImageLock(lockKey)
	lock.mu.Lock()
	defer func() {
		lock.mu.Unlock()
		releaseChunkImageLock(lockKey)
	}()

	stored := imageBinary
	if mode != imageUpdateModeReplace && currentImageID != "" {
		objectName := chunkversion.ImageObjectName(bucket, currentImageID)
		if storageImpl.ObjExist(ctx, bucket, objectName) {
			oldBinary, err := storageImpl.Get(ctx, bucket, objectName)
			if err != nil {
				return "", err
			}
			merged, err := stackChunkImages(oldBinary, imageBinary)
			if err != nil {
				return "", err
			}
			stored = merged
		}
	}

	objectKey := chunkImageObjectKey(chunkID, stored)
	if err := storageImpl.Put(ctx, bucket, objectKey, stored); err != nil {
		return "", err
	}
	return objectKey, nil
}

// stackChunkImages returns one JPEG holding the old picture above the new one.
// Append mode stacks instead of replacing, so an image chunk can accumulate the
// pictures of a multi-page table or a corrected screenshot.
func stackChunkImages(oldBinary, imageBinary []byte) ([]byte, error) {
	oldImage, _, err := image.Decode(bytes.NewReader(oldBinary))
	if err != nil {
		return nil, err
	}
	newImage, _, err := image.Decode(bytes.NewReader(imageBinary))
	if err != nil {
		return nil, err
	}
	oldBounds, newBounds := oldImage.Bounds(), newImage.Bounds()
	width := oldBounds.Dx()
	if newBounds.Dx() > width {
		width = newBounds.Dx()
	}
	height := oldBounds.Dy() + newBounds.Dy()
	combined := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(combined, combined.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(combined, oldBounds, oldImage, oldBounds.Min, draw.Src)
	draw.Draw(combined, image.Rect(0, oldBounds.Dy(), newBounds.Dx(), oldBounds.Dy()+newBounds.Dy()), newImage, newBounds.Min, draw.Src)

	var buf bytes.Buffer
	if err = jpeg.Encode(&buf, combined, nil); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// removeChunkImage drops one stored image object, tolerating a missing object
// (Python: api/utils/image_utils.remove_chunk_image). objectKey is the storage
// key, i.e. an image ID without its "<bucket>-" prefix. It takes the same
// per-chunk lock as storeChunkImage so a delete cannot slip into an append's
// read-modify-write, and the version cleanup uses it to drop the objects of the
// history it is deleting.
func (s *ChunkService) removeChunkImage(ctx context.Context, bucket, objectKey string) error {
	if s.removeChunkImageFunc != nil {
		return s.removeChunkImageFunc(bucket, objectKey)
	}
	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		return fmt.Errorf("storage not initialized")
	}
	lockKey := bucket + "/" + objectKey
	lock := acquireChunkImageLock(lockKey)
	lock.mu.Lock()
	defer func() {
		lock.mu.Unlock()
		releaseChunkImageLock(lockKey)
	}()

	if !storageImpl.ObjExist(ctx, bucket, objectKey) {
		return nil
	}
	return storageImpl.Remove(ctx, bucket, objectKey)
}

func acquireChunkImageLock(key string) *chunkImageLock {
	chunkImageLocks.Lock()
	defer chunkImageLocks.Unlock()

	lock := chunkImageLocks.locks[key]
	if lock == nil {
		lock = &chunkImageLock{}
		chunkImageLocks.locks[key] = lock
	}
	lock.refs++
	return lock
}

func releaseChunkImageLock(key string) {
	chunkImageLocks.Lock()
	defer chunkImageLocks.Unlock()

	lock := chunkImageLocks.locks[key]
	if lock == nil {
		return
	}
	lock.refs--
	if lock.refs == 0 {
		delete(chunkImageLocks.locks, key)
	}
}

// datasetLanguageOf is the dataset's language, or "" when unset. A query is
// folded the way its dataset was indexed, and on engines whose fulltext
// analyzer is fixed when the chunk store is created a write that may create it
// has to carry the language too.
func datasetLanguageOf(kb *entity.Knowledgebase) string {
	if kb == nil || kb.Language == nil {
		return ""
	}
	return *kb.Language
}

// chunkEditLocks serializes async writes to the same chunk. Because add/edit
// now run in background goroutines, two edits to one chunk can otherwise finish
// out of order and the earlier one overwrites the later. The registry mirrors
// chunkImageLocks: entries are removed when no writer holds them.
var chunkEditLocks = struct {
	sync.Mutex
	locks map[string]*chunkEditLock
}{locks: make(map[string]*chunkEditLock)}

// chunkEditLock is held through a channel so a waiter can stop waiting: an edit
// holds it across DSL loading, engine writes and an LLM call, and a request whose
// client is gone must not keep a connection open behind one of those.
type chunkEditLock struct {
	refs int
	sem  chan struct{}
}

// acquireChunkEditLock registers this writer and waits for the chunk. The caller
// releases in a defer, including when the wait itself fails.
func acquireChunkEditLock(ctx context.Context, key string) (*chunkEditLock, error) {
	chunkEditLocks.Lock()
	lock := chunkEditLocks.locks[key]
	if lock == nil {
		lock = &chunkEditLock{sem: make(chan struct{}, 1)}
		chunkEditLocks.locks[key] = lock
	}
	lock.refs++
	chunkEditLocks.Unlock()

	select {
	case lock.sem <- struct{}{}:
		return lock, nil
	case <-ctx.Done():
		releaseChunkEditLock(key)
		return nil, fmt.Errorf("chunk %s: waiting for an edit already in flight: %w", key, ctx.Err())
	}
}

func (l *chunkEditLock) unlock() { <-l.sem }

func releaseChunkEditLock(key string) {
	chunkEditLocks.Lock()
	defer chunkEditLocks.Unlock()
	lock := chunkEditLocks.locks[key]
	if lock == nil {
		return
	}
	lock.refs--
	if lock.refs == 0 {
		delete(chunkEditLocks.locks, key)
	}
}

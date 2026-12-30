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

	"ragflow/internal/dao"
	"ragflow/internal/permission"
	"slices"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"
	"ragflow/internal/service/nlp"
)

func (d *DatasetService) SearchDataset(ctx context.Context, datasetID string, req *service.SearchDatasetRequest) (*service.SearchDatasetsResponse, error) {
	if datasetID == "" {
		return nil, fmt.Errorf("dataset_id is required")
	}
	return d.SearchDatasets(ctx, req.ToSearchDatasetsRequest(datasetID))
}

func (d *DatasetService) SearchDatasets(ctx context.Context, req *service.SearchDatasetsRequest) (*service.SearchDatasetsResponse, error) {
	if req.Question == "" {
		return nil, fmt.Errorf("question is required")
	}
	if len(req.DatasetIDs) == 0 {
		return nil, fmt.Errorf("dataset_ids is required")
	}
	if err := service.ValidateKnowledgeCompilationScope(req.KnowledgeCompilationScope); err != nil {
		return nil, err
	}
	userID := permission.UserIDFromContext(ctx)
	common.Info("SearchDatasets started", zap.String("userID", userID), zap.Any("datasets", req.DatasetIDs), zap.String("question", req.Question))

	page := common.DefaultPage
	if req.Page != nil {
		page = *req.Page
	}
	pageSize := common.DefaultPageSize
	if req.PageSize != nil {
		pageSize = *req.PageSize
	} else if req.Size != nil {
		pageSize = *req.Size
	}
	rerankCandidatesCount := 64
	if req.RerankCandidatesCount != nil {
		rerankCandidatesCount = *req.RerankCandidatesCount
	}
	similarityThreshold := 0.2
	if req.SimilarityThreshold != nil {
		similarityThreshold = *req.SimilarityThreshold
	}
	vectorSimilarityWeight := 0.3
	if req.VectorSimilarityWeight != nil {
		vectorSimilarityWeight = *req.VectorSimilarityWeight
	}
	knnTopK := 1024
	if req.KNNTopK != nil {
		knnTopK = *req.KNNTopK
	} else if req.TopK != nil {
		knnTopK = *req.TopK
	}
	if knnTopK < 1 {
		knnTopK = 1
	} else if knnTopK > 2048 {
		knnTopK = 2048
	}
	knnNumCandidates := 2048
	if req.KNNNumCandidates != nil {
		knnNumCandidates = *req.KNNNumCandidates
	}
	keyword := false
	if req.Keyword != nil {
		keyword = *req.Keyword
	}
	searchID := ""
	if req.SearchID != nil {
		searchID = *req.SearchID
	}
	rerankID := ""
	if req.RerankID != nil {
		rerankID = *req.RerankID
	}

	question := req.Question
	datasetIDs := req.DatasetIDs
	metadataFilter := req.MetadataFilter
	if req.MetadataCondition != nil {
		manual := make([]interface{}, 0)
		if conditions, ok := req.MetadataCondition["conditions"].([]interface{}); ok {
			for _, item := range conditions {
				if condition, ok := item.(map[string]interface{}); ok {
					manual = append(manual, map[string]interface{}{"key": condition["name"], "op": condition["comparison_operator"], "value": condition["value"]})
				}
			}
		}
		metadataFilter = map[string]interface{}{"method": "manual", "logic": req.MetadataCondition["logic"], "manual": manual}
	}
	crossLanguages := req.CrossLanguages
	documentIDs := req.DocumentIDs
	if documentIDs == nil {
		documentIDs = req.DocIDs
	}

	modelFactory := service.NewModelFactory()

	// Access check for all datasets in one batch, preserving request order and
	// the first authorization error.
	loaded, loadErr := service.LoadAuthorizedKBs(ctx, dao.DB, permission.NewDatabaseChecker(dao.DB), d.kbDAO, datasetIDs, permission.OperationUse)
	if loadErr != nil {
		common.Warn("SearchDatasets access denied", zap.String("userID", userID), zap.Error(loadErr))
		_, permissionErr := permissionresponse.Normalize(loadErr)
		return nil, permissionErr
	}

	var tenantIDs []string
	kbRecords := make([]*entity.Knowledgebase, 0, len(loaded))
	seenTenants := make(map[string]bool)
	for i, kb := range loaded {
		if kb == nil {
			common.Warn("SearchDatasets dataset not found", zap.String("datasetID", datasetIDs[i]))
			return nil, fmt.Errorf("dataset %s not found", datasetIDs[i])
		}
		if !seenTenants[kb.TenantID] {
			seenTenants[kb.TenantID] = true
			tenantIDs = append(tenantIDs, kb.TenantID)
		}
		kbRecords = append(kbRecords, kb)
	}

	// Check if all kbs have the same embedding model
	if err := service.ValidateDatasetEmbeddingModels(ctx, dao.DB, kbRecords); err != nil {
		return nil, err
	}

	// Override request fields with values from saved search config
	var chatID string
	rerankCtx := permission.WithTenantID(ctx, tenantIDs[0])
	rerankFailoverTenantID := tenantIDs[0]
	if searchID != "" {
		if d.searchService == nil {
			common.Warn("Search service is not initialized for search_id", zap.String("searchID", searchID))
			return nil, fmt.Errorf("invalid search_id")
		}
		executionCtx, searchDetail, err := d.searchService.ResolveExecution(ctx, searchID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var coded *common.CodedError
			if errors.As(err, &coded) {
				return nil, err
			}
			if permissionresponse.IsPermissionError(err) {
				return nil, err
			}
			common.Warn("Invalid search_id", zap.String("searchID", searchID), zap.Error(err))
			return nil, fmt.Errorf("invalid search_id")
		}
		ctx = executionCtx
		rerankCtx = permission.WithTenantID(ctx, tenantIDs[0])
		if searchDetail == nil || len(searchDetail) == 0 {
			common.Warn("Invalid search_id", zap.String("searchID", searchID))
			return nil, fmt.Errorf("invalid search_id")
		}
		if searchConfig, ok := searchDetail["search_config"].(map[string]interface{}); ok && searchConfig != nil {
			tunables := applySavedSearchConfig(req, searchTunables{
				metadataFilter:         metadataFilter,
				similarityThreshold:    similarityThreshold,
				vectorSimilarityWeight: vectorSimilarityWeight,
				knnTopK:                knnTopK,
				rerankCandidatesCount:  rerankCandidatesCount,
				crossLanguages:         crossLanguages,
				keyword:                keyword,
				rerankID:               rerankID,
			}, searchConfig)
			metadataFilter = tunables.metadataFilter
			similarityThreshold = tunables.similarityThreshold
			vectorSimilarityWeight = tunables.vectorSimilarityWeight
			knnTopK = tunables.knnTopK
			rerankCandidatesCount = tunables.rerankCandidatesCount
			crossLanguages = tunables.crossLanguages
			keyword = tunables.keyword
			rerankID = tunables.rerankID
			chatID = tunables.chatID
			if req.RerankID == nil && rerankID != "" {
				searchTenantID, _ := searchDetail["tenant_id"].(string)
				searchTenantID = strings.TrimSpace(searchTenantID)
				if searchTenantID == "" {
					return nil, fmt.Errorf("search %s has no tenant", searchID)
				}
				rerankCtx = permission.WithIdentity(ctx, userID, searchTenantID)
				rerankFailoverTenantID = searchTenantID
			}
		} else {
			common.Warn("Invalid search_id: search_config missing or invalid", zap.String("searchID", searchID))
			return nil, fmt.Errorf("invalid search_id")
		}
	}
	knnNumCandidates = max(knnNumCandidates, knnTopK)

	// If meta_data_filter method is auto/semi_auto, resolve the chat model
	// reference for the filter's LLM call (gp- group failover applies).
	var filterChatRef *service.ChatModelRef
	if metadataFilter != nil {
		method, _ := metadataFilter["method"].(string)
		if method == "auto" || method == "semi_auto" {
			filterChatRef = &service.ChatModelRef{TenantID: tenantIDs[0], Ref: strings.TrimSpace(chatID), Factory: modelFactory}
		}
	}

	// Apply meta_data_filter to get filtered doc_ids
	var err error
	var docIDs []string
	if len(documentIDs) > 0 {
		docIDs = append([]string(nil), documentIDs...)
	}
	metadataApplied := false
	var manualCandidates []string
	if method, _ := metadataFilter["method"].(string); method == "manual" && len(docIDs) == 0 {
		// A bounded metadata selection can be intersected with the ACL in SQL,
		// avoiding a full readable-document list before the intersection.
		// The store is read lazily: the push-down normally answers this in one
		// query, and a read failure keeps the old behaviour (the shortcut is
		// skipped and the readable scope is resolved below instead).
		candidates, metaErr := service.ApplyMetaDataFilterWithLoader(ctx, metadataFilter,
			service.NewMetadataService().Loader(datasetIDs), question, nil, nil, datasetIDs)
		if metaErr == nil {
			manualCandidates = candidates
			const maxMetadataACLCandidates = 1000
			if len(manualCandidates) > 0 && len(manualCandidates) <= maxMetadataACLCandidates && manualCandidates[0] != service.NoMatchDocIDSentinel {
				readableIDs, err := service.ListReadableDocumentIDs(ctx, datasetIDs, manualCandidates)
				if err != nil {
					return nil, fmt.Errorf("failed to resolve readable documents: %w", err)
				}
				if len(readableIDs) > 0 {
					docIDs = readableIDs
					metadataApplied = true
				}
			}
		}
	}
	// coveredAllDocuments is set only when the readable list provably equals
	// every document row of the datasets, read in the same snapshot. The checks
	// below only narrow docIDs further, so a narrowed list can no longer stand
	// for the whole dataset and the flag is dropped when the length changes.
	coveredAllDocuments := false
	listedDocuments := 0
	if !metadataApplied {
		docIDs, coveredAllDocuments, err = service.ListReadableDocumentScope(ctx, datasetIDs, docIDs)
		listedDocuments = len(docIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve readable documents: %w", err)
		}
	}
	includeDatasetProducts := (req.IncludeCompiledChunks == nil || *req.IncludeCompiledChunks) && req.KnowledgeCompilationScope != "document"
	if len(docIDs) == 0 && !includeDatasetProducts {
		emptyLabels := map[string]float64{}
		return &service.SearchDatasetsResponse{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Labels: &emptyLabels, Total: 0}, nil
	}
	if !metadataApplied && len(docIDs) > 0 && manualCandidates != nil {
		matching := make(map[string]struct{}, len(manualCandidates))
		for _, id := range manualCandidates {
			matching[id] = struct{}{}
		}
		docIDs = slices.DeleteFunc(docIDs, func(id string) bool {
			_, matched := matching[id]
			return !matched
		})
		if len(docIDs) == 0 {
			docIDs = []string{service.NoMatchDocIDSentinel}
		}
	}
	if !metadataApplied && len(metadataFilter) > 0 && manualCandidates == nil && len(docIDs) > 0 {
		metadataSvc := service.NewMetadataService()
		// The store is read lazily. A read failure keeps the old behaviour: warn
		// and filter over an empty view (no results) rather than searching
		// unfiltered, which would return the documents the user excluded.
		load := func(ctx context.Context) (common.MetaData, []string, error) {
			flattedMeta, universe, err := metadataSvc.GetFlattedMetaByKBsWithDocIDs(ctx, datasetIDs)
			if err != nil {
				common.Warn("Failed to get flatted metadata, using empty metadata for filter", zap.Error(err))
				return make(common.MetaData), nil, nil
			}
			return flattedMeta, universe, nil
		}
		// nil means the metadata filter produced no scope at all, so the
		// request keeps the document scope it came with.
		if filteredDocIDs, _ := service.ApplyMetaDataFilterWithLoader(ctx, metadataFilter, load, question, filterChatRef, docIDs, datasetIDs); filteredDocIDs != nil {
			docIDs = filteredDocIDs
		}
	}
	if len(docIDs) == 0 && !includeDatasetProducts {
		emptyLabels := map[string]float64{}
		return &service.SearchDatasetsResponse{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Labels: &emptyLabels, Total: 0}, nil
	}

	// A whole-dataset search hands the engine every readable document id as a
	// doc_id terms filter, which exceeds the terms-query ceiling on a large
	// corpus. When the readable set provably covers the whole dataset, the id
	// list says nothing the kb_id filter does not already say, so drop it. A
	// partial grant keeps the list and with it the per-document restriction, and
	// so does any narrowing applied above: it can only shrink docIDs, so a
	// changed length means the list no longer stands for the dataset.
	elideDocScope := coveredAllDocuments && len(docIDs) == listedDocuments

	// Apply cross_languages and keyword extraction
	modifiedQuestion := question
	if len(crossLanguages) > 0 {
		translated, err := service.CrossLanguages(ctx, tenantIDs[0], "", question, crossLanguages)
		if err != nil {
			common.Warn("Failed to translate question", zap.String("llmID", ""), zap.Error(err))
		} else {
			modifiedQuestion = translated
		}
	}
	if keyword {
		auxChatRef := &service.ChatModelRef{TenantID: tenantIDs[0], Factory: modelFactory}
		// Group failover: a gp- default model whose member fails the keyword
		// call flips inactive and retries on the next member.
		var extractedKeywords string
		if err := auxChatRef.Invoke(ctx, func(ctx context.Context, chatModel *modelModule.ChatModel) error {
			kw, kwErr := service.KeywordExtraction(ctx, chatModel, modifiedQuestion, 3)
			extractedKeywords = kw
			return kwErr
		}); err != nil {
			common.Warn("Failed to extract keywords from question", zap.Error(err))
		} else {
			modifiedQuestion = service.AppendKeywords(modifiedQuestion, extractedKeywords)
		}
	}

	// Get tag-based rank features via LabelQuestion
	metadataSvc := service.NewMetadataService()
	labels := metadataSvc.LabelQuestion(ctx, modifiedQuestion, kbRecords)

	// Each gp- group gets its own failover layer: an embedding failure flips
	// and cascades the embedding group, a rerank failure flips and cascades the
	// rerank group. The pipeline is read-only, so replay is safe.
	embdRef := kbRecords[0].EmbdID
	targets := nlp.RetrievalFailoverTargets(embdRef, rerankID, tenantIDs[0], rerankFailoverTenantID)

	runRetrieval := func(ctx context.Context, embeddingModel *modelModule.EmbeddingModel, rerankModel *modelModule.RerankModel) (*service.SearchDatasetsResponse, error) {
		retrievalReq := &nlp.RetrievalRequest{
			TenantIDs:                  tenantIDs,
			Question:                   modifiedQuestion,
			DiversifyDatasets:          req.DiversifyDatasets,
			KbIDs:                      datasetIDs,
			DocIDs:                     docIDs,
			DocumentPermissionsChecked: true,
			Page:                       page,
			PageSize:                   pageSize,
			RerankCandidatesCount:      &rerankCandidatesCount,
			KNNTopK:                    &knnTopK,
			KNNNumCandidates:           &knnNumCandidates,
			SimilarityThreshold:        &similarityThreshold,
			VectorSimilarityWeight:     &vectorSimilarityWeight,
			RerankModel:                rerankModel,
			RankFeature:                &labels,
			EmbeddingModel:             embeddingModel,
			Highlight:                  req.Highlight,
			Language:                   entity.KnowledgebasesLanguage(kbRecords),
		}
		if req.BoostEvidence {
			retrievalReq.EvidenceQuery = question
		}
		retrievalReq.Filter = knowledgeCompilationFilter(req.IncludeCompiledChunks, req.KnowledgeCompilationScope)
		if elideDocScope {
			retrievalReq.DocIDs = nil
		} else if includeDatasetProducts {
			// Dataset artifacts use dataset IDs instead of source document IDs.
			retrievalReq.DocIDs = append(slices.Clone(docIDs), datasetIDs...)
		}

		retrievalResult, err := nlp.NewRetrievalService(d.docEngine, d.documentDAO).Retrieval(ctx, retrievalReq)
		if err != nil {
			return nil, fmt.Errorf("retrieval search failed: %w", err)
		}

		filteredChunks := retrievalResult.Chunks

		if req.BoostEvidence || req.DiversifyDatasets {
			// Evidence or diversification ordered this page; parent expansion
			// must keep that order instead of re-sorting by children's average
			// similarity.
			filteredChunks = nlp.RetrievalByChildrenKeepingOrder(filteredChunks, tenantIDs, d.docEngine, ctx)
		} else {
			filteredChunks = nlp.RetrievalByChildren(filteredChunks, tenantIDs, d.docEngine, ctx)
		}

		if includeMetadata, metadataFields := req.DocumentMetadataSelection(); includeMetadata {
			attachDocumentMetadata(ctx, d.metadataEnricher, filteredChunks, kbRecords, metadataFields)
		}

		formatDatasetSearchChunks(filteredChunks, req.IncludeCompiledChunks)

		common.Info("SearchDatasets completed", zap.String("userID", userID), zap.Any("kbID", datasetIDs), zap.String("question", question), zap.Int64("chunkCount", int64(len(filteredChunks))))

		pyChunks := common.ConvertFloatsToPyFormat(filteredChunks).([]map[string]interface{})

		return &service.SearchDatasetsResponse{
			Chunks:  pyChunks,
			DocAggs: retrievalResult.DocAggs,
			Labels:  &labels,
			Total:   retrievalResult.Total,
		}, nil
	}

	if len(targets) == 0 {
		// Get embedding model
		var embeddingModel *modelModule.EmbeddingModel
		if embdRef != "" {
			embeddingModel, err = modelFactory.NewEmbeddingModel(permission.WithTenantID(ctx, tenantIDs[0]), embdRef)
			if err != nil {
				return nil, fmt.Errorf("failed to get embedding model by embd_id: %w", err)
			}
		}
		// Get rerank model if rerankID is specified
		var rerankModel *modelModule.RerankModel
		if rerankID != "" {
			rerankModel, err = modelFactory.NewRerankModel(rerankCtx, rerankID)
			if err != nil {
				return nil, fmt.Errorf("failed to get rerank model by rerank_id: %w", err)
			}
		}
		return runRetrieval(ctx, embeddingModel, rerankModel)
	}

	resolveModels := func(ctx context.Context) (*nlp.RetrievalModels, error) {
		var embeddingModel *modelModule.EmbeddingModel
		if embdRef != "" {
			m, rerr := modelFactory.NewEmbeddingModel(permission.WithTenantID(ctx, tenantIDs[0]), embdRef)
			if rerr != nil {
				return nil, fmt.Errorf("failed to get embedding model by embd_id: %w", rerr)
			}
			embeddingModel = m
		}
		var rerankModel *modelModule.RerankModel
		if rerankID != "" {
			m, rerr := modelFactory.NewRerankModel(rerankCtx, rerankID)
			if rerr != nil {
				return nil, fmt.Errorf("failed to get rerank model by rerank_id: %w", rerr)
			}
			rerankModel = m
		}
		return &nlp.RetrievalModels{Embedding: embeddingModel, Rerank: rerankModel}, nil
	}
	var result *service.SearchDatasetsResponse
	err = nlp.InvokeRetrievalWithFailover(ctx, dao.DB, targets, resolveModels,
		func(ctx context.Context, resolved *nlp.RetrievalModels) error {
			resp, invErr := runRetrieval(ctx, resolved.Embedding, resolved.Rerank)
			if invErr != nil {
				return invErr
			}
			result = resp
			return nil
		})
	if err != nil {
		return nil, err
	}
	return result, nil
}

type searchTunables struct {
	metadataFilter         map[string]interface{}
	similarityThreshold    float64
	vectorSimilarityWeight float64
	knnTopK                int
	rerankCandidatesCount  int
	crossLanguages         []string
	keyword                bool
	rerankID               string
	chatID                 string
}

// applySavedSearchConfig fills only the tunables the request left unset.
// Explicit request fields take precedence over the saved search config,
// matching the Python {**search_config, **request} merge semantics.
func applySavedSearchConfig(req *service.SearchDatasetsRequest, cur searchTunables, cfg map[string]interface{}) searchTunables {
	explicitMetadata := req.MetadataCondition != nil || req.MetadataFilter != nil
	explicitThreshold := req.SimilarityThreshold != nil
	explicitWeight := req.VectorSimilarityWeight != nil || req.KeywordsSimilarityWeight != nil
	explicitTopK := req.KNNTopK != nil || req.TopK != nil
	explicitCandidates := req.RerankCandidatesCount != nil
	explicitLanguages := req.CrossLanguages != nil
	explicitKeyword := req.Keyword != nil
	explicitRerank := req.RerankID != nil

	if !explicitCandidates {
		// A saved search keeps the Python default window unless configured.
		cur.rerankCandidatesCount = 100
	}
	if !explicitMetadata {
		if v, ok := cfg["meta_data_filter"].(map[string]interface{}); ok {
			cur.metadataFilter = v
		}
	}
	if !explicitThreshold {
		if v, ok := cfg["similarity_threshold"].(float64); ok {
			cur.similarityThreshold = v
		}
	}
	if !explicitWeight {
		if v, ok := cfg["vector_similarity_weight"].(float64); ok {
			cur.vectorSimilarityWeight = v
		}
	}
	if !explicitTopK {
		if v, ok := cfg["top_k"].(float64); ok {
			cur.knnTopK = min(max(int(v), 1), 2048)
		}
	}
	if !explicitCandidates {
		if v, ok := common.GetInt(cfg["rerank_candidates_count"]); ok {
			cur.rerankCandidatesCount = v
		}
	}
	if !explicitLanguages {
		if langs, ok := cfg["cross_languages"].([]interface{}); ok {
			cur.crossLanguages = make([]string, len(langs))
			for i, l := range langs {
				if value, ok := l.(string); ok {
					cur.crossLanguages[i] = value
				}
			}
		}
	}
	if !explicitKeyword {
		if v, ok := cfg["keyword"].(bool); ok {
			cur.keyword = v
		}
	}
	if !explicitRerank {
		if v, ok := cfg["rerank_id"].(string); ok {
			cur.rerankID = v
		}
	}
	cur.chatID, _ = cfg["chat_id"].(string)
	return cur
}

type docMetadataEnricher interface {
	EnrichChunksWithDocMetadata(ctx context.Context, chunks []map[string]interface{}, tenantID string, metadataFields []string)
}

// attachDocumentMetadata sets document_metadata on retrieved chunks. Chunks are
// enriched per owning tenant because each tenant has its own metadata index.
func attachDocumentMetadata(ctx context.Context, enricher docMetadataEnricher, chunks []map[string]interface{}, kbRecords []*entity.Knowledgebase, metadataFields []string) {
	if enricher == nil {
		return
	}
	tenantByKB := make(map[string]string, len(kbRecords))
	for _, kb := range kbRecords {
		tenantByKB[kb.ID] = kb.TenantID
	}
	chunksByTenant := make(map[string][]map[string]interface{})
	for _, chunk := range chunks {
		kbID, _ := chunk["kb_id"].(string)
		if tenantID, ok := tenantByKB[kbID]; ok {
			chunksByTenant[tenantID] = append(chunksByTenant[tenantID], chunk)
		}
	}
	for tenantID, tenantChunks := range chunksByTenant {
		enricher.EnrichChunksWithDocMetadata(ctx, tenantChunks, tenantID, metadataFields)
	}
}

// formatDatasetSearchChunks applies API field names and compilation visibility after parent promotion.
func formatDatasetSearchChunks(filteredChunks []map[string]interface{}, includeCompiledChunks *bool) {
	keyMapping := map[string]string{
		"chunk_id":            "id",
		"content_with_weight": "content",
		"doc_id":              "document_id",
		"important_kwd":       "important_keywords",
		"question_kwd":        "questions",
		"docnm_kwd":           "document_keyword",
		"kb_id":               "dataset_id",
	}
	for i := range filteredChunks {
		if includeCompiledChunks != nil && !*includeCompiledChunks {
			delete(filteredChunks[i], "compile_kwd")
			delete(filteredChunks[i], "source_doc_ids")
		}
		delete(filteredChunks[i], "vector")
		for oldKey, newKey := range keyMapping {
			if value, ok := filteredChunks[i][oldKey]; ok {
				filteredChunks[i][newKey] = value
				delete(filteredChunks[i], oldKey)
			}
		}
	}
}

func knowledgeCompilationFilter(include *bool, scope string) map[string]interface{} {
	ordinary := map[string]interface{}{"must_not": map[string]interface{}{"exists": "compile_kwd"}}
	if include != nil && !*include {
		return ordinary
	}
	switch scope {
	case "all":
		return nil
	case "document":
		scope = "doc"
	default:
		scope = "dataset"
	}
	return map[string]interface{}{"or": []map[string]interface{}{ordinary, {"scope_kwd": scope}}}
}

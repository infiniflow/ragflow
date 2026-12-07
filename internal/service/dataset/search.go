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
	useKG := false
	if req.UseKG != nil {
		useKG = *req.UseKG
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
	rerankRef := req.RerankID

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
		searchDetail, err := d.searchService.GetDetail(ctx, searchID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if permissionresponse.IsPermissionError(err) {
				return nil, err
			}
			common.Warn("Invalid search_id", zap.String("searchID", searchID), zap.Error(err))
			return nil, fmt.Errorf("invalid search_id")
		}
		if searchDetail == nil || len(searchDetail) == 0 {
			common.Warn("Invalid search_id", zap.String("searchID", searchID))
			return nil, fmt.Errorf("invalid search_id")
		}
		if searchConfig, ok := searchDetail["search_config"].(map[string]interface{}); ok && searchConfig != nil {
			rerankCandidatesCount = 100
			if scMetadataFilter, ok := searchConfig["meta_data_filter"].(map[string]interface{}); ok {
				metadataFilter = scMetadataFilter
			}
			if scST, ok := searchConfig["similarity_threshold"].(float64); ok {
				similarityThreshold = scST
			}
			if scVSW, ok := searchConfig["vector_similarity_weight"].(float64); ok {
				vectorSimilarityWeight = scVSW
			}
			if scTopK, ok := searchConfig["top_k"].(float64); ok {
				knnTopK = int(scTopK)
				if knnTopK < 1 {
					knnTopK = 1
				} else if knnTopK > 2048 {
					knnTopK = 2048
				}
			}
			if scRerankCandidatesCount, ok := common.GetInt(searchConfig["rerank_candidates_count"]); ok {
				rerankCandidatesCount = scRerankCandidatesCount
			}
			if scUseKG, ok := searchConfig["use_kg"].(bool); ok {
				useKG = scUseKG
			}
			if scLangs, ok := searchConfig["cross_languages"].([]interface{}); ok {
				crossLanguages = make([]string, len(scLangs))
				for i, l := range scLangs {
					if s, ok := l.(string); ok {
						crossLanguages[i] = s
					}
				}
			}
			if scKeyword, ok := searchConfig["keyword"].(bool); ok {
				keyword = scKeyword
			}
			if scRerankID, ok := searchConfig["rerank_id"].(string); ok {
				rerankRef = &scRerankID
				if scRerankID != "" {
					searchTenantID, _ := searchDetail["tenant_id"].(string)
					searchTenantID = strings.TrimSpace(searchTenantID)
					if searchTenantID == "" {
						return nil, fmt.Errorf("search %s has no tenant", searchID)
					}
					rerankCtx = permission.WithIdentity(ctx, userID, searchTenantID)
					rerankFailoverTenantID = searchTenantID
				}
			}
			chatID, _ = searchConfig["chat_id"].(string)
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
		meta, metaErr := service.NewMetadataService().GetFlattedMetaByKBs(ctx, datasetIDs)
		if metaErr == nil {
			manualCandidates = service.ApplyMetaDataFilter(ctx, metadataFilter, meta, question, nil, nil, datasetIDs)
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
	if !metadataApplied {
		docIDs, err = service.ListReadableDocumentIDs(ctx, datasetIDs, docIDs)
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
		flattedMeta, err := metadataSvc.GetFlattedMetaByKBs(ctx, datasetIDs)
		if err != nil {
			common.Warn("Failed to get flatted metadata, using empty metadata for filter", zap.Error(err))
			flattedMeta = make(common.MetaData)
		}
		// nil means the metadata filter produced no scope at all, so the
		// request keeps the document scope it came with.
		if filteredDocIDs := service.ApplyMetaDataFilter(ctx, metadataFilter, flattedMeta, question, filterChatRef, docIDs, datasetIDs); filteredDocIDs != nil {
			docIDs = filteredDocIDs
		}
	}
	if len(docIDs) == 0 && !includeDatasetProducts {
		emptyLabels := map[string]float64{}
		return &service.SearchDatasetsResponse{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Labels: &emptyLabels, Total: 0}, nil
	}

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

	// Resolve retrieval models under group failover: when exactly one of the
	// two model references is a gp- group, an invocation failure flips that
	// group's current member inactive and the whole retrieval retries once on
	// the next member. With both behind groups the failing side cannot be
	// told apart from the error alone, so failover only covers the
	// single-group case.
	modelCtx := permission.WithTenantID(ctx, tenantIDs[0])
	rerankID := ""
	if rerankRef != nil {
		rerankID = *rerankRef // An explicit empty reference disables reranking.
	} else {
		// The default comes from the request's active tenant. Keep that scope
		// for model construction and group failover as well.
		rerankCtx = ctx
		rerankFailoverTenantID = permission.TenantIDFromContext(rerankCtx)
		defaultRef, lookupErr := modelFactory.DefaultModelReference(rerankCtx, entity.ModelTypeRerank)
		if lookupErr == nil {
			rerankID = defaultRef
		} else if !errors.Is(lookupErr, service.ErrNoDefaultModel) && !dao.IsNotFoundErr(lookupErr) {
			return nil, fmt.Errorf("failed to get default rerank model: %w", lookupErr)
		}
	}
	embdRef := kbRecords[0].EmbdID
	failoverType, failoverRef := nlp.RetrievalFailoverTarget(embdRef, rerankID)

	runRetrieval := func(ctx context.Context, embeddingModel *modelModule.EmbeddingModel, rerankModel *modelModule.RerankModel) (*service.SearchDatasetsResponse, error) {
		retrievalReq := &nlp.RetrievalRequest{
			TenantIDs:                  tenantIDs,
			Question:                   modifiedQuestion,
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
		retrievalReq.Filter = knowledgeCompilationFilter(req.IncludeCompiledChunks, req.KnowledgeCompilationScope)
		if includeDatasetProducts {
			// Dataset artifacts use dataset IDs instead of source document IDs.
			retrievalReq.DocIDs = append(slices.Clone(docIDs), datasetIDs...)
		}

		retrievalResult, err := nlp.NewRetrievalService(d.docEngine, d.documentDAO).Retrieval(ctx, retrievalReq)
		if err != nil {
			return nil, fmt.Errorf("retrieval search failed: %w", err)
		}

		filteredChunks := retrievalResult.Chunks

		if useKG {
			common.Warn("use_kg is not yet implemented in Go - skipping KG retrieval")
		}

		filteredChunks = nlp.RetrievalByChildren(filteredChunks, tenantIDs, d.docEngine, ctx)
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

	if failoverType == 0 {
		// Get embedding model
		var embeddingModel *modelModule.EmbeddingModel
		if embdRef != "" {
			embeddingModel, err = modelFactory.NewEmbeddingModel(modelCtx, embdRef)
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

	// The retrieval is a read-only pipeline (question embedding, engine
	// query, optional rerank), so an invocation failure can safely replay it
	// on the next group member.
	type retrievalModels struct {
		embedding *modelModule.EmbeddingModel
		rerank    *modelModule.RerankModel
	}
	resolveModels := func(ctx context.Context) (*retrievalModels, error) {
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
		return &retrievalModels{embedding: embeddingModel, rerank: rerankModel}, nil
	}
	// Only flip when the failing side is the model behind the group: document
	// engine outages and request errors say nothing about the member's health,
	// so they must not deactivate a healthy member.
	failoverCanRetry := nlp.RetrievalFailoverCanRetry(failoverType)
	var result *service.SearchDatasetsResponse
	failoverTenantID := tenantIDs[0]
	if failoverType == entity.ModelTypeRerank {
		failoverTenantID = rerankFailoverTenantID
	}
	err = dao.InvokeWithGroupFailover(ctx, dao.DB, failoverTenantID, failoverType, failoverRef,
		resolveModels, nil,
		func(ctx context.Context, resolved *retrievalModels) error {
			resp, invErr := runRetrieval(ctx, resolved.embedding, resolved.rerank)
			if invErr != nil {
				return invErr
			}
			result = resp
			return nil
		}, func(m *retrievalModels) string {
			if failoverType == entity.ModelTypeEmbedding {
				return m.embedding.ModelID
			}
			return m.rerank.ModelID
		}, failoverCanRetry)
	if err != nil {
		return nil, err
	}
	return result, nil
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

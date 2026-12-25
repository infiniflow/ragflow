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
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/service"
	"ragflow/internal/service/ingestprogress"
	"ragflow/internal/utility"
)

// DatasetService implements the RESTful dataset APIs.
type DatasetService struct {
	kbDAO            *dao.KnowledgebaseDAO
	documentDAO      *dao.DocumentDAO
	connectorDAO     *dao.ConnectorDAO
	tenantDAO        *dao.TenantDAO
	pipelineLogDAO   *dao.PipelineOperationLogDAO
	userTenantDAO    *dao.UserTenantDAO
	taskDAO          *dao.TaskDAO
	syncTaskDAO      *dao.SyncTaskDAO
	searchService    *service.SearchService
	ingestionTaskSvc *service.IngestionTaskService
	// taskStopWait bounds how long DeleteDatasets waits for active ingestion
	// workers to observe the stop request. Zero means defaultTaskStopWait.
	taskStopWait     time.Duration
	docEngine        engine.DocEngine
	embeddingCache   *utility.EmbeddingLRU
	checkpointLoader syncCheckpointLoader
	// progressReader reads the running-state snapshot. Tests inject a fake.
	progressReader progressReader
	// metadataEnricher reads a document's metadata for the chunks a retrieval
	// returns. It is a field so tests can inject one built on their own doc
	// engine: the production one resolves the engine globally, which no test
	// sets, and an enricher that silently does nothing would make a test that
	// watches for absent metadata pass for the wrong reason.
	metadataEnricher docMetadataEnricher
	// tagVocabularyLoader resolves the selectable-tag vocabulary for a tag
	// source file (parser_config.tags.tag_file_id). It is a field so tests can
	// inject a fake; in production it defaults to
	// component.TagVocabularyFromTagFileID (see AggregateTags). The ownerTenantID
	// it receives is the dataset's tenant: the loader must prove the file belongs
	// to it, since tag_file_id is user-writable (IDOR, CWE-639).
	tagVocabularyLoader func(ctx context.Context, tagFileID, ownerTenantID string) (map[string]int, error)
	// embeddingDimension resolves an embedding model's vector size. It is a
	// field so tests can inject a fake; production probes the model through the
	// model factory (service.ProbeEmbeddingDimension).
	embeddingDimension func(ctx context.Context, tenantID, embdID string) (int, error)
}

// NewDatasetService creates a new datasets service.
func NewDatasetService() *DatasetService {
	datasetService := &DatasetService{
		kbDAO:            dao.NewKnowledgebaseDAO(),
		documentDAO:      dao.NewDocumentDAO(),
		connectorDAO:     dao.NewConnectorDAO(),
		tenantDAO:        dao.NewTenantDAO(),
		pipelineLogDAO:   dao.NewPipelineOperationLogDAO(),
		userTenantDAO:    dao.NewUserTenantDAO(),
		taskDAO:          dao.NewTaskDAO(),
		syncTaskDAO:      dao.NewSyncTaskDAO(nil),
		searchService:    service.NewSearchService(),
		ingestionTaskSvc: service.NewIngestionTaskService(),
		docEngine:        engine.Get(),
		embeddingCache:   utility.NewEmbeddingLRU(1000),
		progressReader:   ingestprogress.Default(),
		metadataEnricher: service.NewMetadataService(),
	}
	if loader, ok := engine.GetMessageQueueEngine().(syncCheckpointLoader); ok {
		datasetService.checkpointLoader = loader
	}
	return datasetService
}

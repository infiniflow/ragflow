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

//go:build desktop

package bootstrap

import (
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/ingestion/task"
	_ "ragflow/internal/ingestion/wire"
	"ragflow/internal/server/config"
	"ragflow/internal/service"
	"ragflow/internal/service/nav"
	"ragflow/internal/service/nlp"
	"ragflow/internal/service/wikisearch"
	"ragflow/internal/tokenizer"
)

// AgentServices holds the production dependencies that the desktop API and
// ingestion processes share. Workflow/agent services are intentionally not
// part of the desktop build.
type AgentServices struct {
	MetadataService  *service.MetadataService
	MemoryService    *service.MemoryService
	ModelFactory     *service.ModelFactory
	ModelCallService *service.ModelCallService
}

// InitializeAgentTokenizer initializes token counting and retrieval query parsing.
func InitializeAgentTokenizer() (func(), error) {
	cfg := &tokenizer.PoolConfig{}
	if err := tokenizer.Init(cfg); err != nil {
		return nil, fmt.Errorf("initialize tokenizer: %w", err)
	}
	if err := tokenizer.InitCL100KEncoder(); err != nil {
		tokenizer.Close()
		return nil, fmt.Errorf("initialize cl100k_base tokenizer: %w", err)
	}
	if err := nlp.InitQueryBuilderFromTokenizer(cfg.DictPath); err != nil {
		tokenizer.Close()
		return nil, fmt.Errorf("initialize query builder: %w", err)
	}
	return tokenizer.Close, nil
}

// NewAgentServices installs the shared model, memory, metadata and ingestion
// dependencies for the desktop build without loading the workflow runtime.
func NewAgentServices(memoryCfg config.MemoryConfig) *AgentServices {
	services := &AgentServices{
		MetadataService: service.NewMetadataService(),
		MemoryService: service.NewMemoryService(
			dao.DB,
			engine.Get(),
			service.WithMemoryKvrocks(kvrocks.Get()),
			service.WithMemoryMQEngine(engine.GetMessageQueueEngine()),
			service.WithMemoryRetrievalConfig(service.MemoryRetrievalConfig{
				ArmCandidateCap: memoryCfg.Retrieval.ArmCandidateCap,
				FusionPoolCap:   memoryCfg.Retrieval.FusionPoolCap,
				RerankPoolCap:   memoryCfg.Retrieval.RerankPoolCap,
			}),
			service.WithMemoryAnswerConfig(memoryCfg.Answer),
			service.WithMemoryIngestConfig(memoryCfg.Ingest),
			service.WithMemoryConsolidationConfig(memoryCfg.Consolidation),
			service.WithMemoryGraphConfig(memoryCfg.Graph),
		),
		ModelFactory:     service.NewModelFactory(),
		ModelCallService: service.NewModelCallService(),
	}
	task.InitEmbedderResolver(dao.DB)
	task.InitKnowledgeCompilerDeps(dao.DB, engine.Get())
	navService := nlp.NewNavService(service.NewNavEmbedder(services.ModelFactory, ""))
	navService.SetNavMergeLLM(service.NewNavMergeLLM(services.ModelFactory, ""))
	navService.SetSearchChapters(common.GetEnvBool(common.EnvNavSearchChapters, true))
	nav.SetNavService(navService)
	wikisearch.SetService(wikisearch.NewEngineService(engine.Get()))
	return services
}

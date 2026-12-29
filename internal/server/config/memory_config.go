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

package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"ragflow/internal/common"
)

const (
	// DefaultMemoryArmCandidateCap bounds candidates fetched per recall arm.
	DefaultMemoryArmCandidateCap = 120
	// DefaultMemoryFusionPoolCap bounds fused candidates kept across all arms.
	DefaultMemoryFusionPoolCap = 300
	// DefaultMemoryRerankPoolCap bounds the reranked first-page head.
	DefaultMemoryRerankPoolCap = 300
	// DefaultMemoryAnswerMaxContextTokens bounds retrieved context sent to the answer model.
	DefaultMemoryAnswerMaxContextTokens = 16384
	// MinMemoryAnswerContextTokens fits "[1] " and one UTF-8 rune, even
	// when cl100k_base encodes every byte as a separate token.
	MinMemoryAnswerContextTokens = 8
)

// MemoryRetrievalConfig holds deployment-level hard caps for memory recall.
type MemoryRetrievalConfig struct {
	ArmCandidateCap int
	FusionPoolCap   int
	RerankPoolCap   int
}

// MemoryAnswerConfig holds the deployment-level budget for answer context.
type MemoryAnswerConfig struct {
	MaxContextTokens int
}

// MemoryIngestConfig controls memory writes and extraction. Character limits count UTF-8 runes.
type MemoryIngestConfig struct {
	WriteTopics           bool
	WriteTranscript       bool
	MaxMemoryIDs          int
	MaxBatchTurns         int
	MaxBatchChars         int
	WindowChars           int
	TranscriptWindowChars int
	EarlierContextChars   int
}

// DefaultMemoryIngestConfig returns the built-in ingest settings.
func DefaultMemoryIngestConfig() MemoryIngestConfig {
	return MemoryIngestConfig{
		MaxMemoryIDs:          16,
		MaxBatchTurns:         200,
		MaxBatchChars:         768000,
		WindowChars:           3000,
		TranscriptWindowChars: 3000,
		EarlierContextChars:   6000,
	}
}

// MemoryConsolidationConfig bounds each pass and the context sent to the merge model.
type MemoryConsolidationConfig struct {
	BatchSize        int
	MergeBatchSize   int
	ObservationScan  int
	ObservationLimit int
}

// DefaultMemoryConsolidationConfig returns the built-in consolidation limits.
func DefaultMemoryConsolidationConfig() MemoryConsolidationConfig {
	return MemoryConsolidationConfig{
		BatchSize:        200,
		MergeBatchSize:   12,
		ObservationScan:  300,
		ObservationLimit: 60,
	}
}

// MemoryGraphConfig controls link writes and bounds entity resolution.
type MemoryGraphConfig struct {
	WriteLinks          bool
	EntityCandidateScan int
	EntityMentionLimit  int
}

// DefaultMemoryGraphConfig returns the built-in graph settings.
func DefaultMemoryGraphConfig() MemoryGraphConfig {
	return MemoryGraphConfig{EntityCandidateScan: 200, EntityMentionLimit: 200}
}

// MemoryConfig groups memory-related server configuration.
type MemoryConfig struct {
	TraceDir      string
	Retrieval     MemoryRetrievalConfig
	Answer        MemoryAnswerConfig
	Ingest        MemoryIngestConfig
	Consolidation MemoryConsolidationConfig
	Graph         MemoryGraphConfig
}

// DefaultMemoryConfig returns the built-in memory configuration cfg.
func DefaultMemoryConfig() MemoryConfig {
	return MemoryConfig{
		Retrieval: MemoryRetrievalConfig{
			ArmCandidateCap: DefaultMemoryArmCandidateCap,
			FusionPoolCap:   DefaultMemoryFusionPoolCap,
			RerankPoolCap:   DefaultMemoryRerankPoolCap,
		},
		Answer:        MemoryAnswerConfig{MaxContextTokens: DefaultMemoryAnswerMaxContextTokens},
		Ingest:        DefaultMemoryIngestConfig(),
		Consolidation: DefaultMemoryConsolidationConfig(),
		Graph:         DefaultMemoryGraphConfig(),
	}
}

// ParseMemoryConfig reads and validates RAGFLOW_MEMORY_* at startup.
func (c *Config) ParseMemoryConfig() error {
	cfg := DefaultMemoryConfig()
	cfg.TraceDir = common.GetEnv(common.EnvMemoryTraceDir)
	for _, field := range []struct {
		env  string
		dest *bool
	}{
		{common.EnvMemoryIngestWriteTopics, &cfg.Ingest.WriteTopics},
		{common.EnvMemoryIngestWriteTranscript, &cfg.Ingest.WriteTranscript},
		{common.EnvMemoryGraphWriteLinks, &cfg.Graph.WriteLinks},
	} {
		raw, set := os.LookupEnv(field.env)
		if !set {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "true":
			*field.dest = true
		case "false":
			*field.dest = false
		default:
			return fmt.Errorf("invalid %s: must be true or false", field.env)
		}
	}
	if err := cfg.parseLimits(); err != nil {
		return err
	}
	c.memory = cfg
	return nil
}

func (m *MemoryConfig) parseLimits() error {
	for _, field := range []struct {
		env  string
		dest *int
		min  int
	}{
		{common.EnvMemoryRetrievalArmCandidateCap, &m.Retrieval.ArmCandidateCap, 1},
		{common.EnvMemoryRetrievalFusionPoolCap, &m.Retrieval.FusionPoolCap, 1},
		{common.EnvMemoryRetrievalRerankPoolCap, &m.Retrieval.RerankPoolCap, 1},
		{common.EnvMemoryAnswerMaxContextTokens, &m.Answer.MaxContextTokens, MinMemoryAnswerContextTokens},
		{common.EnvMemoryIngestMaxMemoryIDs, &m.Ingest.MaxMemoryIDs, 1},
		{common.EnvMemoryIngestMaxBatchTurns, &m.Ingest.MaxBatchTurns, 1},
		{common.EnvMemoryIngestMaxBatchChars, &m.Ingest.MaxBatchChars, 1},
		{common.EnvMemoryIngestWindowChars, &m.Ingest.WindowChars, 1},
		{common.EnvMemoryIngestTranscriptWindowChars, &m.Ingest.TranscriptWindowChars, 1},
		{common.EnvMemoryIngestEarlierContextChars, &m.Ingest.EarlierContextChars, 0},
		{common.EnvMemoryConsolidationBatchSize, &m.Consolidation.BatchSize, 1},
		{common.EnvMemoryConsolidationMergeBatchSize, &m.Consolidation.MergeBatchSize, 1},
		{common.EnvMemoryConsolidationObservationScan, &m.Consolidation.ObservationScan, 1},
		{common.EnvMemoryConsolidationObservationLimit, &m.Consolidation.ObservationLimit, 1},
		{common.EnvMemoryGraphEntityCandidateScan, &m.Graph.EntityCandidateScan, 1},
		{common.EnvMemoryGraphEntityMentionLimit, &m.Graph.EntityMentionLimit, 1},
	} {
		raw, set := os.LookupEnv(field.env)
		if !set {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || n < field.min {
			return fmt.Errorf("invalid %s: must be an integer of at least %d", field.env, field.min)
		}
		*field.dest = n
	}
	if m.Retrieval.RerankPoolCap > m.Retrieval.FusionPoolCap {
		return fmt.Errorf("%s must be <= %s", common.EnvMemoryRetrievalRerankPoolCap, common.EnvMemoryRetrievalFusionPoolCap)
	}
	if m.Consolidation.MergeBatchSize > m.Consolidation.BatchSize {
		return fmt.Errorf("%s must be <= %s", common.EnvMemoryConsolidationMergeBatchSize, common.EnvMemoryConsolidationBatchSize)
	}
	if m.Consolidation.ObservationLimit > m.Consolidation.ObservationScan {
		return fmt.Errorf("%s must be <= %s", common.EnvMemoryConsolidationObservationLimit, common.EnvMemoryConsolidationObservationScan)
	}
	return nil
}

// GetMemoryConfig returns the parsed memory configuration or defaults before parsing.
func (c *Config) GetMemoryConfig() MemoryConfig {
	if c == nil || c.memory == (MemoryConfig{}) {
		return DefaultMemoryConfig()
	}
	return c.memory
}

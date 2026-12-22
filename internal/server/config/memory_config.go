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
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cast"
	"github.com/spf13/viper"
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
	ArmCandidateCap int `mapstructure:"arm_candidate_cap"`
	FusionPoolCap   int `mapstructure:"fusion_pool_cap"`
	RerankPoolCap   int `mapstructure:"rerank_pool_cap"`
}

// MemoryAnswerConfig holds the deployment-level budget for answer context.
type MemoryAnswerConfig struct {
	MaxContextTokens int `mapstructure:"max_context_tokens"`
}

// MemoryIngestConfig controls memory writes and extraction. Character limits count UTF-8 runes.
type MemoryIngestConfig struct {
	WriteTopics         bool `mapstructure:"write_topics"`
	WriteTranscript     bool `mapstructure:"write_transcript"`
	MaxMemoryIDs        int  `mapstructure:"max_memory_ids"`
	MaxBatchTurns       int  `mapstructure:"max_batch_turns"`
	MaxBatchChars       int  `mapstructure:"max_batch_chars"`
	WindowChars         int  `mapstructure:"window_chars"`
	EarlierContextChars int  `mapstructure:"earlier_context_chars"`
}

// DefaultMemoryIngestConfig returns the built-in ingest settings.
func DefaultMemoryIngestConfig() MemoryIngestConfig {
	return MemoryIngestConfig{
		MaxMemoryIDs:        16,
		MaxBatchTurns:       200,
		MaxBatchChars:       768000,
		WindowChars:         3000,
		EarlierContextChars: 6000,
	}
}

// MemoryConsolidationConfig bounds each pass and the context sent to the merge model.
type MemoryConsolidationConfig struct {
	BatchSize        int `mapstructure:"batch_size"`
	MergeBatchSize   int `mapstructure:"merge_batch_size"`
	ObservationScan  int `mapstructure:"observation_scan"`
	ObservationLimit int `mapstructure:"observation_limit"`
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
	WriteLinks          bool `mapstructure:"write_links"`
	EntityCandidateScan int  `mapstructure:"entity_candidate_scan"`
	EntityMentionLimit  int  `mapstructure:"entity_mention_limit"`
}

// DefaultMemoryGraphConfig returns the built-in graph settings.
func DefaultMemoryGraphConfig() MemoryGraphConfig {
	return MemoryGraphConfig{EntityCandidateScan: 200, EntityMentionLimit: 200}
}

// MemoryConfig groups memory-related server configuration.
type MemoryConfig struct {
	Retrieval     MemoryRetrievalConfig     `mapstructure:"retrieval"`
	Answer        MemoryAnswerConfig        `mapstructure:"answer"`
	Ingest        MemoryIngestConfig        `mapstructure:"ingest"`
	Consolidation MemoryConsolidationConfig `mapstructure:"consolidation"`
	Graph         MemoryGraphConfig         `mapstructure:"graph"`
}

// DefaultMemoryConfig returns the built-in memory configuration defaults.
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

// ParseMemoryConfig loads and validates memory settings from YAML and RAGFLOW_MEMORY_* environment variables.
func (c *Config) ParseMemoryConfig(v *viper.Viper) error {
	defaults := DefaultMemoryConfig()
	armCap, err := parsePositiveMemoryInt(v, "memory.retrieval.arm_candidate_cap", "RAGFLOW_MEMORY_RETRIEVAL_ARM_CANDIDATE_CAP", defaults.Retrieval.ArmCandidateCap)
	if err != nil {
		return err
	}
	fusionCap, err := parsePositiveMemoryInt(v, "memory.retrieval.fusion_pool_cap", "RAGFLOW_MEMORY_RETRIEVAL_FUSION_POOL_CAP", defaults.Retrieval.FusionPoolCap)
	if err != nil {
		return err
	}
	rerankCap, err := parsePositiveMemoryInt(v, "memory.retrieval.rerank_pool_cap", "RAGFLOW_MEMORY_RETRIEVAL_RERANK_POOL_CAP", defaults.Retrieval.RerankPoolCap)
	if err != nil {
		return err
	}
	if rerankCap > fusionCap {
		return fmt.Errorf("invalid memory.retrieval.rerank_pool_cap (%d): must be <= memory.retrieval.fusion_pool_cap (%d)", rerankCap, fusionCap)
	}
	const answerKey = "memory.answer.max_context_tokens"
	const answerEnv = "RAGFLOW_MEMORY_ANSWER_MAX_CONTEXT_TOKENS"
	// IsSet treats a YAML null as unset. AllKeys retains the canonical
	// key for explicit nulls in both nested and dotted mappings.
	if _, envSet := os.LookupEnv(answerEnv); v != nil && !envSet && !v.IsSet(answerKey) && slices.Contains(v.AllKeys(), answerKey) {
		return fmt.Errorf("invalid %s: must be an integer of at least %d", answerKey, MinMemoryAnswerContextTokens)
	}
	maxContextTokens, err := parsePositiveMemoryInt(v, answerKey, answerEnv, defaults.Answer.MaxContextTokens)
	if err != nil {
		return err
	}
	if maxContextTokens < MinMemoryAnswerContextTokens {
		return fmt.Errorf("invalid %s (%d): must be at least %d", answerKey, maxContextTokens, MinMemoryAnswerContextTokens)
	}
	if err := parseMemorySection(v, "ingest",
		[]memoryIntField{
			{"max_memory_ids", &defaults.Ingest.MaxMemoryIDs, 1},
			{"max_batch_turns", &defaults.Ingest.MaxBatchTurns, 1},
			{"max_batch_chars", &defaults.Ingest.MaxBatchChars, 1},
			{"window_chars", &defaults.Ingest.WindowChars, 1},
			{"earlier_context_chars", &defaults.Ingest.EarlierContextChars, 0},
		},
		[]memoryBoolField{
			{"write_topics", &defaults.Ingest.WriteTopics},
			{"write_transcript", &defaults.Ingest.WriteTranscript},
		},
	); err != nil {
		return err
	}
	consolidation := defaults.Consolidation
	if err := parseMemorySection(v, "consolidation", []memoryIntField{
		{"batch_size", &consolidation.BatchSize, 1},
		{"merge_batch_size", &consolidation.MergeBatchSize, 1},
		{"observation_scan", &consolidation.ObservationScan, 1},
		{"observation_limit", &consolidation.ObservationLimit, 1},
	}, nil); err != nil {
		return err
	}
	if consolidation.MergeBatchSize > consolidation.BatchSize {
		return fmt.Errorf("invalid memory.consolidation.merge_batch_size (%d): must be <= memory.consolidation.batch_size (%d)", consolidation.MergeBatchSize, consolidation.BatchSize)
	}
	if consolidation.ObservationLimit > consolidation.ObservationScan {
		return fmt.Errorf("invalid memory.consolidation.observation_limit (%d): must be <= memory.consolidation.observation_scan (%d)", consolidation.ObservationLimit, consolidation.ObservationScan)
	}
	graph := defaults.Graph
	if err := parseMemorySection(v, "graph",
		[]memoryIntField{
			{"entity_candidate_scan", &graph.EntityCandidateScan, 1},
			{"entity_mention_limit", &graph.EntityMentionLimit, 1},
		},
		[]memoryBoolField{{"write_links", &graph.WriteLinks}},
	); err != nil {
		return err
	}
	c.memory = MemoryConfig{
		Retrieval: MemoryRetrievalConfig{
			ArmCandidateCap: armCap,
			FusionPoolCap:   fusionCap,
			RerankPoolCap:   rerankCap,
		},
		Answer:        MemoryAnswerConfig{MaxContextTokens: maxContextTokens},
		Ingest:        defaults.Ingest,
		Consolidation: consolidation,
		Graph:         graph,
	}
	return nil
}

type memoryIntField struct {
	name string
	dest *int
	min  int
}

type memoryBoolField struct {
	name string
	dest *bool
}

func parseMemorySection(v *viper.Viper, section string, integers []memoryIntField, booleans []memoryBoolField) error {
	keyPrefix := "memory." + section
	var yamlKeys []string
	if v != nil {
		yamlKeys = v.AllKeys()
		if slices.Contains(yamlKeys, keyPrefix) {
			return fmt.Errorf("invalid %s: must be a mapping", keyPrefix)
		}
	}

	for _, field := range booleans {
		raw, key, present := memoryConfigValue(v, yamlKeys, section, field.name)
		if !present {
			continue
		}
		value, ok := raw.(bool)
		if !ok {
			return fmt.Errorf("invalid %s: must be true or false", key)
		}
		*field.dest = value
	}
	for _, field := range integers {
		raw, key, present := memoryConfigValue(v, yamlKeys, section, field.name)
		if !present {
			continue
		}
		value, ok := raw.(int)
		if !ok || value < field.min {
			return fmt.Errorf("invalid %s: must be an integer of at least %d", key, field.min)
		}
		*field.dest = value
	}
	return nil
}

// memoryConfigValue gives environment overrides precedence and distinguishes an
// omitted YAML key from an explicit null, which Viper reports as unset.
func memoryConfigValue(v *viper.Viper, yamlKeys []string, section, field string) (any, string, bool) {
	key := "memory." + section + "." + field
	envKey := "RAGFLOW_MEMORY_" + strings.ToUpper(section+"_"+field)
	if raw, present := os.LookupEnv(envKey); present {
		source := envKey + " (for " + key + ")"
		raw = strings.TrimSpace(raw)
		switch strings.ToLower(raw) {
		case "true":
			return true, source, true
		case "false":
			return false, source, true
		}
		if n, err := strconv.Atoi(raw); err == nil {
			return n, source, true
		}
		return raw, source, true
	}
	if v != nil && (v.IsSet(key) || slices.Contains(yamlKeys, key)) {
		return v.Get(key), key, true
	}
	return nil, key, false
}

func parsePositiveMemoryInt(v *viper.Viper, yamlKey, envKey string, fallback int) (int, error) {
	if raw, ok := os.LookupEnv(envKey); ok {
		trimmed := strings.TrimSpace(raw)
		parsed, err := strconv.Atoi(trimmed)
		if err != nil || parsed <= 0 {
			return 0, fmt.Errorf("invalid %s %q (for %s): must be a positive integer", envKey, raw, yamlKey)
		}
		return parsed, nil
	}
	if v == nil || !v.IsSet(yamlKey) {
		return fallback, nil
	}
	raw := v.Get(yamlKey)
	switch typed := raw.(type) {
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed {
			return 0, fmt.Errorf("invalid %s %v: must be a positive integer", yamlKey, raw)
		}
	case float32:
		f := float64(typed)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
			return 0, fmt.Errorf("invalid %s %v: must be a positive integer", yamlKey, raw)
		}
	case bool:
		return 0, fmt.Errorf("invalid %s %v: must be a positive integer", yamlKey, raw)
	}
	parsed, err := cast.ToIntE(raw)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("invalid %s %v: must be a positive integer", yamlKey, raw)
	}
	return parsed, nil
}

// GetMemoryConfig returns the parsed memory configuration or defaults before parsing.
func (c *Config) GetMemoryConfig() MemoryConfig {
	if c == nil || c.memory == (MemoryConfig{}) {
		return DefaultMemoryConfig()
	}
	return c.memory
}

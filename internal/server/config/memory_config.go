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
)

// MemoryRetrievalConfig holds deployment-level hard caps for memory recall.
type MemoryRetrievalConfig struct {
	ArmCandidateCap int `mapstructure:"arm_candidate_cap"`
	FusionPoolCap   int `mapstructure:"fusion_pool_cap"`
	RerankPoolCap   int `mapstructure:"rerank_pool_cap"`
}

// MemoryConfig groups memory-related server configuration.
type MemoryConfig struct {
	Retrieval MemoryRetrievalConfig `mapstructure:"retrieval"`
}

// DefaultMemoryConfig returns the built-in memory configuration defaults.
func DefaultMemoryConfig() MemoryConfig {
	return MemoryConfig{
		Retrieval: MemoryRetrievalConfig{
			ArmCandidateCap: DefaultMemoryArmCandidateCap,
			FusionPoolCap:   DefaultMemoryFusionPoolCap,
			RerankPoolCap:   DefaultMemoryRerankPoolCap,
		},
	}
}

// ParseMemoryConfig loads and validates memory.retrieval caps from YAML and
// RAGFLOW_MEMORY_RETRIEVAL_* environment variables.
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
	c.memory = MemoryConfig{
		Retrieval: MemoryRetrievalConfig{
			ArmCandidateCap: armCap,
			FusionPoolCap:   fusionCap,
			RerankPoolCap:   rerankCap,
		},
	}
	return nil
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

// GetMemoryConfig returns the parsed memory configuration, falling back to
// defaults when the receiver or retrieval section was not initialized.
func (c *Config) GetMemoryConfig() MemoryConfig {
	if c == nil || c.memory.Retrieval == (MemoryRetrievalConfig{}) {
		return DefaultMemoryConfig()
	}
	return c.memory
}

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
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestParseMemoryConfigDefaults(t *testing.T) {
	cfg := &Config{}
	if err := cfg.ParseMemoryConfig(viper.New()); err != nil {
		t.Fatalf("ParseMemoryConfig: %v", err)
	}
	got := cfg.GetMemoryConfig().Retrieval
	if got.ArmCandidateCap != 120 || got.FusionPoolCap != 300 || got.RerankPoolCap != 300 {
		t.Fatalf("defaults = %+v, want 120/300/300", got)
	}
	if got := cfg.GetMemoryConfig().Answer.MaxContextTokens; got != 16384 {
		t.Fatalf("answer context cap = %d, want 16384", got)
	}
	wantIngest := MemoryIngestConfig{
		MaxMemoryIDs: 16, MaxBatchTurns: 200, MaxBatchChars: 768000,
		WindowChars: 3000, EarlierContextChars: 6000,
	}
	if got := cfg.GetMemoryConfig().Ingest; got != wantIngest {
		t.Fatalf("ingest defaults = %+v, want %+v", got, wantIngest)
	}
	if got, want := cfg.GetMemoryConfig().Consolidation, (MemoryConsolidationConfig{200, 12, 300, 60}); got != want {
		t.Fatalf("consolidation defaults = %+v, want %+v", got, want)
	}
	if got, want := cfg.GetMemoryConfig().Graph, (MemoryGraphConfig{false, 200, 200}); got != want {
		t.Fatalf("graph defaults = %+v, want %+v", got, want)
	}
}

func TestParseMemoryIngestConfigYAMLAndEnv(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	v.SetEnvPrefix("RAGFLOW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	if err := v.ReadConfig(strings.NewReader(`
memory:
  ingest:
    write_topics: true
    write_transcript: true
    max_memory_ids: 4
    max_batch_turns: 50
    max_batch_chars: 1000
    window_chars: 150
    earlier_context_chars: 0
`)); err != nil {
		t.Fatal(err)
	}
	var cfg Config
	want := MemoryIngestConfig{
		WriteTopics: true, WriteTranscript: true,
		MaxMemoryIDs: 4, MaxBatchTurns: 50, MaxBatchChars: 1000, WindowChars: 150, EarlierContextChars: 0,
	}
	if err := cfg.ParseMemoryConfig(v); err != nil || cfg.GetMemoryConfig().Ingest != want {
		t.Fatalf("YAML ingest config = %+v, err = %v", cfg.GetMemoryConfig().Ingest, err)
	}

	t.Setenv("RAGFLOW_MEMORY_INGEST_WRITE_TOPICS", "false")
	t.Setenv("RAGFLOW_MEMORY_INGEST_WRITE_TRANSCRIPT", "FALSE")
	t.Setenv("RAGFLOW_MEMORY_INGEST_MAX_MEMORY_IDS", "2")
	t.Setenv("RAGFLOW_MEMORY_INGEST_MAX_BATCH_TURNS", "20")
	t.Setenv("RAGFLOW_MEMORY_INGEST_MAX_BATCH_CHARS", "800")
	t.Setenv("RAGFLOW_MEMORY_INGEST_WINDOW_CHARS", "100")
	t.Setenv("RAGFLOW_MEMORY_INGEST_EARLIER_CONTEXT_CHARS", "400")
	want = MemoryIngestConfig{
		MaxMemoryIDs: 2, MaxBatchTurns: 20, MaxBatchChars: 800, WindowChars: 100, EarlierContextChars: 400,
	}
	if err := cfg.ParseMemoryConfig(v); err != nil || cfg.GetMemoryConfig().Ingest != want {
		t.Fatalf("env ingest config = %+v, err = %v", cfg.GetMemoryConfig().Ingest, err)
	}
	t.Setenv("RAGFLOW_MEMORY_INGEST_EARLIER_CONTEXT_CHARS", "0")
	if err := cfg.ParseMemoryConfig(v); err != nil || cfg.GetMemoryConfig().Ingest.EarlierContextChars != 0 {
		t.Fatalf("zero earlier context = %+v, err = %v", cfg.GetMemoryConfig().Ingest, err)
	}
}

func TestParseMemoryIngestConfigRejectsInvalidValues(t *testing.T) {
	for _, tc := range []struct {
		field string
		yaml  []string
		env   []string
	}{
		{"write_topics", []string{"1", "yes", "'false'"}, []string{"1", "yes", ""}},
		{"write_transcript", []string{"0", "[]"}, []string{"not-a-bool", ""}},
		{"max_memory_ids", []string{"0", "-1", "false"}, []string{"0", "-1", "false"}},
		{"max_batch_turns", []string{"0", "2.5"}, []string{"0", "2.5"}},
		{"max_batch_chars", []string{"0", "99999999999999999999"}, []string{"0", "99999999999999999999"}},
		{"window_chars", []string{"0", "1.0"}, []string{"0", "many", ""}},
		{"earlier_context_chars", []string{"-1", "0.5"}, []string{"-1", "0.5"}},
	} {
		t.Run(tc.field, func(t *testing.T) {
			key := "memory.ingest." + tc.field
			v := viper.New()
			v.SetConfigType("yaml")
			cfg := &Config{}
			for _, input := range append(tc.yaml, "null", "~", "") {
				yaml := "memory:\n  ingest:\n    " + tc.field + ": " + input + "\n"
				if err := v.ReadConfig(strings.NewReader(yaml)); err != nil {
					t.Fatal(err)
				}
				if err := cfg.ParseMemoryConfig(v); err == nil || !strings.Contains(err.Error(), key) {
					t.Errorf("YAML %q = %v, want an error naming %s", input, err, key)
				}
			}
			envKey := "RAGFLOW_MEMORY_INGEST_" + strings.ToUpper(tc.field)
			for _, input := range tc.env {
				t.Setenv(envKey, input)
				if err := cfg.ParseMemoryConfig(viper.New()); err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), envKey) {
					t.Errorf("env %q = %v, want an error naming %s and %s", input, err, key, envKey)
				}
			}
		})
	}
}

func TestParseMemoryAnswerConfigYAMLAndEnv(t *testing.T) {
	const key = "memory.answer.max_context_tokens"
	const env = "RAGFLOW_MEMORY_ANSWER_MAX_CONTEXT_TOKENS"
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader("memory:\n  answer:\n    max_context_tokens: 2048\n")); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{}
	if err := cfg.ParseMemoryConfig(v); err != nil || cfg.GetMemoryConfig().Answer.MaxContextTokens != 2048 {
		t.Fatalf("YAML answer config = %+v, err=%v", cfg.GetMemoryConfig().Answer, err)
	}
	for _, invalid := range []interface{}{0, -1, 7, 8.5, "bad", true} {
		v.Set(key, invalid)
		if err := cfg.ParseMemoryConfig(v); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("YAML %v: err=%v, want error naming %s", invalid, err, key)
		}
	}
	t.Setenv(env, "1024")
	if err := cfg.ParseMemoryConfig(v); err != nil || cfg.GetMemoryConfig().Answer.MaxContextTokens != 1024 {
		t.Fatalf("env answer config = %+v, err=%v", cfg.GetMemoryConfig().Answer, err)
	}
	for _, invalid := range []string{"0", "-1", "1.5", "bad", ""} {
		t.Setenv(env, invalid)
		if err := cfg.ParseMemoryConfig(v); err == nil || !strings.Contains(err.Error(), env) || !strings.Contains(err.Error(), key) {
			t.Errorf("env %q: err=%v, want error naming %s and %s", invalid, err, env, key)
		}
	}
	t.Setenv(env, "7")
	if err := cfg.ParseMemoryConfig(v); err == nil || !strings.Contains(err.Error(), key) {
		t.Errorf("env below the minimum: got %v, want error naming %s", err, key)
	}
	t.Setenv(env, "8")
	if err := cfg.ParseMemoryConfig(v); err != nil || cfg.GetMemoryConfig().Answer.MaxContextTokens != 8 {
		t.Fatalf("minimum answer config = %+v, err=%v", cfg.GetMemoryConfig().Answer, err)
	}
}

func TestParseMemoryAnswerConfigRejectsExplicitYAMLNull(t *testing.T) {
	for _, layout := range []struct{ name, key string }{
		{"nested", "memory:\n  answer:\n    max_context_tokens:"},
		{"dotted_leaf", "memory:\n  answer.max_context_tokens:"},
		{"dotted_parent", "memory.answer:\n  max_context_tokens:"},
		{"dotted_root", "memory.answer.max_context_tokens:"},
	} {
		t.Run(layout.name, func(t *testing.T) {
			v := viper.New()
			v.SetConfigType("yaml")
			cfg := &Config{}
			if err := v.ReadConfig(strings.NewReader(layout.key + " 8\n")); err != nil {
				t.Fatal(err)
			}
			if err := cfg.ParseMemoryConfig(v); err != nil || cfg.GetMemoryConfig().Answer.MaxContextTokens != 8 {
				t.Fatalf("valid config=%+v err=%v", cfg.GetMemoryConfig().Answer, err)
			}
			for _, null := range []string{"null", "~", ""} {
				if err := v.ReadConfig(strings.NewReader(layout.key + " " + null + "\n")); err != nil {
					t.Fatal(err)
				}
				if err := cfg.ParseMemoryConfig(v); err == nil || !strings.Contains(err.Error(), "memory.answer.max_context_tokens") {
					t.Errorf("explicit YAML %q: err=%v, want error naming the field", null, err)
				}
			}
			t.Setenv("RAGFLOW_MEMORY_ANSWER_MAX_CONTEXT_TOKENS", "8")
			if err := cfg.ParseMemoryConfig(v); err != nil || cfg.GetMemoryConfig().Answer.MaxContextTokens != 8 {
				t.Fatalf("env override: config=%+v err=%v", cfg.GetMemoryConfig().Answer, err)
			}
		})
	}
}

func TestParseMemoryConfigYAMLAndEnvOverrides(t *testing.T) {
	v := viper.New()
	v.Set("memory.retrieval", map[string]interface{}{
		"arm_candidate_cap": 80,
		"fusion_pool_cap":   200,
		"rerank_pool_cap":   150,
	})
	cfg := &Config{}
	if err := cfg.ParseMemoryConfig(v); err != nil {
		t.Fatalf("ParseMemoryConfig YAML: %v", err)
	}
	got := cfg.GetMemoryConfig().Retrieval
	if got.ArmCandidateCap != 80 || got.FusionPoolCap != 200 || got.RerankPoolCap != 150 {
		t.Fatalf("YAML config = %+v, want 80/200/150", got)
	}

	t.Setenv("RAGFLOW_MEMORY_RETRIEVAL_ARM_CANDIDATE_CAP", "60")
	t.Setenv("RAGFLOW_MEMORY_RETRIEVAL_FUSION_POOL_CAP", "180")
	t.Setenv("RAGFLOW_MEMORY_RETRIEVAL_RERANK_POOL_CAP", "90")
	if err := cfg.ParseMemoryConfig(viper.New()); err != nil {
		t.Fatalf("ParseMemoryConfig env-only: %v", err)
	}
	got = cfg.GetMemoryConfig().Retrieval
	if got.ArmCandidateCap != 60 || got.FusionPoolCap != 180 || got.RerankPoolCap != 90 {
		t.Fatalf("env-only config = %+v, want 60/180/90", got)
	}

	// Env overrides YAML values.
	if err := cfg.ParseMemoryConfig(v); err != nil {
		t.Fatalf("ParseMemoryConfig env over YAML: %v", err)
	}
	got = cfg.GetMemoryConfig().Retrieval
	if got.ArmCandidateCap != 60 || got.FusionPoolCap != 180 || got.RerankPoolCap != 90 {
		t.Fatalf("env over YAML = %+v, want 60/180/90", got)
	}
}

func TestParseMemoryConfigRejectsInvalidValues(t *testing.T) {
	t.Run("yaml zero and negative and non-integer", func(t *testing.T) {
		for _, tc := range []struct {
			key   string
			value interface{}
		}{
			{"memory.retrieval.arm_candidate_cap", 0},
			{"memory.retrieval.arm_candidate_cap", -5},
			{"memory.retrieval.arm_candidate_cap", "many"},
			{"memory.retrieval.arm_candidate_cap", 12.5},
			{"memory.retrieval.arm_candidate_cap", true},
			{"memory.retrieval.fusion_pool_cap", 0},
			{"memory.retrieval.rerank_pool_cap", -1},
		} {
			v := viper.New()
			v.Set(tc.key, tc.value)
			err := (&Config{}).ParseMemoryConfig(v)
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("%s=%v: err=%v, want error naming %s", tc.key, tc.value, err, tc.key)
			}
		}
	})

	t.Run("env invalid values", func(t *testing.T) {
		for _, tc := range []struct {
			env   string
			value string
		}{
			{"RAGFLOW_MEMORY_RETRIEVAL_ARM_CANDIDATE_CAP", ""},
			{"RAGFLOW_MEMORY_RETRIEVAL_ARM_CANDIDATE_CAP", "0"},
			{"RAGFLOW_MEMORY_RETRIEVAL_FUSION_POOL_CAP", "abc"},
			{"RAGFLOW_MEMORY_RETRIEVAL_RERANK_POOL_CAP", "-2"},
		} {
			t.Run(tc.env+"="+tc.value, func(t *testing.T) {
				t.Setenv(tc.env, tc.value)
				err := (&Config{}).ParseMemoryConfig(viper.New())
				if err == nil || !strings.Contains(err.Error(), tc.env) {
					t.Fatalf("%s=%q: err=%v, want error naming %s", tc.env, tc.value, err, tc.env)
				}
			})
		}
	})

	t.Run("rerank cap greater than fusion cap", func(t *testing.T) {
		v := viper.New()
		v.Set("memory.retrieval.fusion_pool_cap", 100)
		v.Set("memory.retrieval.rerank_pool_cap", 101)
		err := (&Config{}).ParseMemoryConfig(v)
		if err == nil || !strings.Contains(err.Error(), "memory.retrieval.rerank_pool_cap") || !strings.Contains(err.Error(), "memory.retrieval.fusion_pool_cap") {
			t.Fatalf("err=%v, want error naming both rerank_pool_cap and fusion_pool_cap", err)
		}
	})
}

func TestParseMemoryConsolidationAndGraphConfig(t *testing.T) {
	cfg := &Config{}
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
memory:
  consolidation:
    batch_size: 30
    merge_batch_size: 5
    observation_scan: 20
    observation_limit: 6
  graph:
    write_links: true
    entity_candidate_scan: 41
    entity_mention_limit: 42
`)); err != nil {
		t.Fatal(err)
	}
	if err := cfg.ParseMemoryConfig(v); err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.GetMemoryConfig().Consolidation, (MemoryConsolidationConfig{30, 5, 20, 6}); got != want {
		t.Fatalf("consolidation YAML = %+v, want %+v", got, want)
	}
	if got, want := cfg.GetMemoryConfig().Graph, (MemoryGraphConfig{true, 41, 42}); got != want {
		t.Fatalf("graph YAML = %+v, want %+v", got, want)
	}

	t.Setenv("RAGFLOW_MEMORY_CONSOLIDATION_BATCH_SIZE", " 18 ")
	t.Setenv("RAGFLOW_MEMORY_CONSOLIDATION_MERGE_BATCH_SIZE", "4")
	t.Setenv("RAGFLOW_MEMORY_CONSOLIDATION_OBSERVATION_SCAN", "35")
	t.Setenv("RAGFLOW_MEMORY_CONSOLIDATION_OBSERVATION_LIMIT", "9")
	t.Setenv("RAGFLOW_MEMORY_GRAPH_WRITE_LINKS", " FALSE ")
	t.Setenv("RAGFLOW_MEMORY_GRAPH_ENTITY_CANDIDATE_SCAN", "11")
	t.Setenv("RAGFLOW_MEMORY_GRAPH_ENTITY_MENTION_LIMIT", "12")
	for _, source := range []*viper.Viper{v, viper.New()} {
		if err := cfg.ParseMemoryConfig(source); err != nil {
			t.Fatal(err)
		}
		if got, want := cfg.GetMemoryConfig().Consolidation, (MemoryConsolidationConfig{18, 4, 35, 9}); got != want {
			t.Fatalf("consolidation environment = %+v, want %+v", got, want)
		}
		if got, want := cfg.GetMemoryConfig().Graph, (MemoryGraphConfig{false, 11, 12}); got != want {
			t.Fatalf("graph environment = %+v, want %+v", got, want)
		}
	}
}

func TestParseMemoryConsolidationAndGraphRejectsInvalidConfig(t *testing.T) {
	for _, tc := range []struct {
		yaml, key, env, value string
	}{
		{yaml: "graph: null", key: "memory.graph"},
		{yaml: "consolidation: []", key: "memory.consolidation"},
		{yaml: "graph: {write_links: null}", key: "memory.graph.write_links"},
		{yaml: "graph: {write_links: 1}", key: "memory.graph.write_links"},
		{yaml: "graph: {entity_candidate_scan: 0}", key: "memory.graph.entity_candidate_scan"},
		{yaml: "graph: {entity_mention_limit: null}", key: "memory.graph.entity_mention_limit"},
		{yaml: "consolidation: {batch_size: 0}", key: "memory.consolidation.batch_size"},
		{yaml: "consolidation: {merge_batch_size: 1.5}", key: "memory.consolidation.merge_batch_size"},
		{yaml: "consolidation: {observation_scan: null}", key: "memory.consolidation.observation_scan"},
		{yaml: "consolidation: {observation_limit: -1}", key: "memory.consolidation.observation_limit"},
		{yaml: "consolidation: {batch_size: 18, merge_batch_size: 19}", key: "memory.consolidation.merge_batch_size"},
		{yaml: "consolidation: {observation_scan: 5, observation_limit: 6}", key: "memory.consolidation.observation_limit"},
		{key: "memory.graph.write_links", env: "RAGFLOW_MEMORY_GRAPH_WRITE_LINKS", value: "1"},
		{key: "memory.consolidation.merge_batch_size", env: "RAGFLOW_MEMORY_CONSOLIDATION_MERGE_BATCH_SIZE", value: ""},
		{key: "memory.consolidation.merge_batch_size", env: "RAGFLOW_MEMORY_CONSOLIDATION_MERGE_BATCH_SIZE", value: "999999999999999999999"},
		{yaml: "consolidation: {batch_size: 20}", key: "memory.consolidation.merge_batch_size", env: "RAGFLOW_MEMORY_CONSOLIDATION_MERGE_BATCH_SIZE", value: "21"},
	} {
		t.Run(tc.key+"/"+tc.yaml+"/"+tc.value, func(t *testing.T) {
			v := viper.New()
			if tc.yaml != "" {
				v.SetConfigType("yaml")
				if err := v.ReadConfig(strings.NewReader("memory:\n  " + tc.yaml + "\n")); err != nil {
					t.Fatal(err)
				}
			}
			if tc.env != "" {
				t.Setenv(tc.env, tc.value)
			}
			err := (&Config{}).ParseMemoryConfig(v)
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("parse error = %v, want an error naming %s", err, tc.key)
			}
		})
	}
}

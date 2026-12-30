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
	"os"
	"strings"
	"testing"

	"ragflow/internal/common"
)

// clearMemoryEnv isolates tests from deployment settings. Setenv registers
// cleanup before Unsetenv so an explicit empty value remains distinguishable.
func clearMemoryEnv(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(name, "RAGFLOW_MEMORY_") {
			continue
		}
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParseMemoryConfigDefaults(t *testing.T) {
	clearMemoryEnv(t)
	cfg := &Config{}
	if err := cfg.ParseMemoryConfig(); err != nil {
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
		TranscriptWindowChars: 3000, EarlierContextChars: 6000,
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

func TestMemoryWriteSwitchNames(t *testing.T) {
	for got, want := range map[string]string{
		common.EnvMemoryIngestWriteTopics:     "RAGFLOW_MEMORY_INGEST_WRITE_TOPICS",
		common.EnvMemoryIngestWriteTranscript: "RAGFLOW_MEMORY_INGEST_WRITE_TRANSCRIPT",
		common.EnvMemoryGraphWriteLinks:       "RAGFLOW_MEMORY_GRAPH_WRITE_LINKS",
	} {
		if got != want {
			t.Errorf("write switch name = %q, want %q", got, want)
		}
	}
}

func TestParseMemoryWriteSwitches(t *testing.T) {
	clearMemoryEnv(t)
	var cfg Config
	t.Setenv(common.EnvMemoryIngestWriteTopics, " true ")
	t.Setenv(common.EnvMemoryIngestWriteTranscript, "TRUE")
	t.Setenv(common.EnvMemoryGraphWriteLinks, "True")
	if err := cfg.ParseMemoryConfig(); err != nil {
		t.Fatal(err)
	}
	want := DefaultMemoryConfig()
	want.Ingest.WriteTopics = true
	want.Ingest.WriteTranscript = true
	want.Graph.WriteLinks = true
	if got := cfg.GetMemoryConfig(); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseMemoryIngestConfigEnv(t *testing.T) {
	clearMemoryEnv(t)
	var cfg Config
	t.Setenv(common.EnvMemoryIngestWriteTopics, "false")
	t.Setenv(common.EnvMemoryIngestWriteTranscript, "FALSE")
	t.Setenv(common.EnvMemoryIngestMaxMemoryIDs, "2")
	t.Setenv(common.EnvMemoryIngestMaxBatchTurns, "20")
	t.Setenv(common.EnvMemoryIngestMaxBatchChars, "800")
	t.Setenv(common.EnvMemoryIngestTranscriptWindowChars, "1500")
	t.Setenv(common.EnvMemoryIngestEarlierContextChars, "400")
	want := MemoryIngestConfig{
		MaxMemoryIDs: 2, MaxBatchTurns: 20, MaxBatchChars: 800, TranscriptWindowChars: 1500, EarlierContextChars: 400,
	}
	if err := cfg.ParseMemoryConfig(); err != nil || cfg.GetMemoryConfig().Ingest != want {
		t.Fatalf("env ingest config = %+v, err = %v", cfg.GetMemoryConfig().Ingest, err)
	}
	t.Setenv(common.EnvMemoryIngestEarlierContextChars, "0")
	if err := cfg.ParseMemoryConfig(); err != nil || cfg.GetMemoryConfig().Ingest.EarlierContextChars != 0 {
		t.Fatalf("zero earlier context = %+v, err = %v", cfg.GetMemoryConfig().Ingest, err)
	}
}

func TestParseMemoryIngestConfigIgnoresRemovedFactsWindowEnv(t *testing.T) {
	clearMemoryEnv(t)
	t.Setenv("RAGFLOW_MEMORY_INGEST_WINDOW_CHARS", "100")
	var cfg Config
	if err := cfg.ParseMemoryConfig(); err != nil {
		t.Fatalf("ParseMemoryConfig with removed env = %v", err)
	}
	if got, want := cfg.GetMemoryConfig().Ingest, DefaultMemoryIngestConfig(); got != want {
		t.Fatalf("ingest config = %+v, want %+v", got, want)
	}
}

func TestParseMemoryAnswerConfigEnv(t *testing.T) {
	clearMemoryEnv(t)

	const env = common.EnvMemoryAnswerMaxContextTokens
	var cfg Config
	t.Setenv(env, "1024")
	if err := cfg.ParseMemoryConfig(); err != nil || cfg.GetMemoryConfig().Answer.MaxContextTokens != 1024 {
		t.Fatalf("env answer config = %+v, err=%v", cfg.GetMemoryConfig().Answer, err)
	}
	for _, invalid := range []string{"0", "-1", "1.5", "bad", ""} {
		t.Setenv(env, invalid)
		if err := cfg.ParseMemoryConfig(); err == nil || !strings.Contains(err.Error(), env) {
			t.Errorf("env %q: err=%v, want error naming %s", invalid, err, env)
		}
	}
	t.Setenv(env, "7")
	if err := cfg.ParseMemoryConfig(); err == nil || !strings.Contains(err.Error(), env) {
		t.Errorf("env below the minimum: got %v, want error naming %s", err, env)
	}
	t.Setenv(env, "8")
	if err := cfg.ParseMemoryConfig(); err != nil || cfg.GetMemoryConfig().Answer.MaxContextTokens != 8 {
		t.Fatalf("minimum answer config = %+v, err=%v", cfg.GetMemoryConfig().Answer, err)
	}
}

func TestParseMemoryAdvancedSettings(t *testing.T) {
	clearMemoryEnv(t)
	var cfg Config
	dir := t.TempDir()
	t.Setenv(common.EnvMemoryTraceDir, dir)
	t.Setenv(common.EnvMemoryRetrievalArmCandidateCap, "80")
	t.Setenv(common.EnvMemoryRetrievalFusionPoolCap, "200")
	t.Setenv(common.EnvMemoryRetrievalRerankPoolCap, "150")
	t.Setenv(common.EnvMemoryConsolidationBatchSize, " 18 ")
	t.Setenv(common.EnvMemoryConsolidationMergeBatchSize, "4")
	t.Setenv(common.EnvMemoryConsolidationObservationScan, "35")
	t.Setenv(common.EnvMemoryConsolidationObservationLimit, "9")
	t.Setenv(common.EnvMemoryGraphWriteLinks, " FALSE ")
	t.Setenv(common.EnvMemoryGraphEntityCandidateScan, "11")
	t.Setenv(common.EnvMemoryGraphEntityMentionLimit, "12")

	if err := cfg.ParseMemoryConfig(); err != nil {
		t.Fatal(err)
	}
	if got := cfg.GetMemoryConfig(); got.TraceDir != dir || got.Retrieval != (MemoryRetrievalConfig{80, 200, 150}) {
		t.Fatalf("unexpected trace or retrieval settings: %+v", got)
	}
	if got, want := cfg.GetMemoryConfig().Consolidation, (MemoryConsolidationConfig{18, 4, 35, 9}); got != want {
		t.Fatalf("consolidation environment = %+v, want %+v", got, want)
	}
	if got, want := cfg.GetMemoryConfig().Graph, (MemoryGraphConfig{false, 11, 12}); got != want {
		t.Fatalf("graph environment = %+v, want %+v", got, want)
	}
}

func TestParseMemoryRejectsInvalidEnv(t *testing.T) {
	clearMemoryEnv(t)
	for _, tc := range []struct{ env, value string }{
		{common.EnvMemoryIngestWriteTopics, "1"},
		{common.EnvMemoryIngestWriteTopics, "yes"},
		{common.EnvMemoryIngestWriteTopics, ""},
		{common.EnvMemoryIngestWriteTranscript, "not-a-bool"},
		{common.EnvMemoryIngestWriteTranscript, ""},
		{common.EnvMemoryIngestMaxMemoryIDs, "0"},
		{common.EnvMemoryIngestMaxMemoryIDs, "-1"},
		{common.EnvMemoryIngestMaxMemoryIDs, "false"},
		{common.EnvMemoryIngestMaxBatchTurns, "0"},
		{common.EnvMemoryIngestMaxBatchTurns, "2.5"},
		{common.EnvMemoryIngestMaxBatchChars, "0"},
		{common.EnvMemoryIngestMaxBatchChars, "99999999999999999999"},
		{common.EnvMemoryIngestTranscriptWindowChars, "0"},
		{common.EnvMemoryIngestTranscriptWindowChars, "-1"},
		{common.EnvMemoryIngestTranscriptWindowChars, "many"},
		{common.EnvMemoryIngestTranscriptWindowChars, ""},
		{common.EnvMemoryIngestEarlierContextChars, "-1"},
		{common.EnvMemoryIngestEarlierContextChars, "0.5"},
		{common.EnvMemoryRetrievalArmCandidateCap, "0"},
		{common.EnvMemoryRetrievalFusionPoolCap, "-1"},
		{common.EnvMemoryRetrievalRerankPoolCap, "1.5"},
		{common.EnvMemoryRetrievalRerankPoolCap, "301"},
		{common.EnvMemoryConsolidationBatchSize, "11"},
		{common.EnvMemoryConsolidationMergeBatchSize, ""},
		{common.EnvMemoryConsolidationMergeBatchSize, "999999999999999999999"},
		{common.EnvMemoryConsolidationObservationLimit, "301"},
		{common.EnvMemoryConsolidationObservationScan, "0"},
		{common.EnvMemoryGraphWriteLinks, "1"},
		{common.EnvMemoryGraphEntityCandidateScan, "0"},
		{common.EnvMemoryGraphEntityMentionLimit, "-1"},
	} {
		t.Run(tc.env+"/"+tc.value, func(t *testing.T) {
			env := tc.env
			t.Setenv(env, tc.value)
			var cfg Config
			if err := cfg.ParseMemoryConfig(); err == nil || !strings.Contains(err.Error(), env) {
				t.Fatalf("expected error naming %s, got %v", env, err)
			}
		})
	}
}

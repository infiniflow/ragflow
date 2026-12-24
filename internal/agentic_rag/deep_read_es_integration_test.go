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

//go:build integration

package agentic_rag

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/server/config"
	"ragflow/internal/utility"
)

func esIntegrationConfig(t *testing.T) config.ElasticsearchConfig {
	t.Helper()
	cfg := config.ElasticsearchConfig{
		Hosts:    common.GetEnv(common.EnvESHost),
		Username: common.GetEnv(common.EnvESUsername),
		Password: common.GetEnv(common.EnvESPassword),
	}
	if cfg.Hosts == "" || cfg.Username == "" || cfg.Password == "" {
		if path, err := utility.FindConfFileInProject("service_conf.yaml"); err == nil {
			if raw, rerr := os.ReadFile(*path); rerr == nil {
				var parsed struct {
					ES struct {
						Hosts    string `yaml:"hosts"`
						Username string `yaml:"username"`
						Password string `yaml:"password"`
					} `yaml:"es"`
				}
				if yaml.Unmarshal(raw, &parsed) == nil {
					if cfg.Hosts == "" {
						cfg.Hosts = parsed.ES.Hosts
					}
					if cfg.Username == "" {
						cfg.Username = parsed.ES.Username
					}
					if cfg.Password == "" {
						cfg.Password = parsed.ES.Password
					}
				}
			}
		}
	}
	if cfg.Hosts == "" {
		cfg.Hosts = "http://localhost:1200"
	}
	if cfg.Username == "" {
		cfg.Username = "elastic"
	}
	if cfg.Password == "" {
		cfg.Password = "infini_rag_flow"
	}
	return cfg
}

func buildSizedChineseChunk(marker string, targetRunes int) string {
	prefix := "<table><tr><th>阶段</th><th>流程说明</th></tr><tr><td>" + marker + "</td><td>"
	suffix := "（末尾结论：" + marker + "_tail）</td></tr></table>"
	need := targetRunes - utf8.RuneCountInString(prefix) - utf8.RuneCountInString(suffix)
	if need < 0 {
		need = 0
	}
	unit := "新产品设计研发项目管理控制流程立项评审设计验证试产转量产阶段节点验收标准"
	unitRunes := []rune(unit)
	var b strings.Builder
	b.WriteString(prefix)
	for written := 0; written < need; {
		rem := need - written
		if rem >= len(unitRunes) {
			b.WriteString(unit)
			written += len(unitRunes)
		} else {
			b.WriteString(string(unitRunes[:rem]))
			written += rem
		}
	}
	b.WriteString(suffix)
	return b.String()
}

// TestFetchScopedIgnoreAbove_ES pins that list_chunks (FetchChunksByID,
// ListDocumentChunkIndex, ListByDocIDs) reads chunks longer than Elasticsearch's
// content_with_weight ignore_above ceiling (10 000 chars in conf/mapping.json),
// both in single-chunk documents and alongside normal chunks in mixed documents.
//
// Requires a running Elasticsearch; set ES_TEST=1 to run.
func TestFetchScopedIgnoreAbove_ES(t *testing.T) {
	if common.GetEnv(common.EnvESTest) != "1" {
		t.Skip("Skipping ES integration test; set ES_TEST=1 to run")
	}

	ctx := t.Context()
	esEngine, err := elasticsearch.NewEngine(ctx, esIntegrationConfig(t))
	if err != nil {
		t.Fatalf("elasticsearch.NewEngine: %v", err)
	}

	const (
		tenantID  = "agentic_deep_read_ignore_above_test"
		indexName = corpusIndexPrefix + tenantID
		kbID      = "kb_ignore_above"
	)
	_ = esEngine.DropChunkStore(ctx, indexName, kbID)
	t.Cleanup(func() {
		_ = esEngine.DropChunkStore(context.Background(), indexName, kbID)
	})

	body10k := buildSizedChineseChunk("mark10k", 10000)
	body10k1 := buildSizedChineseChunk("mark10k1", 10001)
	body13k5 := buildSizedChineseChunk("mark13k5", 13500)
	bodyShort := buildSizedChineseChunk("markshort", 500)

	chunks := []map[string]interface{}{
		{
			"id": "ck_10k", "doc_id": "doc_10k", "kb_id": kbID,
			"docnm_kwd": "boundary_10k.xls", "available_int": 1, "page_num_int": 1, "chunk_order_int": 1,
			"content_with_weight": body10k, "content_ltks": "mark10k 流程", "content_sm_ltks": "mark10k 流程",
		},
		{
			"id": "ck_10k1", "doc_id": "doc_10k1", "kb_id": kbID,
			"docnm_kwd": "boundary_10k1.xls", "available_int": 1, "page_num_int": 1, "chunk_order_int": 1,
			"content_with_weight": body10k1, "content_ltks": "mark10k1 流程", "content_sm_ltks": "mark10k1 流程",
		},
		{
			"id": "ck_13k5", "doc_id": "doc_13k5", "kb_id": kbID,
			"docnm_kwd": "新产品设计研发项目管理控制流程.xls", "available_int": 1, "page_num_int": 1, "chunk_order_int": 1,
			"content_with_weight": body13k5, "content_ltks": "mark13k5 新产品 流程", "content_sm_ltks": "mark13k5 新产品 流程",
		},
		{
			"id": "ck_mix_short", "doc_id": "doc_mixed", "kb_id": kbID,
			"docnm_kwd": "mixed.xls", "available_int": 1, "page_num_int": 1, "chunk_order_int": 1,
			"content_with_weight": bodyShort, "content_ltks": "markshort 流程", "content_sm_ltks": "markshort 流程",
		},
		{
			"id": "ck_mix_large", "doc_id": "doc_mixed", "kb_id": kbID,
			"docnm_kwd": "mixed.xls", "available_int": 1, "page_num_int": 1, "chunk_order_int": 2,
			"content_with_weight": body13k5, "content_ltks": "mark13k5 流程", "content_sm_ltks": "mark13k5 流程",
		},
	}
	if _, err := esEngine.InsertChunks(ctx, chunks, indexName, kbID, "Chinese"); err != nil {
		t.Fatalf("InsertChunks: %v", err)
	}

	runCtx := WithDatasetTenants(ctx, map[string]string{kbID: tenantID})

	grepAdapter := NewGrepAdapter(esEngine)
	origResolve := resolveDocumentOwner
	resolveDocumentOwner = func(_ context.Context, _ string) (string, error) { return kbID, nil }
	t.Cleanup(func() { resolveDocumentOwner = origResolve })

	origGrep := runtime.GetGrepService()
	runtime.SetGrepService(grepAdapter)
	t.Cleanup(func() { runtime.SetGrepService(origGrep) })

	listTool := NewListChunksTool([]string{kbID})

	// 1. Single-chunk docs at 10 000, 10 001 (just past ignore_above), and 13 500 runes.
	for _, tc := range []struct {
		docID   string
		chunkID string
		marker  string
		wantLen int
	}{
		{"doc_10k", "ck_10k", "mark10k_tail", 10000},
		{"doc_10k1", "ck_10k1", "mark10k1_tail", 10001},
		{"doc_13k5", "ck_13k5", "mark13k5_tail", 13500},
	} {
		fetched, err := grepAdapter.FetchChunksByID(runCtx, runtime.GrepRequest{
			DatasetIDs: []string{kbID},
			DocScope:   []string{tc.docID},
			ChunkScope: []string{tc.chunkID},
		})
		if err != nil {
			t.Fatalf("%s FetchChunksByID: %v", tc.docID, err)
		}
		if len(fetched) != 1 || utf8.RuneCountInString(fetched[0].Content) != tc.wantLen {
			t.Fatalf("%s FetchChunksByID = %d chunks (runes=%d), want 1 chunk with %d runes",
				tc.docID, len(fetched), func() int {
					if len(fetched) == 0 {
						return 0
					}
					return utf8.RuneCountInString(fetched[0].Content)
				}(), tc.wantLen)
		}

		idx, err := grepAdapter.ListDocumentChunkIndex(runCtx, runtime.GrepRequest{
			DatasetIDs: []string{kbID},
			DocScope:   []string{tc.docID},
		})
		if err != nil {
			t.Fatalf("%s ListDocumentChunkIndex: %v", tc.docID, err)
		}
		if len(idx) != 1 || idx[0].ID != tc.chunkID {
			t.Fatalf("%s ListDocumentChunkIndex = %+v, want [%s]", tc.docID, idx, tc.chunkID)
		}

		byDoc, err := grepAdapter.ListByDocIDs(runCtx, runtime.GrepRequest{
			DatasetIDs: []string{kbID},
			DocScope:   []string{tc.docID},
		})
		if err != nil {
			t.Fatalf("%s ListByDocIDs: %v", tc.docID, err)
		}
		if len(byDoc) != 1 || !strings.Contains(byDoc[0].Content, tc.marker) {
			t.Fatalf("%s ListByDocIDs = %d chunks, want 1 chunk containing %q", tc.docID, len(byDoc), tc.marker)
		}

		for _, nb := range []int{0, 1} {
			out, err := listTool.InvokableRun(WithEvidenceRegistry(runCtx, NewEvidenceRegistry()), fmt.Sprintf(
				`{"doc_id":%q,"anchor_chunk_ids":[%q],"number_neighbors":%d,"intent":"read full workflow"}`,
				tc.docID, tc.chunkID, nb,
			))
			if err != nil {
				t.Fatalf("%s list_chunks(nb=%d): %v", tc.docID, nb, err)
			}
			if !strings.Contains(out, `fetched="1"`) || !strings.Contains(out, tc.marker) {
				t.Fatalf("%s list_chunks(nb=%d) did not return full chunk content: %s", tc.docID, nb, truncateForLog(out, 400))
			}
		}
	}

	// 2. Mixed document: both the short chunk and the >10 000-rune chunk must survive.
	mixIdx, err := grepAdapter.ListDocumentChunkIndex(runCtx, runtime.GrepRequest{
		DatasetIDs: []string{kbID},
		DocScope:   []string{"doc_mixed"},
	})
	if err != nil {
		t.Fatalf("doc_mixed ListDocumentChunkIndex: %v", err)
	}
	if len(mixIdx) != 2 || mixIdx[0].ID != "ck_mix_short" || mixIdx[1].ID != "ck_mix_large" {
		t.Fatalf("doc_mixed index = %v, want [ck_mix_short ck_mix_large]", chunkIDs(mixIdx))
	}
	mixOut, err := listTool.InvokableRun(WithEvidenceRegistry(runCtx, NewEvidenceRegistry()),
		`{"doc_id":"doc_mixed","anchor_chunk_ids":["ck_mix_short"],"number_neighbors":1,"intent":"read neighbor oversized chunk"}`)
	if err != nil {
		t.Fatalf("doc_mixed list_chunks: %v", err)
	}
	if !strings.Contains(mixOut, `fetched="2"`) || !strings.Contains(mixOut, "mark13k5_tail") {
		t.Fatalf("doc_mixed neighbor read dropped oversized chunk: %s", truncateForLog(mixOut, 400))
	}
}

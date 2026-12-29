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

package opengauss

import (
	"context"
	"errors"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/server/config"
)

func TestPDFOutlineCodec(t *testing.T) {
	engine := new(Engine)
	const field = "__outline__"
	for _, outline := range []any{
		[]any{map[string]any{"title": "目录\n\"A\"", "depth": 1.0}},
		[]any{}, nil, "", "[invalid",
	} {
		row, err := engine.normalizeChunk(map[string]any{field: outline})
		if err != nil {
			t.Fatal(err)
		}
		if got := decodeColumnValue("chunk", field, row[field]); !reflect.DeepEqual(got, outline) {
			t.Errorf("round trip = %#v, want %#v", got, outline)
		}
	}
	const text = `[{"title":"A"}]`
	for _, input := range []any{text, []map[string]any{{"title": "A"}}} {
		if got, err := engine.encodeUpdateValue("chunk", field, input); err != nil || got != text {
			t.Fatalf("encoded outline = %#v, %v", got, err)
		}
	}
	if _, err := engine.encodeUpdateValue("chunk", field, []any{make(chan int)}); err == nil {
		t.Fatal("expected invalid outline to fail encoding")
	}
	if got := decodeColumnValue("chunk", "content_with_weight", text); got != text {
		t.Fatalf("unexpected conversion of ordinary text: %#v", got)
	}
}

func TestScopedReportShapes(t *testing.T) {
	engine := new(Engine)
	tables := map[string][]string{"ragflow_reports": {"east"}}
	for _, query := range []string{
		"SELECT id FROM (SELECT id FROM ragflow_reports) items",
		"SELECT (SELECT 1) FROM ragflow_reports",
		"WITH items AS (SELECT id FROM ragflow_reports) SELECT id FROM items",
		"SELECT id FROM ragflow_other",
		"SELECT public.lower(id) FROM ragflow_reports",
		"SELECT pg_catalog.reverse(id) FROM ragflow_reports",
		"SELECT other_db.pg_catalog.lower(id) FROM ragflow_reports",
	} {
		if _, ok := engine.ScopeChatSQL(query, tables); ok {
			t.Errorf("accepted unsupported report shape %q", query)
		}
	}
	if _, ok := engine.ScopeChatSQL("SELECT\n count(*) AS total FROM ragflow_reports WHERE id = 'A;B' /* one statement */", tables); !ok {
		t.Fatal("simple aggregate rejected")
	}
	query := "SELECT count(*) FROM ragflow_reports WHERE lower(docnm_kwd) = 'notes'"
	for pass := 1; pass <= 2; pass++ {
		scoped, ok := engine.ScopeChatSQL(query, tables)
		if !ok || !strings.Contains(scoped, "pg_catalog.lower(") || !strings.Contains(scoped, "pg_catalog.count(") {
			t.Fatalf("scope pass %d: %q, accepted=%t", pass, scoped, ok)
		}
		query = scoped
	}
}

func TestConnectionOptionsAndHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	cfg := config.OpenGaussConfig{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Database: "postgres", Schema: "public", Password: "quote' " + t.Name(), SSLMode: "invalid"}
	if _, err := openPool(cfg); err == nil || strings.Contains(err.Error(), t.Name()) {
		t.Fatal("invalid connection options must return a credential-free error")
	}
	cfg.SSLMode = "require"
	pool, err := openPool(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- pool.PingContext(ctx) }()
	listener.(*net.TCPListener).SetDeadline(time.Now().Add(2 * time.Second))
	socket, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("incomplete handshake succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handshake outlived its deadline")
	}
}

func TestDDLWaitCancellation(t *testing.T) {
	lock := make(chan struct{}, 1)
	lock <- struct{}{}
	ddlLocks.Store(t.Name(), lock)
	defer ddlLocks.Delete(t.Name())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	probe := func() (bool, error) { t.Fatal("cancelled waiter took the active lock"); return false, nil }
	err := new(Engine).withDDLLock(ctx, t.Name(), probe, nil)
	if !errors.Is(err, context.Canceled) || len(lock) != 1 {
		t.Fatalf("cancelled wait: %v", err)
	}
}

func TestMemoryEmbeddingsAndTokenOffsets(t *testing.T) {
	row := map[string]any{"q_2_vec": "[1,0]", "q_3_vec": "[0,1,0]"}
	for _, tc := range []struct {
		column string
		want   []float64
	}{{"", []float64{1, 0}}, {"q_3_vec", []float64{0, 1, 0}}} {
		if got := new(Engine).decodeLogicalRow(row, "memory", tc.column)["content_embed"]; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("embedding %s: %v", tc.column, got)
		}
	}
	got := findTokenMatches("文 Go K", "文 go k", map[string]struct{}{"go": {}, "k": {}})
	if marked := applyMatches("文 Go K", got); marked != "文 <em>Go</em> <em>K</em>" {
		t.Errorf("marked text = %q", marked)
	}
	for _, bad := range []any{[][]int{{1, 2}, {3, 4, 5}}, []int{1, 2}} {
		if _, err := encodeIntegerArray("position_int", bad); err == nil {
			t.Errorf("accepted invalid position %v", bad)
		}
	}
}

func TestDefaultChunkSelectFields(t *testing.T) {
	columns := map[string]columnMeta{
		"q_2_vec":       {},
		"q_3_vec":       {},
		"q_2_vec_extra": {},
	}

	baseFields := []string{
		"doc_id",
		"docnm_kwd",
		"kb_id",
		"content_with_weight",
		"doc_type_kwd",
		"img_id",
		"position_int",
	}

	fields := defaultChunkSelectFields(false, columns)

	if !reflect.DeepEqual(fields, baseFields) {
		t.Fatalf("default fields = %#v, want %#v", fields, baseFields)
	}

	fields = defaultChunkSelectFields(true, columns)

	expectedMetadata := []string{
		"doc_id",
		"docnm_kwd",
		"kb_id",
		"content_with_weight",
		"doc_type_kwd",
		"img_id",
		"position_int",
		"extra",
		"available_int",
		"chunk_order_int",
	}

	if len(fields) != 12 {
		t.Fatalf("IncludeUnavailable fields count = %d, want 12; fields = %#v", len(fields), fields)
	}

	if !reflect.DeepEqual(fields[:10], expectedMetadata) {
		t.Fatalf("IncludeUnavailable metadata = %#v, want %#v", fields[:10], expectedMetadata)
	}

	found := make(map[string]bool)
	for _, field := range fields {
		found[field] = true
	}

	for _, vector := range []string{"q_2_vec", "q_3_vec"} {
		if !found[vector] {
			t.Errorf("dynamic vector column %q was not included", vector)
		}
	}

	if found["q_2_vec_extra"] {
		t.Error("non-vector column q_2_vec_extra should not be included")
	}
}

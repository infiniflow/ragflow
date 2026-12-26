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
	"regexp"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"

	"github.com/DATA-DOG/go-sqlmock"
)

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

func TestSearchParentChunkProjection(t *testing.T) {
	common.InitLogger("info", common.FileOutput{}, "opengauss_test")
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	engine := &Engine{db: db}
	fields := []string{"doc_id", "docnm_kwd", "kb_id", "content_with_weight", "doc_type_kwd", "img_id", "position_int", "extra", "available_int", "chunk_order_int", "q_3_vec", "id"}
	mock.ExpectQuery(`SELECT COUNT.*FROM information_schema.tables`).WithArgs("t1").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	columns := sqlmock.NewRows([]string{"column_name", "data_type", "column_default", "is_nullable"})
	for _, field := range fields {
		columns.AddRow(field, "text", nil, "YES")
	}
	mock.ExpectQuery(`SELECT column_name.*FROM information_schema.columns`).WithArgs("t1").WillReturnRows(columns)
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT COUNT.*FROM "t1"`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	projection := `SELECT "` + strings.Join(fields, `", "`) + `" FROM "t1"`
	mock.ExpectQuery(regexp.QuoteMeta(projection)).WillReturnRows(sqlmock.NewRows(fields).
		AddRow("doc", "title", "kb", "parent text", "text", "", "{}", `{"image_refs":[{"image_id":"kb-fig"}]}`, 0, 7, "[1,0,0]", "parent"))
	mock.ExpectRollback()
	res, err := engine.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{"t1"}, KbIDs: []string{"kb"}, IncludeUnavailable: true, Limit: 1,
		Filter: map[string]any{"id": "parent", "doc_id": "doc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Chunks) != 1 {
		t.Fatalf("chunks = %v", res.Chunks)
	}
	row := res.Chunks[0]
	refs := entity.StoredChunkImageRefs(row)
	available, hasAvailable := common.GetInt(row["available_int"])
	order, hasOrder := common.GetInt(row["chunk_order_int"])
	if row["content_with_weight"] != "parent text" || len(refs) != 1 || refs[0].ImageID != "kb-fig" ||
		!hasAvailable || available != 0 || !hasOrder || order != 7 {
		t.Fatalf("parent = %v", row)
	}
	if !reflect.DeepEqual(row["q_3_vec"], []float64{1, 0, 0}) {
		t.Fatalf("stored vector = %v", row["q_3_vec"])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

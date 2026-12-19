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

func TestScopedReportExtensions(t *testing.T) {
	engine := new(Engine)
	tables := map[string][]string{"ragflow_reports": {"east"}}
	fields := map[string]map[string]bool{"ragflow_reports": {"slug_kwd": true, "kb_id": true, "bad key": true}}
	query := "SELECT lower(r.slug_kwd) AS name, count(*) AS n FROM ragflow_reports r WHERE r.slug_kwd = 'intro' GROUP BY lower(r.slug_kwd) ORDER BY name"
	for pass := 1; pass <= 2; pass++ {
		scoped, ok := engine.ScopeChatSQLWithFields(query, tables, fields)
		if !ok || strings.Count(scoped, "r.extra ->> 'slug_kwd'") != 3 || !strings.Contains(scoped, "kb_id IN") {
			t.Fatalf("extension scope pass %d: %q", pass, scoped)
		}
		query = scoped
	}
	alias, ok := engine.ScopeChatSQLWithFields("SELECT count(*) AS slug_kwd FROM ragflow_reports ORDER BY slug_kwd", tables, fields)
	if !ok || !strings.Contains(alias, "ORDER BY slug_kwd") {
		t.Fatalf("rewrote output alias: %q", alias)
	}
	for _, expr := range []string{"extra ->> 'private'", "extra ->> 'kb_id'", "extra ->> 'bad key'",
		"extra ->> doc_id", "extra ->> lower('slug_kwd')", "doc_id ->> 'slug_kwd'", "extra -> 'slug_kwd'"} {
		if _, ok := engine.ScopeChatSQLWithFields("SELECT "+expr+" FROM ragflow_reports", tables, fields); ok {
			t.Errorf("accepted unsupported extraction %s", expr)
		}
	}
}

func TestScopedDistinctOnBindings(t *testing.T) {
	engine := new(Engine)
	tables := map[string][]string{"ragflow_reports": {"east"}}
	fields := map[string]map[string]bool{"ragflow_reports": {"lower": true, "slug_kwd": true}}
	for _, tc := range []struct {
		key, projection string
		rewrite         bool
	}{
		{"slug_kwd", "lower(docnm_kwd) AS slug_kwd", false},
		{"lower", "lower(docnm_kwd)", false},
		{"r.slug_kwd", "lower(docnm_kwd) AS slug_kwd", true},
		{"slug_kwd", "id", true},
	} {
		query := "SELECT DISTINCT ON (" + tc.key + ") " + tc.projection + " FROM ragflow_reports r"
		report, ok := engine.ScopeChatSQLWithFields(query, tables, fields)
		if !ok || strings.Contains(report, "->>") != tc.rewrite {
			t.Errorf("unexpected DISTINCT ON binding: %s => %s", query, report)
		}
	}
}

func TestReportExtractionLabels(t *testing.T) {
	_, stmt, err := parseSelect(`SELECT extra ->> 'slug_kwd', extra ->> 'slug_kwd' AS slug,
		lower(extra ->> 'slug_kwd'), extra ->> 'edition', id FROM ragflow_reports`)
	if err != nil {
		t.Fatal(err)
	}
	if err := expandReportValues(stmt); err != nil {
		t.Fatal(err)
	}
	// Leave nested expressions and unexpanded columns to the database.
	for i, want := range []string{"?column?", "slug", "", "", ""} {
		if got := stmt.TargetList[i].GetResTarget().Name; got != want {
			t.Errorf("target %d: got label %q, want %q", i, got, want)
		}
	}
}

func TestScopedReportCaseLabels(t *testing.T) {
	engine := new(Engine)
	tables := map[string][]string{"ragflow_reports": {"east"}}
	fields := map[string]map[string]bool{"ragflow_reports": {"edition": true}}
	for _, tc := range []struct{ alias, label string }{{"", "edition"}, {" AS display_name", "display_name"}} {
		query := "SELECT DISTINCT ON (" + tc.label + ") CASE WHEN id='a' THEN 'first' ELSE " +
			"CASE WHEN id='b' THEN 'second' ELSE r.edition END END" + tc.alias +
			" FROM ragflow_reports r ORDER BY " + tc.label
		for pass := 1; pass <= 2; pass++ {
			report, ok := engine.ScopeChatSQLWithFields(query, tables, fields)
			if !ok || !strings.Contains(report, "END AS "+tc.label) ||
				!strings.Contains(report, "ORDER BY "+tc.label) || strings.Count(report, "->>") != 1 {
				t.Fatalf("CASE label scope pass %d: %q", pass, report)
			}
			query = report
		}
	}
}

func TestScopedReportTextAndImplicitNames(t *testing.T) {
	engine := new(Engine)
	tables := map[string][]string{"ragflow_reports": {"east"}}
	fields := map[string]map[string]bool{"ragflow_reports": {"lower": true, "count": true, "coalesce": true}}
	for _, tc := range []struct{ projection, order string }{
		{"lower(docnm_kwd)", "lower"}, {"pg_catalog.count(*)", "count"},
		{"coalesce(doc_id, id)", "coalesce"},
		{"CASE WHEN id IS NULL THEN doc_id ELSE lower(docnm_kwd) END", "lower"},
	} {
		query := "SELECT " + tc.projection + " FROM ragflow_reports ORDER BY " + tc.order
		scoped, ok := engine.ScopeChatSQLWithFields(query, tables, fields)
		if !ok || strings.Contains(scoped, "->>") {
			t.Fatalf("rewrote implicit output name: %q", scoped)
		}
	}
	query := "SELECT extra FROM ragflow_reports r WHERE r.extra LIKE '%needle%' ORDER BY extra"
	for pass := 1; pass <= 2; pass++ {
		scoped, ok := engine.ScopeChatSQL(query, tables)
		if !ok || !strings.Contains(scoped, " AS extra") || !strings.Contains(scoped, "kb_id IN") {
			t.Fatalf("whole-object scope pass %d: %q", pass, scoped)
		}
		query = scoped
	}
	for _, expr := range []string{"extra::int", "extra::text[]", "extra::public.text", "id::text",
		"extra::varchar(3)", "lower(extra)::text", "(SELECT extra FROM ragflow_other)::text"} {
		if _, ok := engine.ScopeChatSQL("SELECT "+expr+" FROM ragflow_reports", tables); ok {
			t.Errorf("accepted unsupported cast %s", expr)
		}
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

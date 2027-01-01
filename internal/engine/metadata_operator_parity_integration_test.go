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

package engine_test

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/engine/infinity"
	"ragflow/internal/entity"
	serverconfig "ragflow/internal/server/config"
	"ragflow/internal/service"
	"ragflow/internal/testutil"
)

type metadataParityCase struct {
	name       string
	conditions []map[string]interface{}
	logic      string
	want       []string
	// declines names the engines whose push-down is expected to decline this
	// shape (returning nil, so the in-memory filter answers). Empty means every
	// engine must answer the case through the push-down.
	declines []string
}

func (c metadataParityCase) declinesFor(engineName string) bool {
	for _, name := range c.declines {
		if name == engineName {
			return true
		}
	}
	return false
}

type metadataParityRunner struct {
	name   string
	engine engine.DocEngine
	db     *gorm.DB
	kbID   string
}

// TestMetadataOperatorParity writes one shared metadata fixture to every
// configured engine and asserts that FilterDocIdsByMetaPushdown returns the
// same result for every metadata operator, and that the in-memory fallback
// agrees with it. ragflow_go_integration runs the Infinity side via
// RAGFLOW_INFINITY_URI; set ES_TEST=1 to also exercise Elasticsearch (locally
// or in the ES CI job). If both are configured the engines are compared directly.
func TestMetadataOperatorParity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	var runners []metadataParityRunner
	if common.GetEnv(common.EnvESTest) == "1" {
		runners = append(runners, newESMetadataParityRunner(t, ctx))
	}
	if uri := os.Getenv("RAGFLOW_INFINITY_URI"); uri != "" {
		runners = append(runners, newInfinityMetadataParityRunner(t, ctx, uri))
	}
	if len(runners) == 0 {
		t.Skip("set ES_TEST=1 or RAGFLOW_INFINITY_URI to run metadata operator parity")
	}

	cases := metadataParityCases()
	observed := make(map[string]map[string][]string, len(runners))
	for _, runner := range runners {
		runner := runner
		t.Run(runner.name, func(t *testing.T) {
			observed[runner.name] = make(map[string][]string, len(cases))
			oldDB := dao.DB
			dao.DB = runner.db
			defer func() { dao.DB = oldDB }()
			metaSvc := service.NewMetadataServiceForTest(nil, runner.engine)
			fallbackMeta, universe := parityFlattenedMeta(parityMetadataRows(runner.kbID))
			for _, tc := range cases {
				want := append([]string{}, tc.want...)
				sort.Strings(want)

				// Every production caller normalizes first (a declared list's
				// `=` becomes `in`, and a list field rejects range/text
				// operators), and both halves below are fed the result of that
				// step: handing the engine and the fallback the raw conditions
				// compares two translations of a shape neither one ever sees.
				conditions, err := common.NormalizeMetaConditions(
					parityMetaConditions(tc.conditions), parityFieldTypes(tc.conditions))
				if err != nil {
					t.Fatalf("%s: normalize: %v", tc.name, err)
				}
				engineConditions := common.MetaConditionMaps(conditions)

				got := runner.engine.FilterDocIdsByMetaPushdown(ctx, runner.db, []string{runner.kbID}, engineConditions, tc.logic)
				expectDecline := tc.declinesFor(runner.name)
				switch {
				case expectDecline && got != nil:
					t.Errorf("%s: push-down = %v, want nil (fallback)", tc.name, got)
				case !expectDecline && got == nil:
					t.Errorf("%s: push-down fell back unexpectedly", tc.name)
				case !expectDecline:
					sort.Strings(got)
					if !reflect.DeepEqual(got, want) {
						t.Errorf("%s: doc IDs = %v, want %v", tc.name, got, want)
					}
					observed[runner.name][tc.name] = got
				}

				// A push-down that declines must not change the answer: the
				// in-memory fallback used by both engines has to select the
				// same documents the push-down would have returned.
				fallbackGot := common.MetaFilter(fallbackMeta, &common.MetaFilterInput{
					Conditions: conditions,
					Logic:      tc.logic,
					DocIDs:     universe,
				})
				sort.Strings(fallbackGot)
				if !reflect.DeepEqual(fallbackGot, want) {
					t.Errorf("%s/%s: in-memory fallback = %v, want %v", runner.name, tc.name, fallbackGot, want)
				}

				// The service layer augments `empty` with documents that have
				// no metadata row at all; compare it with the in-memory filter
				// evaluated over the universe including that row-less document.
				serviceGot, ok := metaSvc.FilterDocIDsByMetaPushdownWithTypes(
					ctx, []string{runner.kbID}, engineConditions, tc.logic, parityConditionFieldTypes(conditions))
				if expectDecline {
					if ok {
						t.Errorf("%s: service push-down did not decline", tc.name)
					}
					continue
				}
				if !ok {
					t.Errorf("%s: service push-down unexpectedly declined", tc.name)
					continue
				}
				withRowless := append(append([]string{}, universe...), parityRowlessDocID)
				wantService := common.MetaFilter(fallbackMeta, &common.MetaFilterInput{
					Conditions: conditions,
					Logic:      tc.logic,
					DocIDs:     withRowless,
				})
				sort.Strings(serviceGot)
				sort.Strings(wantService)
				if !reflect.DeepEqual(serviceGot, wantService) {
					t.Errorf("%s/%s: service push-down = %v, want %v", runner.name, tc.name, serviceGot, wantService)
				}
			}
		})
	}

	if len(runners) < 2 {
		return
	}
	for _, tc := range cases {
		if len(tc.declines) > 0 {
			continue
		}
		es, esOK := observed["elasticsearch"][tc.name]
		inf, infOK := observed["infinity"][tc.name]
		if !esOK || !infOK {
			continue
		}
		if !reflect.DeepEqual(es, inf) {
			t.Errorf("%s: ES = %v, Infinity = %v", tc.name, es, inf)
		}
	}
}

func newESMetadataParityRunner(t *testing.T, ctx context.Context) metadataParityRunner {
	t.Helper()
	hosts := common.GetEnv(common.EnvESHost)
	if hosts == "" {
		hosts = "http://localhost:1200"
	}
	username := common.GetEnv(common.EnvESUsername)
	if username == "" {
		username = "elastic"
	}
	password := common.GetEnv(common.EnvESPassword)
	if password == "" {
		password = "infini_rag_flow"
	}
	eng, err := elasticsearch.NewEngine(ctx, serverconfig.ElasticsearchConfig{
		Hosts:    hosts,
		Username: username,
		Password: password,
	})
	if err != nil {
		t.Fatalf("create ES engine: %v", err)
	}
	return setupMetadataParityRunner(t, ctx, "elasticsearch", eng)
}

func newInfinityMetadataParityRunner(t *testing.T, ctx context.Context, uri string) metadataParityRunner {
	t.Helper()
	eng, err := infinity.NewEngine(ctx, serverconfig.InfinityConfig{
		URI:    uri,
		DBName: "default_db",
	})
	if err != nil {
		t.Fatalf("create Infinity engine: %v", err)
	}
	return setupMetadataParityRunner(t, ctx, "infinity", eng)
}

func setupMetadataParityRunner(t *testing.T, ctx context.Context, name string, eng engine.DocEngine) metadataParityRunner {
	t.Helper()
	tenant := fmt.Sprintf("metadata_parity_%s_%d_%d", name, os.Getpid(), time.Now().UnixNano())
	kbID := tenant + "_kb"

	if err := eng.Ping(ctx); err != nil {
		t.Fatalf("%s ping: %v", name, err)
	}
	_ = eng.DropMetadataStore(context.Background(), tenant)
	if err := eng.CreateMetadataStore(ctx, tenant); err != nil {
		t.Fatalf("%s create metadata store: %v", name, err)
	}
	if _, err := eng.InsertMetadata(ctx, parityMetadataRows(kbID), tenant); err != nil {
		t.Fatalf("%s insert metadata: %v", name, err)
	}
	t.Cleanup(func() {
		_ = eng.DropMetadataStore(context.Background(), tenant)
		_ = eng.Close()
	})

	return metadataParityRunner{
		name:   name,
		engine: eng,
		db:     metadataParityDB(t, tenant, kbID),
		kbID:   kbID,
	}
}

const parityRowlessDocID = "doc-rowless"

func metadataParityDB(t *testing.T, tenantID, kbID string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open parity DB: %v", err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}); err != nil {
		t.Fatalf("migrate parity DB: %v", err)
	}
	status := string(entity.StatusValid)
	if err := db.Create(&entity.Knowledgebase{ID: kbID, TenantID: tenantID, Status: &status}).Error; err != nil {
		t.Fatalf("seed parity KB: %v", err)
	}
	// doc-rowless exists in the document table but has no metadata row.
	for _, id := range []string{"doc-1", "doc-2", "doc-3", parityRowlessDocID} {
		doc := &entity.Document{
			ID:           id,
			KbID:         kbID,
			UserID:       "tester",
			ParserID:     "naive",
			ParserConfig: entity.JSONMap{},
			SourceType:   "local",
			Type:         "doc",
			CreatedBy:    "tester",
			Suffix:       "txt",
		}
		if err := db.Create(doc).Error; err != nil {
			t.Fatalf("seed parity document %s: %v", id, err)
		}
	}
	return db
}

func parityMetadataRows(kbID string) []map[string]interface{} {
	return []map[string]interface{}{
		{
			"id":    "doc-1",
			"kb_id": kbID,
			"meta_fields": map[string]interface{}{
				"author":     "alice",
				"year":       2023,
				"tags":       []string{"Foo", "bar"},
				"scores":     []interface{}{111, 222},
				"codes":      []interface{}{"01", "02"},
				"note":       "alpha",
				"title":      "Annual Report",
				"flag":       true,
				"rating":     4.5,
				"optlist":    []interface{}{},
				"published":  "2024-01-15",
				"updated_at": "2024-01-15T10:00:00",
				"label":      "user_name",
			},
		},
		{
			"id":    "doc-2",
			"kb_id": kbID,
			"meta_fields": map[string]interface{}{
				"author":     "bob",
				"year":       2024,
				"tags":       []string{"bar"},
				"scores":     []interface{}{333},
				"codes":      []interface{}{"1"},
				"note":       "",
				"flag":       false,
				"title":      "Budget 2025",
				"optlist":    []interface{}{"x"},
				"published":  "2024-06-20",
				"updated_at": "2024-06-20T12:30:00",
				"label":      "50%_off",
			},
		},
		{
			"id":    "doc-3",
			"kb_id": kbID,
			"meta_fields": map[string]interface{}{
				"author":     "carol",
				"year":       2025,
				"tags":       []string{"foo"},
				"title":      "Report",
				"rating":     2,
				"updated_at": "2025-03-01T08:00:00",
				"label":      "研究报告",
			},
		},
	}
}

// parityFlattenedMeta mirrors service.GetFlattedMetaByKBs for the fixture:
// blank strings are dropped, arrays become one bucket per element, and all
// row IDs form the universe empty/not-empty are evaluated against.
func parityFlattenedMeta(rows []map[string]interface{}) (common.MetaData, []string) {
	metas := make(common.MetaData)
	universe := make([]string, 0, len(rows))
	for _, row := range rows {
		id, _ := row["id"].(string)
		universe = append(universe, id)
		fields, _ := row["meta_fields"].(map[string]interface{})
		for key, value := range fields {
			bucket := metas[key]
			if bucket == nil {
				bucket = make(common.MetaValueDocs)
				metas[key] = bucket
			}
			switch v := value.(type) {
			case string:
				if v != "" {
					bucket[v] = append(bucket[v], id)
				}
			case int:
				text := fmt.Sprintf("%d", v)
				bucket[text] = append(bucket[text], id)
			case float64:
				text := strconv.FormatFloat(v, 'f', -1, 64)
				bucket[text] = append(bucket[text], id)
			case bool:
				text := strconv.FormatBool(v)
				bucket[text] = append(bucket[text], id)
			case []string:
				for _, item := range v {
					if item != "" {
						bucket[item] = append(bucket[item], id)
					}
				}
			case []interface{}:
				for _, item := range v {
					text := fmt.Sprintf("%v", item)
					if text != "" {
						bucket[text] = append(bucket[text], id)
					}
				}
			}
		}
	}
	return metas, universe
}

func parityMetaConditions(conditions []map[string]interface{}) []common.MetaCondition {
	out := make([]common.MetaCondition, 0, len(conditions))
	for _, c := range conditions {
		key, _ := c["key"].(string)
		op, _ := c["op"].(string)
		fieldType, _ := c["field_type"].(string)
		out = append(out, common.MetaCondition{Key: key, Operator: common.NormalizeOperator(op), Value: c["value"], FieldType: fieldType})
	}
	return out
}

// parityFieldTypes recovers the declared types a case carries inline, the way
// production reads them from the datasets' metadata registry. Normalization
// needs them: it is what turns a declared list's `=` into `in`.
func parityFieldTypes(conditions []map[string]interface{}) map[string]string {
	out := make(map[string]string, len(conditions))
	for _, c := range conditions {
		key, _ := c["key"].(string)
		fieldType, _ := c["field_type"].(string)
		if key != "" && fieldType != "" {
			out[key] = fieldType
		}
	}
	return out
}

// parityConditionFieldTypes is parityFieldTypes for already-normalized conditions.
func parityConditionFieldTypes(conditions []common.MetaCondition) map[string]string {
	out := make(map[string]string, len(conditions))
	for _, c := range conditions {
		if c.Key != "" && c.FieldType != "" {
			out[c.Key] = c.FieldType
		}
	}
	return out
}

// metadataParityCases lists the shapes all three implementations (ES, Infinity,
// the in-memory fallback) must answer identically.
//
// Four `empty`/`not empty` shapes are deliberately absent, because the engines
// legitimately disagree on them and none is reachable through the write path
// (SplitCombinedMetadataValues drops blank list members; scalars pass through):
//
//   - a list holding only blanks, `[""]`: ES `term .keyword:""` matches it, so
//     ES calls it empty; Infinity sees the JSON dump `[""]`, which is neither ""
//     nor "[]", and calls it not empty.
//   - a list mixing blanks and values, `["", "x"]`: ES's keyword term matches any
//     element, so ES calls it empty while Infinity and memory call it not empty.
//   - the literal string "[]": Infinity must treat it as empty because that is
//     also the dump of an empty array; ES stores it as a value and calls it not
//     empty.
//   - JSON null: ES and memory treat it as no value; Infinity's
//     JSON_EXISTS_PATH/JSON_EXTRACT_STRING answer for null is unverified.
func metadataParityCases() []metadataParityCase {
	return []metadataParityCase{
		{name: "equal string", conditions: []map[string]interface{}{{"key": "author", "op": "=", "value": "alice"}}, logic: "and", want: []string{"doc-1"}},
		{name: "equal string ignores case", conditions: []map[string]interface{}{{"key": "author", "op": "=", "value": "ALICE", "field_type": "string"}}, logic: "and", want: []string{"doc-1"}},
		{name: "equal number", conditions: []map[string]interface{}{{"key": "year", "op": "=", "value": 2024, "field_type": "number"}}, logic: "and", want: []string{"doc-2"}},
		{name: "not equal", conditions: []map[string]interface{}{{"key": "author", "op": "≠", "value": "alice", "field_type": "string"}}, logic: "and", want: []string{"doc-2", "doc-3"}},
		{name: "greater than", conditions: []map[string]interface{}{{"key": "year", "op": ">", "value": 2023}}, logic: "and", want: []string{"doc-2", "doc-3"}},
		{name: "less than", conditions: []map[string]interface{}{{"key": "year", "op": "<", "value": 2025}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "greater equal", conditions: []map[string]interface{}{{"key": "year", "op": "≥", "value": 2024}}, logic: "and", want: []string{"doc-2", "doc-3"}},
		{name: "less equal", conditions: []map[string]interface{}{{"key": "year", "op": "≤", "value": 2024}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "in list", conditions: []map[string]interface{}{{"key": "author", "op": "in", "value": []interface{}{"alice", "bob"}}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "in list ignores case", conditions: []map[string]interface{}{{"key": "author", "op": "in", "value": []interface{}{"ALICE", "BOB"}}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "in array ignores case", conditions: []map[string]interface{}{{"key": "tags", "op": "in", "value": []interface{}{"FOO"}, "field_type": "list"}}, logic: "and", want: []string{"doc-1", "doc-3"}},
		{name: "in numeric list", conditions: []map[string]interface{}{{"key": "scores", "op": "in", "value": []interface{}{111}, "field_type": "list"}}, logic: "and", want: []string{"doc-1"}},
		{name: "not in numeric list", conditions: []map[string]interface{}{{"key": "scores", "op": "not in", "value": []interface{}{111}, "field_type": "list"}}, logic: "and", want: []string{"doc-2"}},
		{name: "contains numeric list exact", conditions: []map[string]interface{}{{"key": "scores", "op": "contains", "value": "111", "field_type": "list"}}, logic: "and", want: []string{"doc-1"}},
		{name: "contains numeric list does not substring", conditions: []map[string]interface{}{{"key": "scores", "op": "contains", "value": "11", "field_type": "list"}}, logic: "and", want: []string{}},
		{name: "not contains numeric list", conditions: []map[string]interface{}{{"key": "scores", "op": "not contains", "value": "11", "field_type": "list"}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "not contains numeric list exact element", conditions: []map[string]interface{}{{"key": "scores", "op": "not contains", "value": "111", "field_type": "list"}}, logic: "and", want: []string{"doc-2"}},
		{name: "equal stringified numeric list", conditions: []map[string]interface{}{{"key": "codes", "op": "=", "value": "01", "field_type": "list"}}, logic: "and", want: []string{"doc-1"}},
		{name: "equal stringified numeric list without leading zero", conditions: []map[string]interface{}{{"key": "codes", "op": "=", "value": "1", "field_type": "list"}}, logic: "and", want: []string{"doc-2"}},
		{name: "contains stringified numeric list", conditions: []map[string]interface{}{{"key": "codes", "op": "contains", "value": "01", "field_type": "list"}}, logic: "and", want: []string{"doc-1"}},
		{name: "contains stringified numeric list without leading zero", conditions: []map[string]interface{}{{"key": "codes", "op": "contains", "value": "1", "field_type": "list"}}, logic: "and", want: []string{"doc-2"}},
		{name: "not in stringified numeric list", conditions: []map[string]interface{}{{"key": "codes", "op": "not in", "value": []interface{}{"01"}, "field_type": "list"}}, logic: "and", want: []string{"doc-2"}},
		{name: "not in", conditions: []map[string]interface{}{{"key": "author", "op": "not in", "value": []interface{}{"alice"}, "field_type": "string"}}, logic: "and", want: []string{"doc-2", "doc-3"}},
		{name: "contains substring", conditions: []map[string]interface{}{{"key": "title", "op": "contains", "value": "report"}}, logic: "and", want: []string{"doc-1", "doc-3"}},
		{name: "contains list element substring", conditions: []map[string]interface{}{{"key": "tags", "op": "contains", "value": "oo"}}, logic: "and", want: []string{"doc-1", "doc-3"}},
		{name: "contains exact string list element", conditions: []map[string]interface{}{{"key": "tags", "op": "contains", "value": "bar", "field_type": "list"}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		// A contains needle that is itself a JSON delimiter could only match across
		// two array members through the JSON dump Infinity filters on, so that
		// push-down declines by design and the in-memory filter answers. ES filters
		// on the indexed terms and can answer it, hence the per-engine expectation.
		{name: "contains does not cross array elements", conditions: []map[string]interface{}{{"key": "tags", "op": "contains", "value": ","}}, logic: "and", want: []string{}, declines: []string{"infinity"}},
		{name: "equal does not cross array elements", conditions: []map[string]interface{}{{"key": "tags", "op": "=", "value": ","}}, logic: "and", want: []string{}},
		{name: "not contains substring", conditions: []map[string]interface{}{{"key": "tags", "op": "not contains", "value": "oo", "field_type": "list"}}, logic: "and", want: []string{"doc-2"}},
		{name: "start with", conditions: []map[string]interface{}{{"key": "title", "op": "start with", "value": "annual"}}, logic: "and", want: []string{"doc-1"}},
		{name: "start with ignores case", conditions: []map[string]interface{}{{"key": "title", "op": "start with", "value": "ANNUAL"}}, logic: "and", want: []string{"doc-1"}},
		{name: "end with", conditions: []map[string]interface{}{{"key": "title", "op": "end with", "value": "2025"}}, logic: "and", want: []string{"doc-2"}},
		{name: "empty includes missing key", conditions: []map[string]interface{}{{"key": "note", "op": "empty"}}, logic: "and", want: []string{"doc-2", "doc-3"}},
		{name: "not empty", conditions: []map[string]interface{}{{"key": "note", "op": "not empty"}}, logic: "and", want: []string{"doc-1"}},
		{name: "empty list field matches doc missing the key", conditions: []map[string]interface{}{{"key": "codes", "op": "empty", "field_type": "list"}}, logic: "and", want: []string{"doc-3"}},
		{name: "not empty list field matches docs holding the key", conditions: []map[string]interface{}{{"key": "codes", "op": "not empty", "field_type": "list"}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		// A boolean is a value, not a blank: both engines index it ("false" is
		// neither "" nor absent), and the in-memory flatten buckets it too.
		{name: "boolean false is not empty", conditions: []map[string]interface{}{{"key": "flag", "op": "not empty"}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "boolean absent is empty", conditions: []map[string]interface{}{{"key": "flag", "op": "empty"}}, logic: "and", want: []string{"doc-3"}},
		{name: "and mix", conditions: []map[string]interface{}{{"key": "year", "op": "≥", "value": 2024}, {"key": "title", "op": "contains", "value": "report"}}, logic: "and", want: []string{"doc-3"}},
		{name: "or mix", conditions: []map[string]interface{}{{"key": "year", "op": "<", "value": 2024}, {"key": "title", "op": "end with", "value": "2025"}}, logic: "or", want: []string{"doc-1", "doc-2"}},

		// Time fields: date-only (date-shaped range predicate) and timestamps.
		{name: "equal time date", conditions: []map[string]interface{}{{"key": "published", "op": "=", "value": "2024-06-20", "field_type": "time"}}, logic: "and", want: []string{"doc-2"}, declines: []string{"infinity"}},
		{name: "time range date greater equal", conditions: []map[string]interface{}{{"key": "published", "op": "≥", "value": "2024-06-20", "field_type": "time"}}, logic: "and", want: []string{"doc-2"}},
		{name: "time range date less", conditions: []map[string]interface{}{{"key": "published", "op": "<", "value": "2024-06-20", "field_type": "time"}}, logic: "and", want: []string{"doc-1"}},
		{name: "time empty", conditions: []map[string]interface{}{{"key": "published", "op": "empty", "field_type": "time"}}, logic: "and", want: []string{"doc-3"}},
		{name: "time not empty", conditions: []map[string]interface{}{{"key": "published", "op": "not empty", "field_type": "time"}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "equal time timestamp", conditions: []map[string]interface{}{{"key": "updated_at", "op": "=", "value": "2024-06-20T12:30:00", "field_type": "time"}}, logic: "and", want: []string{"doc-2"}},
		{name: "time range timestamp greater", conditions: []map[string]interface{}{{"key": "updated_at", "op": ">", "value": "2024-06-20T12:30:00", "field_type": "time"}}, logic: "and", want: []string{"doc-3"}},
		// A date covers every timestamp on that day. Infinity compares exact
		// values, so it leaves these to the in-memory filter.
		{name: "equal time date on timestamp", conditions: []map[string]interface{}{{"key": "updated_at", "op": "=", "value": "2024-06-20", "field_type": "time"}}, logic: "and", want: []string{"doc-2"}, declines: []string{"infinity"}},
		{name: "not equal time date on timestamp", conditions: []map[string]interface{}{{"key": "updated_at", "op": "≠", "value": "2024-06-20", "field_type": "time"}}, logic: "and", want: []string{"doc-1", "doc-3"}, declines: []string{"infinity"}},
		{name: "in time date on timestamp", conditions: []map[string]interface{}{{"key": "updated_at", "op": "in", "value": []interface{}{"2024-06-20"}, "field_type": "time"}}, logic: "and", want: []string{"doc-2"}, declines: []string{"infinity"}},
		{name: "not in time date on timestamp", conditions: []map[string]interface{}{{"key": "updated_at", "op": "not in", "value": []interface{}{"2024-06-20"}, "field_type": "time"}}, logic: "and", want: []string{"doc-1", "doc-3"}, declines: []string{"infinity"}},

		// Number field with a missing value on one document.
		{name: "equal number float", conditions: []map[string]interface{}{{"key": "rating", "op": "=", "value": 4.5, "field_type": "number"}}, logic: "and", want: []string{"doc-1"}},
		{name: "number range with missing value", conditions: []map[string]interface{}{{"key": "rating", "op": "≥", "value": 2, "field_type": "number"}}, logic: "and", want: []string{"doc-1", "doc-3"}},
		{name: "empty number", conditions: []map[string]interface{}{{"key": "rating", "op": "empty", "field_type": "number"}}, logic: "and", want: []string{"doc-2"}},
		{name: "not empty number", conditions: []map[string]interface{}{{"key": "rating", "op": "not empty", "field_type": "number"}}, logic: "and", want: []string{"doc-1", "doc-3"}},

		// Booleans participate in membership comparisons (inferred as string).
		{name: "equal boolean false", conditions: []map[string]interface{}{{"key": "flag", "op": "=", "value": false, "field_type": "string"}}, logic: "and", want: []string{"doc-2"}},
		{name: "equal boolean true", conditions: []map[string]interface{}{{"key": "flag", "op": "=", "value": true, "field_type": "string"}}, logic: "and", want: []string{"doc-1"}},
		{name: "in boolean", conditions: []map[string]interface{}{{"key": "flag", "op": "in", "value": []interface{}{true}, "field_type": "string"}}, logic: "and", want: []string{"doc-1"}},

		// A stored empty array is empty; the missing key is empty too.
		{name: "empty array is empty", conditions: []map[string]interface{}{{"key": "optlist", "op": "empty", "field_type": "list"}}, logic: "and", want: []string{"doc-1", "doc-3"}},
		{name: "non empty array is not empty", conditions: []map[string]interface{}{{"key": "optlist", "op": "not empty", "field_type": "list"}}, logic: "and", want: []string{"doc-2"}},

		// Special characters and Unicode in scalar string values.
		{name: "equal string with underscore", conditions: []map[string]interface{}{{"key": "label", "op": "=", "value": "user_name", "field_type": "string"}}, logic: "and", want: []string{"doc-1"}},
		{name: "equal string with percent", conditions: []map[string]interface{}{{"key": "label", "op": "=", "value": "50%_off", "field_type": "string"}}, logic: "and", want: []string{"doc-2"}},
		{name: "in string with special chars", conditions: []map[string]interface{}{{"key": "label", "op": "in", "value": []interface{}{"user_name", "50%_off"}, "field_type": "string"}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "contains underscore", conditions: []map[string]interface{}{{"key": "label", "op": "contains", "value": "_", "field_type": "string"}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "contains percent", conditions: []map[string]interface{}{{"key": "label", "op": "contains", "value": "50%", "field_type": "string"}}, logic: "and", want: []string{"doc-2"}},
		{name: "equal unicode", conditions: []map[string]interface{}{{"key": "label", "op": "=", "value": "研究报告", "field_type": "string"}}, logic: "and", want: []string{"doc-3"}},
		{name: "contains unicode", conditions: []map[string]interface{}{{"key": "label", "op": "contains", "value": "研究", "field_type": "string"}}, logic: "and", want: []string{"doc-3"}},

		// Remaining operator/type pairings and aliases.
		{name: "not equal number", conditions: []map[string]interface{}{{"key": "year", "op": "≠", "value": 2024, "field_type": "number"}}, logic: "and", want: []string{"doc-1", "doc-3"}},
		{name: "not equal list becomes not in", conditions: []map[string]interface{}{{"key": "tags", "op": "≠", "value": "foo", "field_type": "list"}}, logic: "and", want: []string{"doc-2"}},
		{name: "not in string list", conditions: []map[string]interface{}{{"key": "tags", "op": "not in", "value": []interface{}{"foo"}, "field_type": "list"}}, logic: "and", want: []string{"doc-2"}},
		{name: "not contains scalar", conditions: []map[string]interface{}{{"key": "title", "op": "not contains", "value": "report", "field_type": "string"}}, logic: "and", want: []string{"doc-2"}},
		{name: "in csv string", conditions: []map[string]interface{}{{"key": "author", "op": "in", "value": "alice,bob", "field_type": "string"}}, logic: "and", want: []string{"doc-1", "doc-2"}},
		{name: "is alias", conditions: []map[string]interface{}{{"key": "author", "op": "is", "value": "alice", "field_type": "string"}}, logic: "and", want: []string{"doc-1"}},
		{name: "not equal alias", conditions: []map[string]interface{}{{"key": "author", "op": "!=", "value": "alice", "field_type": "string"}}, logic: "and", want: []string{"doc-2", "doc-3"}},
		{name: "greater equal alias", conditions: []map[string]interface{}{{"key": "year", "op": ">=", "value": 2024}}, logic: "and", want: []string{"doc-2", "doc-3"}},
		{name: "contain alias", conditions: []map[string]interface{}{{"key": "title", "op": "contain", "value": "report"}}, logic: "and", want: []string{"doc-1", "doc-3"}},
		{name: "not contain alias", conditions: []map[string]interface{}{{"key": "title", "op": "not contain", "value": "report", "field_type": "string"}}, logic: "and", want: []string{"doc-2"}},
	}
}

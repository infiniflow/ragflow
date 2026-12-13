//go:build integration

package opensearch

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
)

// The Elasticsearch side of this test is
// internal/engine/elasticsearch/metadata_pushdown_integration_test.go; the
// rule lives in the shared planner, so both engines have to show the same
// answers. What is engine-specific is whether the index names the branches
// that matched a hit: without that the push-down declines, so this test is
// what proves OpenSearch reports them too.
//
// Run it with a cluster to talk to:
//
//	OS_TEST=1 OS_HOST=http://127.0.0.1:9200 bash build.sh --test \
//	  ./internal/engine/opensearch/ -tags integration -run Pushdown -v
func TestMetadataPushdownOnDateFieldsIntegration(t *testing.T) {
	requireOSTestCluster(t)
	engine, err := NewEngine(t.Context(), getOSTestConfig())
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	const dateTenant, textTenant, listTenant = "t-pd-date", "t-pd-text", "t-pd-list"
	db := pushdownIntegrationDB(t)
	for _, tenant := range []string{dateTenant, textTenant, listTenant} {
		if err := engine.DropMetadataStore(t.Context(), tenant); err != nil {
			t.Fatalf("DropMetadataStore(%s): %v", tenant, err)
		}
		if err := engine.CreateMetadataStore(t.Context(), tenant); err != nil {
			t.Fatalf("CreateMetadataStore(%s): %v", tenant, err)
		}
		t.Cleanup(func() { _ = engine.DropMetadataStore(context.Background(), tenant) })
	}

	seed := func(tenant, kbID string, rows ...map[string]interface{}) {
		t.Helper()
		docs := make([]map[string]interface{}, 0, len(rows))
		for _, row := range rows {
			docs = append(docs, map[string]interface{}{"id": row["id"], "kb_id": kbID, "meta_fields": row["meta"]})
		}
		if _, err := engine.InsertMetadata(t.Context(), docs, tenant); err != nil {
			t.Fatalf("InsertMetadata(%s): %v", tenant, err)
		}
	}
	seed(dateTenant, "kb-date",
		map[string]interface{}{"id": "doc-day", "meta": map[string]interface{}{"date": "2026-04-23", "author": "Ada"}},
		map[string]interface{}{"id": "doc-midnight", "meta": map[string]interface{}{"date": "2026-04-23T00:00:00", "author": "Ada"}},
		map[string]interface{}{"id": "doc-afternoon", "meta": map[string]interface{}{"date": "2026-04-23T15:00:00", "author": "Ada"}},
		map[string]interface{}{"id": "doc-next-day", "meta": map[string]interface{}{"date": "2026-04-24", "author": "Ada"}},
		map[string]interface{}{"id": "doc-no-date", "meta": map[string]interface{}{"author": "Alice"}},
	)
	seed(textTenant, "kb-text",
		map[string]interface{}{"id": "doc-text-first", "meta": map[string]interface{}{"date": "unknown", "author": "Luo"}},
		map[string]interface{}{"id": "doc-text-day", "meta": map[string]interface{}{"date": "2026-04-23", "author": "Luo"}},
	)
	seed(listTenant, "kb-list",
		map[string]interface{}{"id": "doc-list-day", "meta": map[string]interface{}{"date": []interface{}{"2026-06-01", "2026-04-23"}, "author": "Bruno"}},
		map[string]interface{}{"id": "doc-list-other", "meta": map[string]interface{}{"date": []interface{}{"2026-06-02", "2026-06-03"}, "author": "Bruno"}},
		map[string]interface{}{"id": "doc-list-midnight", "meta": map[string]interface{}{"date": []interface{}{"2026-04-23T00:00:00"}, "author": "Bruno"}},
	)

	pushdown := func(kbIDs []string, conditions []map[string]interface{}, logic string) []string {
		got := engine.FilterDocIdsByMetaPushdown(t.Context(), db, kbIDs, conditions, logic)
		sort.Strings(got)
		return got
	}
	equals := []map[string]interface{}{{"key": "date", "op": "=", "value": "2026-04-23"}}

	t.Run("a day is the day, not the instants inside it", func(t *testing.T) {
		if got := pushdown([]string{"kb-date"}, equals, "and"); !reflect.DeepEqual(got, []string{"doc-day"}) {
			t.Errorf("doc IDs = %v, want [doc-day]", got)
		}
	})

	t.Run("a candidate another branch admitted stays", func(t *testing.T) {
		got := pushdown([]string{"kb-date"}, []map[string]interface{}{
			{"key": "date", "op": "=", "value": "2026-04-24"},
			{"key": "author", "op": "=", "value": "Ada"},
		}, "or")
		if !reflect.DeepEqual(got, []string{"doc-afternoon", "doc-day", "doc-midnight", "doc-next-day"}) {
			t.Errorf("doc IDs = %v, want every document of Ada", got)
		}
	})

	t.Run("a field the tenants type differently declines", func(t *testing.T) {
		if got := pushdown([]string{"kb-date", "kb-text"}, equals, "and"); got != nil {
			t.Errorf("doc IDs = %v, want the fallback", got)
		}
	})

	t.Run("a day inside a list is the day", func(t *testing.T) {
		// Whether an array of ISO days makes the field a date property is the
		// index's own decision, so it is measured on this engine too.
		if got := pushdown([]string{"kb-list"}, equals, "and"); !reflect.DeepEqual(got, []string{"doc-list-day"}) {
			t.Errorf("doc IDs = %v, want [doc-list-day]", got)
		}
	})

	t.Run("a membership names the instant it also selects", func(t *testing.T) {
		got := pushdown([]string{"kb-list"}, []map[string]interface{}{
			{"key": "date", "op": "in", "value": "2026-04-23,2026-04-23T00:00:00"},
		}, "and")
		if !reflect.DeepEqual(got, []string{"doc-list-day", "doc-list-midnight"}) {
			t.Errorf("doc IDs = %v, want the day and the midnight the membership names", got)
		}
	})

	t.Run("an ordinary filter does not depend on the mapping", func(t *testing.T) {
		got := pushdown([]string{"kb-date", "kb-text"}, []map[string]interface{}{
			{"key": "author", "op": "=", "value": "Alice"},
		}, "and")
		if !reflect.DeepEqual(got, []string{"doc-no-date"}) {
			t.Errorf("doc IDs = %v, want [doc-no-date]", got)
		}
	})
}

// pushdownIntegrationDB maps the two knowledge bases to the two tenant indices
// the push-down has to search.
func pushdownIntegrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	for _, kb := range []*entity.Knowledgebase{
		{ID: "kb-date", TenantID: "t-pd-date", Status: &status},
		{ID: "kb-text", TenantID: "t-pd-text", Status: &status},
		{ID: "kb-list", TenantID: "t-pd-list", Status: &status},
	} {
		if err := db.Create(kb).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

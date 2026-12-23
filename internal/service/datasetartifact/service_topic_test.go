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

package datasetartifact

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
)

type wikiTopicGroupEngine struct {
	engine.DocEngine
	request types.ChunkGroupRequest
}

type wikiTopicSearchEngine struct {
	wikiTopicGroupEngine
}

func (e *wikiTopicSearchEngine) Walk(_ context.Context, _ *types.SearchRequest, visit func([]map[string]any) error) error {
	for _, row := range []map[string]any{
		{"topic_kwd": "Visible", "title_kwd": "Hidden keyword", "source_doc_ids": []string{"restricted"}},
		{"topic_kwd": "Visible", "summary_with_weight": "A readable match", "source_doc_ids": []string{"allowed"}},
	} {
		if err := visit([]map[string]any{row}); err != nil {
			return err
		}
	}
	return nil
}

func (e *wikiTopicGroupEngine) GroupChunks(_ context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	e.request = req
	for _, group := range []types.ChunkGroup{
		{Fields: map[string]any{"topic_kwd": "Visible", "source_doc_ids": []string{"allowed"}}, Count: 2500},
		{Fields: map[string]any{"topic_kwd": "Visible", "source_doc_ids": []string{"allowed", "restricted"}}, Count: 40},
		{Fields: map[string]any{"topic_kwd": "Hidden", "source_doc_ids": []string{"restricted"}}, Count: 90},
	} {
		if err := visit(group); err != nil {
			return err
		}
	}
	return nil
}

func TestListWikiTopicGroupsCountsOnlyAllowedSourceSets(t *testing.T) {
	eng := &wikiTopicGroupEngine{}
	svc := &DatasetArtifactService{docEngine: eng}
	items, err := svc.ListWikiTopicsWithSourceAccess(t.Context(), "tenant", "kb", func(sources [][]string) ([]bool, error) {
		if !reflect.DeepEqual(sources, [][]string{{"allowed"}, {"allowed", "restricted"}, {"restricted"}}) {
			t.Fatalf("permission check lost the complete source sets: %#v", sources)
		}
		return []bool{true, false, false}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if eng.request.GroupByMember || !reflect.DeepEqual(eng.request.Fields, []string{"topic_kwd", "source_doc_ids"}) ||
		!reflect.DeepEqual(eng.request.ScalarFields, []string{"topic_kwd"}) {
		t.Fatalf("grouping request = %#v, want topic and complete source list", eng.request)
	}
	if len(items) != 1 || items[0].Topic != "Visible" || items[0].PageCount != 2500 {
		t.Fatalf("visible topic groups = %#v", items)
	}
}

func TestSearchWikiTopicsNeedsReadableMatchAndKeepsFullCount(t *testing.T) {
	svc := NewWithEngine(&wikiTopicSearchEngine{})
	canAccess := func(sources [][]string) ([]bool, error) {
		visible := make([]bool, len(sources))
		for i, source := range sources {
			visible[i] = reflect.DeepEqual(source, []string{"allowed"})
		}
		return visible, nil
	}
	items, err := svc.SearchWikiTopicsWithSourceAccess(t.Context(), "tenant", "kb", "hidden keyword", canAccess)
	if err != nil || len(items) != 0 {
		t.Fatalf("restricted keyword returned %+v, %v", items, err)
	}
	items, err = svc.SearchWikiTopicsWithSourceAccess(t.Context(), "tenant", "kb", "READABLE MATCH", canAccess)
	if err != nil || len(items) != 1 || items[0].Topic != "Visible" || items[0].PageCount != 2500 {
		t.Fatalf("readable keyword returned %+v, %v", items, err)
	}
}

func TestHasWikiWithSourceAccessGroupsBySourceList(t *testing.T) {
	eng := &wikiTopicGroupEngine{}
	svc := NewWithEngine(eng)
	found, err := svc.HasWikiWithSourceAccess(t.Context(), "tenant", "kb", func(sources [][]string) ([]bool, error) {
		return []bool{false, false, true}, nil
	})
	if err != nil || !found {
		t.Fatalf("has wiki = %t, %v", found, err)
	}
	if !reflect.DeepEqual(eng.request.Fields, []string{"source_doc_ids"}) ||
		!reflect.DeepEqual(eng.request.Filter, map[string]any{"type_kwd": []string{CompileKwdWikiPage}, "available_int": 1}) {
		t.Fatalf("wiki existence grouped request = %#v", eng.request)
	}
}

type skillSourceGroupEngine struct {
	engine.DocEngine
	request types.ChunkGroupRequest
	visited int
}

func (e *skillSourceGroupEngine) GroupChunks(_ context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	e.request = req
	for i := range 600 {
		e.visited++
		group := types.ChunkGroup{Fields: map[string]any{"source_doc_ids": []string{"source", strconv.Itoa(i)}}, Count: 1}
		if err := visit(group); err != nil {
			return err
		}
	}
	return nil
}

func TestHasSkillWithSourceAccessStopsAfterReadableGroup(t *testing.T) {
	eng := &skillSourceGroupEngine{}
	svc := NewWithEngine(eng)
	found, err := svc.HasSkillWithSourceAccess(t.Context(), "tenant", "kb", func(sources [][]string) ([]bool, error) {
		visible := make([]bool, len(sources))
		for i, group := range sources {
			visible[i] = reflect.DeepEqual(group, []string{"source", "300"})
		}
		return visible, nil
	})
	if err != nil || !found || eng.visited >= 600 {
		t.Fatalf("has skill = %t, %v, visited %d groups", found, err, eng.visited)
	}
	if eng.request.GroupByMember || !reflect.DeepEqual(eng.request.Fields, []string{"source_doc_ids"}) ||
		!reflect.DeepEqual(eng.request.Filter, map[string]any{"compile_kwd": []string{CompileKwdSkillAll}}) {
		t.Fatalf("skill existence grouped request = %#v", eng.request)
	}
}

func TestAggregateWikiTopicItemsUsesMaterializedPaths(t *testing.T) {
	byTopic := make(map[string]WikiTopicItem)
	for _, group := range []types.ChunkGroup{
		{Fields: map[string]any{"topic_kwd": " 三国演义 / 人物 / 蜀汉人物 "}, Count: 2000},
		{Fields: map[string]any{"topic_kwd": "三国演义/人物/蜀汉人物"}, Count: 1},
		{Fields: map[string]any{"topic_kwd": "三国演义/人物/曹魏人物"}, Count: 1},
		{Fields: map[string]any{"topic_kwd": nil}, Count: 10},
	} {
		addWikiTopicGroup(byTopic, group)
	}
	if len(byTopic) != 2 {
		t.Fatalf("topics = %#v, want 2 complete paths", byTopic)
	}
	shuhan := byTopic["三国演义/人物/蜀汉人物"]
	if shuhan.Title != "蜀汉人物" || shuhan.Slug != shuhan.Topic || shuhan.PageCount != 2001 {
		t.Fatalf("蜀汉人物 item = %#v", shuhan)
	}
	caowei := byTopic["三国演义/人物/曹魏人物"]
	if caowei.Title != "曹魏人物" || caowei.PageCount != 1 {
		t.Fatalf("曹魏人物 item = %#v", caowei)
	}
}

// TestWikiEntitySlugsSkipsBlankSlugs pins the GetWikiGraph guard: an entity row
// without a slug must not reach the relation filter, because the engine renders
// it as filter_fulltext('from_kwd', ”) and Infinity fails the whole query with
// "Trying to match:  on fields: from_kwd failed" (3052).
func TestWikiEntitySlugsSkipsBlankSlugs(t *testing.T) {
	got := wikiEntitySlugs([]map[string]interface{}{
		{"slug_kwd": "topic/出师表"},
		{"slug_kwd": ""},
		{"slug_kwd": nil},
		{}, // phantom row: the engine projected nothing
		{"slug_kwd": "person/诸葛亮"},
	})
	want := []string{"topic/出师表", "person/诸葛亮"}
	if len(got) != len(want) {
		t.Fatalf("wikiEntitySlugs = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("wikiEntitySlugs = %#v, want %#v", got, want)
		}
	}
	if slugs := wikiEntitySlugs(nil); len(slugs) != 0 {
		t.Errorf("wikiEntitySlugs(nil) = %#v, want empty", slugs)
	}
}

func TestAggregateWikiTopicItemsIgnoresPathCase(t *testing.T) {
	items := make(map[string]WikiTopicItem)
	addWikiTopicGroup(items, types.ChunkGroup{Fields: map[string]any{"topic_kwd": "Knowledge/Core"}, Count: 1})
	addWikiTopicGroup(items, types.ChunkGroup{Fields: map[string]any{"topic_kwd": "knowledge / core"}, Count: 1})
	if len(items) != 1 || items["knowledge/core"].PageCount != 2 {
		t.Fatalf("topics = %#v, want one case-insensitive path", items)
	}
}

func TestWikiPageItemMatchesKeyword(t *testing.T) {
	item := WikiPageItem{
		Slug:    "Daisy",
		Title:   "Daisy",
		Topic:   "General",
		Summary: "The field flower the Happy Prince met",
	}
	for _, kw := range []string{"daisy", "DAISY", "field flower"} {
		if !wikiPageItemMatchesKeyword(item, strings.ToLower(kw)) {
			t.Fatalf("keyword %q should match item %#v", kw, item)
		}
	}
	if wikiPageItemMatchesKeyword(item, "swallow") {
		t.Fatalf("keyword %q should not match item %#v", "swallow", item)
	}
	// The topic is navigation metadata, not a searchable page field.
	if wikiPageItemMatchesKeyword(item, "general") {
		t.Fatalf("keyword %q should not match item topic field %#v", "general", item)
	}
}

func TestWikiPageItemsFromChunksStripsPageTypePrefix(t *testing.T) {
	items := wikiPageItemsFromChunks([]map[string]interface{}{
		{
			"slug_kwd":            "entity/Daisy",
			"title_kwd":           "Daisy",
			"page_type_kwd":       "entity",
			"topic_kwd":           " General ",
			"summary_with_weight": "a summary",
		},
	})
	if len(items) != 1 {
		t.Fatalf("items = %#v, want 1", items)
	}
	got := items[0]
	if got.Slug != "Daisy" || got.Title != "Daisy" || got.PageType != "entity" || got.Topic != "General" || got.Summary != "a summary" {
		t.Fatalf("item = %#v, want bare slug and mapped fields", got)
	}
}

// TestSkillSourceDocGroupsKeepsUnavailableRows pins that the group read behind the
// skill permission checks stays unscoped by availability. Every skill read these
// groups guard (GetSkillTree/GetSkillPage/HasSkill) goes through searchCompiled,
// which applies no available_int filter, so narrowing the groups would let a row
// that is still displayed escape the check.
func TestSkillSourceDocGroupsKeepsUnavailableRows(t *testing.T) {
	eng := &wikiTopicGroupEngine{}
	svc := &DatasetArtifactService{docEngine: eng}
	groups, err := svc.SkillSourceDocGroups(t.Context(), "tenant", "kb", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, scoped := eng.request.Filter["available_int"]; scoped {
		t.Fatalf("group filter = %#v; want no available_int scope", eng.request.Filter)
	}
	if !reflect.DeepEqual(eng.request.Filter["compile_kwd"], []string{CompileKwdSkillAll}) {
		t.Fatalf("group filter[compile_kwd] = %v; want [%s]", eng.request.Filter["compile_kwd"], CompileKwdSkillAll)
	}
	if len(groups) != 3 {
		t.Fatalf("groups = %#v; want the three source sets the engine returned", groups)
	}
}

func TestFilterWikiTopicItemsByKeyword(t *testing.T) {
	items := []WikiTopicItem{
		{Topic: "General", Title: "General"},
		{Topic: "People/Writers", Title: "Writers"},
		{Topic: "Places", Title: "Places"},
	}
	// "General" holds the Daisy page; "People/Writers" matches by path; the
	// rest are dropped.
	got := filterWikiTopicItemsByKeyword(items, "writers", map[string]bool{"General": true})
	if len(got) != 2 || got[0].Topic != "General" || got[1].Topic != "People/Writers" {
		t.Fatalf("filtered = %#v, want General and People/Writers", got)
	}
}

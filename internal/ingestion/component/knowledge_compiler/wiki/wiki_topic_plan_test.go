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

package wiki

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func TestTopicPageSlugStableAcrossTitleVariations(t *testing.T) {
	reduced := wikiExtract{Topics: []wikiTopic{{Path: "三国演义/人物/蜀汉人物"}}}
	pages := []wikiPlanPage{
		{Title: "蜀汉人物综述", PageType: "topic", Topic: "三国演义/人物/蜀汉人物", EntityNames: []string{"刘备"}, Priority: 1},
		{Title: "蜀汉人物", PageType: "topic", Topic: "三国演义/人物/蜀汉人物", EntityNames: []string{"关羽"}, Priority: 2},
	}
	got := normalizeWikiPlanPages(pages, reduced)
	if len(got) != 1 {
		t.Fatalf("normalizeWikiPlanPages = %d pages, want 1 merged page for the same topic path", len(got))
	}
	if want := topicPageSlug("三国演义/人物/蜀汉人物", "蜀汉人物综述"); got[0].Slug != want {
		t.Fatalf("topic slug = %q, want stable topic slug %q", got[0].Slug, want)
	}
	if !slices.Contains(got[0].EntityNames, "刘备") || !slices.Contains(got[0].EntityNames, "关羽") {
		t.Fatalf("merged topic page EntityNames = %#v, want both 刘备 and 关羽", got[0].EntityNames)
	}
}

type relationTopicEmbedStub struct{}

func (relationTopicEmbedStub) Encode(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		switch {
		case strings.Contains(text, "Alpha"):
			out[i] = []float32{1, 0, 0}
		case strings.Contains(text, "Beta"):
			out[i] = []float32{0, 1, 0}
		default:
			out[i] = []float32{0, 0, 1}
		}
	}
	return out, nil
}

func (relationTopicEmbedStub) Dimensions() int { return 3 }

func TestTopicCommunitiesUseRelationNeighbors(t *testing.T) {
	p := &wikiPipeline{
		ctx:  context.Background(),
		deps: common.Deps{Embed: relationTopicEmbedStub{}},
		reduced: wikiExtract{
			Entities:  []wikiEntity{{Name: "Alpha"}, {Name: "Beta"}, {Name: "Gamma"}},
			Relations: []wikiRelation{{From: "Alpha", To: "Beta", Type: "uses", SourceChunkIDs: []string{"c1"}}},
		},
	}
	communities := p.buildTopicCandidateCommunities()
	foundAB := false
	for _, community := range communities {
		names := map[string]bool{}
		for _, e := range community.Entities {
			names[e.Name] = true
		}
		if names["Alpha"] && names["Beta"] {
			foundAB = true
		}
	}
	if !foundAB {
		t.Fatalf("relation-linked Alpha/Beta not grouped into a candidate community: %#v", communities)
	}
}

func TestRunTopicPlanPreservesEveryIdentityUnderTinyCap(t *testing.T) {
	serial := func(_ context.Context, jobs []func() error) error {
		for _, j := range jobs {
			if err := j(); err != nil {
				return err
			}
		}
		return nil
	}
	entities := make([]wikiEntity, 0, 6)
	for i := 0; i < 6; i++ {
		entities = append(entities, wikiEntity{Name: fmt.Sprintf("Entity%d", i)})
	}
	p := &wikiPipeline{
		ctx:   context.Background(),
		param: topicModeParam(),
		docID: "doc-1",
		deps: common.Deps{
			BatchSubmitter: serial,
			Embed:          reconcileEmbedStub{},
			Chat:           batchPlanChatStub{},
			ModelMaxOutput: 304,
		},
		reduced: wikiExtract{Entities: entities},
	}
	plan, err := p.runPlan()
	if err != nil {
		t.Fatalf("runPlan: %v", err)
	}
	covered := map[string]bool{}
	for _, page := range plan.Pages {
		for _, name := range page.EntityNames {
			covered[normKey(name)] = true
		}
	}
	for _, entity := range entities {
		if !covered[normKey(entity.Name)] {
			t.Fatalf("identity %q missing from planned pages %#v", entity.Name, plan.Pages)
		}
	}
}

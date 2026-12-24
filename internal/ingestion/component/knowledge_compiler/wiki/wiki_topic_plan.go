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
	"fmt"
	"sort"
	"strings"

	appcommon "ragflow/internal/common"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"

	"go.uber.org/zap"
)

const (
	wikiTopicCandidateThreshold = 0.72
	wikiTopicCommunityMaxItems  = 12
	wikiTopicNeighborMax        = 32
	wikiTopicSourceChunkMax     = 128
)

type topicCommunityItem struct {
	name    string
	entity  *wikiEntity
	concept *wikiConcept
	vector  []float32
}

// buildTopicCandidateCommunities uses embedding as a candidate-windowing
// signal only. The final page membership is still decided by the LLM planner.
func (p *wikiPipeline) buildTopicCandidateCommunities() []wikiExtract {
	items := make([]topicCommunityItem, 0, len(p.reduced.Entities)+len(p.reduced.Concepts))
	for i := range p.reduced.Entities {
		entity := p.reduced.Entities[i]
		if name := strings.TrimSpace(entity.Name); name != "" {
			items = append(items, topicCommunityItem{name: name, entity: &entity})
		}
	}
	for i := range p.reduced.Concepts {
		concept := p.reduced.Concepts[i]
		if name := strings.TrimSpace(concept.Term); name != "" {
			items = append(items, topicCommunityItem{name: name, concept: &concept})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return normKey(items[i].name) < normKey(items[j].name) })
	if len(items) < 2 || p.deps.Embed == nil {
		return []wikiExtract{p.reduced}
	}
	topics := wikiTopicPaths(p.reduced.Topics)
	texts := make([]string, 0, len(items)+len(topics))
	for i := range items {
		texts = append(texts, items[i].name)
	}
	for i, topic := range topics {
		text := topic
		if i < len(p.reduced.Topics) {
			if description := strings.TrimSpace(p.reduced.Topics[i].Description); description != "" {
				text += "\n" + description
			}
		}
		texts = append(texts, text)
	}
	vectors, err := p.deps.Embed.Encode(p.ctx, texts)
	if err != nil || len(vectors) != len(texts) {
		return []wikiExtract{p.reduced}
	}
	for i := range items {
		items[i].vector = vectors[i]
	}
	// Explicit relation edges widen the embedding candidate window: entities
	// connected by a relation are allowed to share a community even when their
	// name embeddings are not close. The LLM planner still decides page
	// membership, so this only supplies better candidate communities.
	relationNeighbors := map[string]map[string]struct{}{}
	addNeighbor := func(a, b string) {
		ka, kb := normKey(a), normKey(b)
		if ka == "" || kb == "" || ka == kb {
			return
		}
		if relationNeighbors[ka] == nil {
			relationNeighbors[ka] = map[string]struct{}{}
		}
		relationNeighbors[ka][kb] = struct{}{}
	}
	for _, relation := range p.reduced.Relations {
		addNeighbor(relation.From, relation.To)
		addNeighbor(relation.To, relation.From)
	}
	communities := make([][]topicCommunityItem, 0)
	for _, item := range items {
		placed := -1
		best := -1.0
		itemKey := normKey(item.name)
		for i, community := range communities {
			if len(community) >= wikiTopicCommunityMaxItems {
				continue
			}
			for _, member := range community {
				score := cosine32(item.vector, member.vector)
				related := false
				if neighbors := relationNeighbors[itemKey]; neighbors != nil {
					_, related = neighbors[normKey(member.name)]
				}
				effective := score
				if related {
					effective += 1.0
				}
				if (score >= wikiTopicCandidateThreshold || related) && effective > best {
					best = effective
					placed = i
				}
			}
		}
		if placed < 0 {
			communities = append(communities, []topicCommunityItem{item})
		} else {
			communities[placed] = append(communities[placed], item)
		}
	}
	topicCommunityIndexes := p.assignTopicCommunities(communities, topics, vectors[len(items):])
	residual := wikiExtract{}
	assignedClaims := make([]bool, len(p.reduced.Claims))
	assignedRelations := make([]bool, len(p.reduced.Relations))
	out := make([]wikiExtract, 0, len(communities))
	for i, community := range communities {
		nameSet := make(map[string]struct{}, len(community))
		extract := wikiExtract{}
		for _, item := range community {
			nameSet[normKey(item.name)] = struct{}{}
			if item.entity != nil {
				extract.Entities = append(extract.Entities, *item.entity)
			}
			if item.concept != nil {
				extract.Concepts = append(extract.Concepts, *item.concept)
			}
		}
		for claimIndex, claim := range p.reduced.Claims {
			if _, ok := nameSet[normKey(claim.Subject)]; ok {
				extract.Claims = append(extract.Claims, claim)
				assignedClaims[claimIndex] = true
			} else if i == len(communities)-1 && !assignedClaims[claimIndex] {
				residual.Claims = append(residual.Claims, claim)
			}
		}
		for relationIndex, relation := range p.reduced.Relations {
			if assignedRelations[relationIndex] {
				continue
			}
			_, fromOK := nameSet[normKey(relation.From)]
			_, toOK := nameSet[normKey(relation.To)]
			if fromOK || toOK {
				extract.Relations = append(extract.Relations, relation)
				assignedRelations[relationIndex] = true
			} else if i == len(communities)-1 {
				residual.Relations = append(residual.Relations, relation)
			}
		}
		for topicIndex, topic := range p.reduced.Topics {
			if topicIndex < len(topicCommunityIndexes) && topicCommunityIndexes[topicIndex] == i {
				extract.Topics = append(extract.Topics, topic)
			} else if i == len(communities)-1 && (topicIndex >= len(topicCommunityIndexes) || topicCommunityIndexes[topicIndex] < 0) {
				residual.Topics = append(residual.Topics, topic)
			}
		}
		extract.Topics = normalizeWikiTopics(extract.Topics)
		out = append(out, extract)
	}
	if len(residual.Claims) > 0 || len(residual.Relations) > 0 || len(residual.Topics) > 0 {
		residual.Topics = normalizeWikiTopics(residual.Topics)
		out = append(out, residual)
	}
	return out
}

// assignTopicCommunities attaches every MAP topic path to the most relevant
// entity/concept community. Embedding is used only for candidate placement;
// the planner still decides the final page-to-topic assignment.
func (p *wikiPipeline) assignTopicCommunities(communities [][]topicCommunityItem, topics []string, vectors [][]float32) []int {
	assignments := make([]int, len(p.reduced.Topics))
	for i := range assignments {
		assignments[i] = -1
	}
	if len(assignments) == 0 || len(communities) == 0 {
		return assignments
	}

	if len(topics) != len(p.reduced.Topics) {
		return assignments
	}
	if len(vectors) == len(topics) {
		for topicIndex, vector := range vectors {
			bestCommunity := -1
			bestScore := -1.0
			for communityIndex, community := range communities {
				for _, member := range community {
					score := cosine32(vector, member.vector)
					if score > bestScore {
						bestScore = score
						bestCommunity = communityIndex
					}
				}
			}
			assignments[topicIndex] = bestCommunity
		}
		return assignments
	}

	// Missing topic vectors must not block compilation. Retain an exact
	// leaf/name fallback and leave unmatched paths for the residual planner batch.
	for topicIndex, topic := range topics {
		leaf := normKey(kccommon.WikiTopicLeaf(topic))
		for communityIndex, community := range communities {
			for _, member := range community {
				if leaf != "" && leaf == normKey(member.name) {
					assignments[topicIndex] = communityIndex
					break
				}
			}
			if assignments[topicIndex] >= 0 {
				break
			}
		}
	}
	return assignments
}

func (p *wikiPipeline) runTopicPlan() (wikiPlan, error) {
	communities := p.buildTopicCandidateCommunities()
	if len(communities) == 0 {
		return wikiPlan{}, nil
	}
	totalIdentities := 0
	for _, community := range communities {
		totalIdentities += wikiExtractIdentityCount(community)
	}
	p.planBudget = deriveWikiPlanBudget(p.deps.ModelMaxOutput, totalIdentities)
	communities = foldPlanBatchesToCap(communities, p.planBudget.Cap())
	quotas := allocatePlanQuotas(communities, p.planBudget.Cap())
	plans := make([]wikiPlan, len(communities))
	var planDone func()
	jobs := make([]func() error, 0, len(communities))
	for i, community := range communities {
		i, community := i, community
		quota := quotas[i]
		jobs = append(jobs, func() error {
			if err := p.ctx.Err(); err != nil {
				return err
			}
			plan, err := p.runPlanBatch(community, i+1, len(communities), quota)
			if err != nil {
				return err
			}
			group := fmt.Sprintf("community-%d", i+1)
			for pageIndex := range plan.Pages {
				plan.Pages[pageIndex].PlanGroup = group
			}
			plans[i] = plan
			planDone()
			return nil
		})
	}
	planDone = p.deps.Progress.Sub(2, 6).WithPhase("job:plan").Counter(p.ctx, len(jobs))
	if err := p.runBatches(jobs); err != nil {
		return wikiPlan{}, err
	}
	merged := p.mergePlanCandidates(plans, p.reduced)
	var backfilled int
	merged.Pages, backfilled = ensureWikiPlanCoversIdentities(merged.Pages, p.reduced)
	merged.Pages = normalizeWikiPlanPages(merged.Pages, p.reduced)
	var folded int
	merged.Pages, folded = foldPlanPagesByCap(merged.Pages, p.planBudget.Max, p.reduced)
	p.planCapacityExcluded += folded
	merged.Pages = normalizeWikiPlanPageLinks(merged.Pages)
	reconciled, err := p.reconcilePlan(merged)
	if err != nil {
		return wikiPlan{}, err
	}
	reconciled.Pages = normalizeWikiPlanPageLinks(reconciled.Pages)
	appcommon.Info("wiki: topic candidate communities planned",
		zap.String("dataset_id", p.datasetID), zap.String("doc_id", p.runKey()),
		zap.Int("communities", len(communities)), zap.Int("plan_pages", len(reconciled.Pages)),
		zap.Int("backfilled_identities", backfilled), zap.Int("folded_pages", folded))
	return reconciled, nil
}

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
	"strings"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

const wikiMapSystem = `You are a knowledge extraction engine. Extract structured knowledge from the provided document sections. Return ONLY valid JSON matching the schema exactly. Never include text outside the JSON object. Keep the source language of the document.`

const wikiPlanSystem = `You are a knowledge compilation planner. Given structured knowledge, produce a wiki page plan. Return ONLY valid JSON.`

const wikiMapUserTemplate = `## Document context
Document id: {doc_id}
Batch contains {chunk_count} packed chunk(s). Each chunk is introduced by a
"[CHUNK_ID <id>]" line. The chunk_id values to choose from are:
{chunk_id_list}

## Packed chunks
{packed_chunks}

---

Extract all knowledge from every chunk and return a single JSON object with this
exact schema:

{
  "entities": [
    {
      "name": "string",
      "type": "string",
      "aliases": ["string"],
      "source_chunk_id": "string"
    }
  ],
  "concepts": [
    {
      "term": "string",
      "definition_excerpt": "string",
      "source_chunk_id": "string"
    }
  ],
  "claims": [
    {
      "statement": "string",
      "subject": "string",
      "confidence": "explicit",
      "source_chunk_id": "string"
    }
  ],
  "relations": [
    {
      "from": "string",
      "to": "string",
      "type": "string",
      "source_chunk_id": "string"
    }
  ],
  "topics": [
    {
      "path": "root/subtopic/leaf",
      "description": "string",
      "source_chunk_id": "string"
    }
  ]
}

## Customization
The following rules and schema customizations override the defaults above and
must be honoured when extracting from this knowledge base:

- Entity types (override default): {entity_type_rules}
- Relation types (override default): {relation_type_rules}
- Concept term guidance: {concept_term}
- Concept definition guidance: {concept_definition_excerpt}
- Claim statement guidance: {claim_statement}
- Claim subject guidance: {claim_subject}
{custom_rules}

Rules:
- source_chunk_id MUST be one of the chunk_id values listed above.
- Do not invent opaque identifiers, hashes, or prompt scaffolding as names.
- Extract entities and concepts from human-readable text only.
- Claims should be liberal: every factual sentence about an entity or concept is a claim.
- Relations should be explicit links only.
- Each topic.path must be a normalized navigation-path string. Use "/" as the
  hierarchy separator, keep each path to at most 3 segments, and do not use "/"
  inside a segment.
- Reuse the same complete path for repeated topics instead of emitting
  alternate spellings or isolated leaf labels.
- Every topic must cite a supporting chunk with source_chunk_id.
- Return empty arrays [] for categories with no findings.
- Return ONLY the JSON object, no markdown fences, no commentary.`

const wikiPlanBatchUserTemplate = `## Knowledge base context
Document id: {doc_id}
Batch: {batch_index}/{batch_total}

## Reduced input
{
  "entities": {entities},
  "concepts": {concepts},
  "claims": {claims},
  "relations": {relations},
  "topics": {topics}
}

Return a JSON compilation plan with one or more page entries:
{
  "pages": [
    {
      "title": "string",
      "page_type": "entity | concept | topic",
      "topic": "root/subtopic/leaf",
      "entity_names": ["string"]
    }
  ]
}

Rules:
- Return at most {max_pages} page entries for this batch.
- Entity/concept identity is one-to-one with pages: every extracted entity and
  concept must be represented by exactly one canonical page and may appear in
  only that page's entity_names. Never split one identity across multiple
  pages, page types, thematic sections, aliases, language transliterations, or
  alternate slug spellings. Put all supported sections for that identity on
  its single canonical page.
- A page may represent several closely related low-signal entities/concepts,
  but list every represented identity in entity_names and do not repeat any of
  them on another page. Merge minor or weakly-supported facts into such a page
  instead of emitting tiny standalone pages.
- Page identity and topic assignment are the only planning decisions. Slugs,
  actions, priorities, related-page links, summaries, and sections are filled
  by the compiler or the later writing stage.
- {planning_mode_rules}
- Use page_type=entity for entity pages, page_type=concept for concept pages, and page_type=topic for cross-cutting themes.
- topic must be selected from the complete paths in the reduced input topics.
  A topic may contain up to 3 hierarchical segments, and the selected path
  must be reused exactly for every page assigned to it. Do not create a new
  topic during PLAN. If no reduced topic fits, use exactly "General".
- Do not use an entity or concept title as its topic. The page title identifies
  the page; topic is selected from the MAP topic candidates. Never use the
  page title itself, or a path created only by appending the page title, as its
  topic.
- A topic path segment must not contain "/"; "/" is reserved for hierarchy.
- entity_names must name the entities and concepts that justify the page.
- Keep the page in the source language.
- Return ONLY the JSON object.`

const wikiPlanReconcileSystem = `You are a wiki page reconciliation engine. Compare a planned wiki page with existing wiki pages and decide whether the planned page should UPDATE one of them or CREATE a new page. Return only valid JSON.`

const wikiPlanReconcileUserTemplate = `## Planned page
{planned_page}

## Candidate existing pages
{candidates}

Return JSON:
{
  "action": "UPDATE | CREATE",
  "slug": "string",
  "topic": "string",
  "entity_names": ["string"],
  "reason": "string"
}

Rules:
- Choose UPDATE only when the planned page and candidate refer to the same underlying entity, concept, or topic.
- Prefer CREATE when the overlap is weak, ambiguous, or just generally related.
- If action is UPDATE, slug must be exactly one candidate slug.
- If action is UPDATE, entity_names must contain the complete membership set
  for the target page. Remove members that no longer belong and include newly
  routed members. If membership is unchanged, repeat the candidate members.
- topic must be the complete materialized topic path. If action is UPDATE, copy
  the selected candidate's topic exactly. If action is CREATE, preserve the
  planned page's topic path.
- Return only JSON.`

const wikiRefineWriterExample = `Each page must be a proper encyclopedic article, not a flat bullet list:
1. Opening paragraph that defines the page subject.
2. H2 sections with prose before any bullets.
3. Bold key terms on first use.
4. Link related pages with [[slug]] or [[slug|display text]].
5. End with a short "See also" section when relevant.`

const wikiRefineWriterSystemTemplate = `You are an enterprise knowledge compilation writer. Your job is to write a single, high-quality wiki page by reading the SOURCE TEXT and using the evidence checklist as guidance for what to cover.

Write in the same language as the source text. Do not translate content.

# Page structure
{template_example}

# Wikilinks
- Use [[slug]] or [[slug|display text]] to cross-link.
- Only link to slugs from the available-pages list.

Return only markdown.`

const wikiRefineWriterUserTemplate = `## Task
Generate the complete page as a replacement. Page identity action: {action}.

## Page specification
- Slug: {slug}
- Title: {title}
- Type: {page_type}

## Available pages (ONLY use these slugs for [[wikilinks]])
{all_plan_slugs}

## Related KB pages (cross-link only those that are also in the available pages list above)
{related_kb_pages}

{previous_draft_section}

## Source document text
{source_context}

## Evidence checklist ({evidence_count} items)
{evidence_blocks}

## Instructions
Write the complete wiki page in markdown based on the source text and evidence above. If a previous draft is provided, use it only to retain information from earlier source batches in this run. Replace the previously stored page content; do not append to it.
Cross-link to other pages using [[slug]] or [[slug|display text]] and only use slugs from the available pages list.
Return only the markdown content.`

func formatWikiChunkBatch(docID string, batch []common.Chunk) (string, []string) {
	var b strings.Builder
	ids := make([]string, 0, len(batch))
	for i, c := range batch {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			id = fmt.Sprintf("chunk-%d", i+1)
		}
		ids = append(ids, id)
		text := common.FirstNonEmpty(c.Text, c.Content)
		if strings.TrimSpace(text) == "" {
			continue
		}
		b.WriteString("[CHUNK_ID ")
		b.WriteString(id)
		b.WriteString("]\n")
		b.WriteString(text)
		b.WriteString("\n\n")
	}
	_ = docID
	return b.String(), ids
}

func buildWikiMapPrompt(docID string, batch []common.Chunk, parserConfig any, language string) (string, []string) {
	body, ids := formatWikiChunkBatch(docID, batch)
	entityTypeRules := "person|org|product|regulation|location|system|equipment|other"
	relationTypeRules := "include|ordered|owns|part_of|caused_by|regulates|uses|located_in|other"
	conceptTerm := "named term or topic"
	conceptDef := "short definition excerpt from the source text"
	claimStatement := "factual statement"
	claimSubject := "entity or concept that the claim is about"
	customRules := ""

	if cfg, ok := parserConfig.(map[string]any); ok {
		if rules := wikiTemplateCustomRules(cfg, language); rules != "" {
			customRules = rules
		}
		if ent := wikiTemplateFields(cfg, "entity"); len(ent) > 0 {
			if s := wikiTypeGuidance(ent, language); s != "" {
				entityTypeRules = s
			}
		}
		if rel := wikiTemplateFields(cfg, "relation"); len(rel) > 0 {
			if s := wikiTypeGuidance(rel, language); s != "" {
				relationTypeRules = s
			}
		}
		if conceptFields := wikiTemplateFields(cfg, "concept"); len(conceptFields) > 0 {
			if s := wikiJoinFields(conceptFields, "term", "|"); s != "" {
				conceptTerm = s
			}
			if s := wikiColonJoin(conceptFields, "term", "definition_excerpt"); s != "" {
				conceptDef = s
			}
		}
		if claimFields := wikiTemplateFields(cfg, "claim"); len(claimFields) > 0 {
			if s := wikiJoinFields(claimFields, "statement", "\n"); s != "" {
				claimStatement = s
			}
			if s := wikiJoinFields(claimFields, "subject", "\n"); s != "" {
				claimSubject = s
			}
		}
	}

	user := renderWikiTemplate(wikiMapUserTemplate, map[string]string{
		"doc_id":                     docID,
		"chunk_count":                fmt.Sprintf("%d", len(batch)),
		"chunk_id_list":              strings.Join(prefixWithDash(ids), "\n"),
		"packed_chunks":              body,
		"entity_type_rules":          entityTypeRules,
		"relation_type_rules":        relationTypeRules,
		"concept_term":               conceptTerm,
		"concept_definition_excerpt": conceptDef,
		"claim_statement":            claimStatement,
		"claim_subject":              claimSubject,
		"custom_rules":               customRules,
	})
	return user, ids
}

func buildWikiRefineWriterSystem(example string) string {
	body := strings.TrimSpace(example)
	if body == "" {
		body = wikiRefineWriterExample
	}
	return renderWikiTemplate(wikiRefineWriterSystemTemplate, map[string]string{
		"template_example": body,
	})
}

// wikiBlueprintExample returns the page-structure guidance of a template's
// Custom blueprint (instruction, then example), or "" when the blueprint is not
// enabled or empty. Only an enabled blueprint (use_blueprint=true) counts: the
// built-in wiki template also carries instruction/example text that must not
// replace the default REFINE page structure.
func wikiBlueprintExample(parserConfig map[string]any, language string) string {
	if enabled, _ := common.Get(parserConfig, "use_blueprint").(bool); !enabled {
		return ""
	}
	instruction := strings.TrimSpace(common.Localize(common.Get(parserConfig, "instruction"), language))
	example := strings.TrimSpace(common.Localize(common.Get(parserConfig, "example"), language))
	switch {
	case instruction != "" && example != "":
		return instruction + "\n\n## Example\n" + example
	case instruction != "":
		return instruction
	default:
		return example
	}
}

// wikiSeeAlsoEnabled reports whether the deterministic "See also" section is
// appended to refined pages. It defaults to true; only an explicit
// see_also=false turns it off.
func wikiSeeAlsoEnabled(parserConfig map[string]any) bool {
	enabled, ok := common.Get(parserConfig, "see_also").(bool)
	return !ok || enabled
}

func wikiTemplateCustomRules(parserConfig map[string]any, language string) string {
	if rules := common.Localize(common.Get(parserConfig, "global_rules"), language); strings.TrimSpace(rules) != "" {
		return strings.TrimSpace(rules)
	}
	guideline := common.GetMap(parserConfig, "guideline")
	if len(guideline) == 0 {
		return ""
	}
	var sections []string
	if rules := common.Localize(common.Get(guideline, "rules_for_entities"), language); strings.TrimSpace(rules) != "" {
		sections = append(sections, "## Entity extraction rules (from knowledge base config):\n"+rules)
	}
	if rules := common.Localize(common.Get(guideline, "rules_for_relations"), language); strings.TrimSpace(rules) != "" {
		sections = append(sections, "## Relation extraction rules (from knowledge base config):\n"+rules)
	}
	if len(sections) == 0 {
		return ""
	}
	return "\n" + strings.Join(sections, "\n\n") + "\n"
}

func wikiTemplateFields(parserConfig map[string]any, section string) []any {
	cfg := common.GetMap(parserConfig, section)
	if len(cfg) == 0 {
		switch strings.ToLower(section) {
		case "entity":
			cfg = configSectionFrom(parserConfig, "entity", "EntitySpecification", "entity_specification", "entitySpecification")
		case "relation":
			cfg = configSectionFrom(parserConfig, "relation", "RelationSpecification", "relation_specification", "relationSpecification")
		case "concept":
			cfg = configSectionFrom(parserConfig, "concept", "ConceptSpecification", "concept_specification", "conceptSpecification")
		case "claim":
			cfg = configSectionFrom(parserConfig, "claim", "ClaimSpecification", "claim_specification", "claimSpecification")
		}
	}
	if len(cfg) == 0 {
		return nil
	}
	if fields, ok := cfg["fields"].([]any); ok {
		return fields
	}
	if fields, ok := cfg["fields"].([]map[string]any); ok {
		out := make([]any, 0, len(fields))
		for _, f := range fields {
			out = append(out, f)
		}
		return out
	}
	return nil
}

func configSectionFrom(parserConfig map[string]any, keys ...string) map[string]any {
	if parserConfig == nil {
		return nil
	}
	for _, k := range keys {
		if v := common.Get(parserConfig, k); v != nil {
			if m := common.GetMap(parserConfig, k); m != nil {
				return m
			}
		}
	}
	return nil
}

func normalizeWikiGuidanceLanguage(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "chinese", "zh":
		return "zh"
	case "english", "en":
		return "en"
	default:
		return language
	}
}

func wikiTypeGuidance(fields []any, language string) string {
	language = normalizeWikiGuidanceLanguage(language)
	var lines []string
	for _, raw := range fields {
		field, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typeName := strings.TrimSpace(firstString(field["type"]))
		if typeName == "" {
			continue
		}
		line := typeName
		if description := strings.TrimSpace(common.Localize(field["description"], language)); description != "" {
			line += ": " + description
		}
		if rule := strings.TrimSpace(common.Localize(field["rule"], language)); rule != "" {
			line += "\n" + rule
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func wikiJoinFields(fields []any, key, separator string) string {
	var vals []string
	for _, raw := range fields {
		field, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if s := strings.TrimSpace(firstString(field[key])); s != "" {
			vals = append(vals, s)
		}
	}
	return strings.Join(vals, separator)
}

func wikiColonJoin(fields []any, leftKey, rightKey string) string {
	var vals []string
	for _, raw := range fields {
		field, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		left := strings.TrimSpace(firstString(field[leftKey]))
		right := strings.TrimSpace(firstString(field[rightKey]))
		if left != "" || right != "" {
			vals = append(vals, left+":"+right)
		}
	}
	return strings.Join(vals, "\n")
}

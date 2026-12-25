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

package structure

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// Prompt construction for the structure (graph) variant, mirroring
// `_struct_infer_type`, `_struct_render_fields`
// `_struct_render_type_fields` and `_struct_hypergraph_prompts`. All three
// compile kinds (list / set / hypergraph) share the same two-stage
// node → edge prompts and the {"items": [...]} response contract; they differ
// only in the Auto-type label and (for set) the uniqueness rule.

// Type identifies the structure compile kind.
type Type string

const (
	TypeList       Type = "list"
	TypeSet        Type = "set"
	TypeHypergraph Type = "hypergraph"
)

// typeAliases mirrors _STRUCT_TYPE_ALIASES: "graph",
// "knowledge_graph" and "ontology" all mean the hypergraph compile. The
// template kind stays distinct on the row (compilation_template_kind_kwd), so
// an ontology template compiles exactly like a graph template while the
// artifacts view can still route it to the ontology renderer.
var typeAliases = map[string]Type{
	"graph":           TypeHypergraph,
	"knowledge_graph": TypeHypergraph,
	"ontology":        TypeHypergraph,
}

// normalizeKind mirrors _struct_normalize_kind.
func normalizeKind(raw any) string {
	s, ok := raw.(string)
	if !ok {
		return ""
	}
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "-", "_")
}

// InferType mirrors _struct_infer_type: explicit compile_type restricted to
// the known compile kinds; then kind returned VERBATIM (aliases resolved) —
// stamps template kinds ("page_index", "memory_facts") as the autotype
// then the legacy output.entities+output.relations shape; default "list".
func InferType(parserConfig map[string]any) Type {
	if t, ok := resolveTypeAlias(normalizeKind(common.Get(parserConfig, "compile_type"))); ok {
		return t
	}
	kind := normalizeKind(common.Get(parserConfig, "kind"))
	if t, ok := typeAliases[kind]; ok {
		return t
	}
	if kind != "" {
		return Type(kind)
	}
	output := common.GetMap(parserConfig, "output")
	if common.Get(output, "entities") != nil && common.Get(output, "relations") != nil {
		return TypeHypergraph
	}
	if configSection(parserConfig, "entity", "EntitySpecification", "entity_specification", "entitySpecification") != nil &&
		configSection(parserConfig, "relation", "RelationSpecification", "relation_specification", "relationSpecification") != nil {
		return TypeHypergraph
	}
	return TypeList
}

func resolveTypeAlias(normalized string) (Type, bool) {
	if t, ok := typeAliases[normalized]; ok {
		return t, true
	}
	switch Type(normalized) {
	case TypeList, TypeSet, TypeHypergraph:
		return Type(normalized), true
	}
	return "", false
}

// renderFields mirrors _struct_render_fields (legacy output.entities /
// output.relations field shape). Returns (bulleted descriptions, JSON skeleton).
func renderFields(fields []any, lang string) (string, string) {
	var lines []string
	var skel []string
	for _, raw := range fields {
		f, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name, _ := f["name"].(string)
		ftype, _ := f["type"].(string)
		if ftype == "" {
			ftype = "str"
		}
		desc := common.Localize(f["description"], lang)
		reqLabel := "required"
		if req, ok := f["required"].(bool); ok && !req {
			reqLabel = "optional"
		}
		lines = append(lines, fmt.Sprintf("- %s (%s, %s): %s", name, ftype, reqLabel, desc))
		var placeholder string
		switch ftype {
		case "list":
			placeholder = "[<string>, ...]"
		case "int":
			placeholder = "<int>"
		case "float":
			placeholder = "<float>"
		case "bool":
			placeholder = "<true|false>"
		default:
			placeholder = "<string>"
		}
		skel = append(skel, fmt.Sprintf("%q: %s", name, placeholder))
	}
	return strings.Join(lines, "\n"), "{ " + strings.Join(skel, ", ") + " }"
}

// renderTypeFields mirrors _struct_render_type_fields (new compilation-template
// shape: allowed item `type` values with descriptions/rules).
//
// extraFields declares additional output keys a template may ask for
// (claim/evidence compilation adds "evidence"). The Response Format below is
// what actually fixes the model's output shape — a key described only inside a
// type's "rule" text but absent from the skeleton is silently dropped by the
// model — so these keys must be rendered into the skeleton here.
//
// A field may also declare its own `output` keys. They belong to that type:
// the bullet lists them under it, and the skeleton still carries the union of
// the enabled types (one item is one type, so only its own keys are filled).
// That is what lets one template describe several extraction shapes — a fact
// with a validity window and a procedure with steps — without splitting the
// template in two.
//
// attrIndex is optional and only used for the entity stage: it carries the
// datatype attributes each entity owns (inheritance included), so the prompt can
// tell the model both which attributes to fill and under which key. It is
// variadic so the relation stage — and the existing tests — can omit it.
func renderTypeFields(fields []any, lang, kind string, extraFields []any, attrIndex ...map[string][]ontologyAttributeSpec) (string, string) {
	var attrsByEntity map[string][]ontologyAttributeSpec
	if len(attrIndex) > 0 {
		attrsByEntity = attrIndex[0]
	}
	var lines []string
	var typeValues []string
	var typedOutputs []any
	for _, raw := range fields {
		f, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ := strings.TrimSpace(firstStringOf(f["type"]))
		if typ == "" {
			continue
		}
		typeValues = append(typeValues, typ)
		lines = append(lines, "- type: "+typ)
		if desc := common.Localize(f["description"], lang); desc != "" {
			lines = append(lines, "  description: "+desc)
		}
		// The declared alternatives for this term. They are stated so the model
		// recognises a document's own wording as this entity or property instead
		// of proposing a new one; the projection maps an alias back to the
		// declaration, so answering with one costs no accuracy.
		if aliases := splitValueList(f["aliases"]); len(aliases) > 0 {
			lines = append(lines, "  aliases: "+strings.Join(aliases, ", "))
		}
		// `kind`, `datatype`, `parent`, `aliases` and `enum` carry the standard
		// model as structure rather than prose: `kind` splits an object property
		// (two individuals) from a datatype property (a literal), `datatype`
		// names the literal's type, `parent` is rdfs:subClassOf, `aliases` lists
		// the other names this term is known by, and `enum` is a closed value set.
		//
		// `required` is deliberately NOT rendered. It is an acceptance rule — a
		// value the document did not state is missing, not owed — and telling the
		// model an attribute is mandatory is exactly how invented values are
		// produced. It is checked on the stored rows instead.
		if k := strings.TrimSpace(firstStringOf(f["kind"])); k != "" {
			lines = append(lines, "  kind: "+k)
		}
		if dt := strings.TrimSpace(firstStringOf(f["datatype"])); dt != "" {
			lines = append(lines, "  datatype: "+dt)
		}
		if enum := splitValueList(f["enum"]); len(enum) > 0 {
			lines = append(lines, "  enum: "+strings.Join(enum, " | "))
		}
		if parent := strings.TrimSpace(firstStringOf(f["parent"])); parent != "" {
			lines = append(lines, "  parent: "+parent)
		}
		// domain / range carry the ontology's typing as structure rather than
		// prose: for a relation field they name the entity the property runs from
		// and to. They are rendered on their own lines so the model reads the
		// constraint directly instead of having it restated inside `rule`, and so
		// the same declarations can be read back to draw the entity-level model
		// graph without parsing rule text.
		if dom := strings.TrimSpace(firstStringOf(f["domain"])); dom != "" {
			lines = append(lines, "  domain: "+dom)
		}
		if rng := strings.TrimSpace(firstStringOf(f["range"])); rng != "" {
			lines = append(lines, "  range: "+rng)
		}
		if rule := common.Localize(f["rule"], lang); rule != "" {
			lines = append(lines, "  rule: "+rule)
		}
		// The entity's own + inherited datatype attributes. This list is what
		// makes the model emit them at all, and what the projection uses to
		// decide which values reach the row's `attr` json column (ontology.md
		// §4.6) — so it must not be left implicit in `rule` prose.
		if kind == "entity" && len(attrsByEntity) > 0 {
			if attrs := attrsByEntity[typ]; len(attrs) > 0 {
				parts := make([]string, 0, len(attrs))
				for _, a := range attrs {
					entry := a.name
					if a.datatype != "" {
						entry += " (" + a.datatype + ")"
					}
					parts = append(parts, entry)
				}
				lines = append(lines, "  attributes: "+strings.Join(parts, ", "))
			}
		}
		if outs := fieldOutputFields(f); len(outs) > 0 {
			lines = append(lines, "  output:")
			for _, rawOut := range outs {
				lines = append(lines, "    "+describeOutputField(rawOut, lang))
			}
			typedOutputs = append(typedOutputs, outs...)
		}
	}
	if len(typeValues) == 0 {
		typeValues = append(typeValues, "other")
		lines = append(lines, "- type: other")
	}
	oneOf := strings.Join(typeValues, "|")

	// Extra output keys the template declared. Rendered into the skeleton so the
	// model actually emits them, and described so it knows their shape.
	var extraSkel []string
	extraFields = append(append([]any(nil), extraFields...), typedOutputs...)
	for _, raw := range extraFields {
		ef, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name, _ := ef["name"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		desc := common.Localize(common.Get(ef, "description"), lang)
		optional := "required"
		if req, exists := ef["required"].(bool); exists && !req {
			optional = "optional, omit when not applicable"
		}
		ftype, _ := ef["type"].(string)
		if ftype == "" {
			ftype = "str"
		}
		header := fmt.Sprintf("- %s (%s, %s)", name, ftype, optional)
		if desc != "" {
			lines = append(lines, header+": "+desc)
		} else {
			lines = append(lines, header)
		}

		if shape := common.Localize(common.Get(ef, "shape"), lang); shape != "" {
			extraSkel = append(extraSkel, fmt.Sprintf("%q: %s", name, shape))
			continue
		}
		placeholder := "<string>"
		switch ftype {
		case "list":
			placeholder = "[...]"
		case "int":
			placeholder = "<int>"
		case "float":
			placeholder = "<float>"
		case "bool":
			placeholder = "<true|false>"
		}
		extraSkel = append(extraSkel, fmt.Sprintf("%q: %s", name, placeholder))
	}
	var extraSuffix string
	if len(extraSkel) > 0 {
		extraSuffix = ", " + strings.Join(extraSkel, ", ")
	}

	var skeleton string
	if kind == "relation" {
		skeleton = `{ "type": "<one of: ` + oneOf + `>", "source": "<known entity name>", "target": "<known entity name>", "description": "<evidence or relation description>", "source_chunk_ids": ["<source chunk id>", ...]` + extraSuffix + ` }`
	} else {
		skeleton = `{ "type": "<one of: ` + oneOf + `>", "name": "<exact extracted item text>", "description": "<evidence, definition, or detail from the source>", "source_chunk_ids": ["<source chunk id>", ...]` + extraSuffix + ` }`
	}
	return strings.Join(lines, "\n"), skeleton
}

// configSection returns the first non-empty map found under any of the candidate keys,
// supporting both canonical snake_case ("entity", "relation") and UI/documentation
// specification names ("EntitySpecification", "RelationSpecification", etc.).
func configSection(parserConfig map[string]any, keys ...string) map[string]any {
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

// memoryPromptOption reads an instruction injected by the caller of a memory
// extraction (see memory_compile.withMemoryPromptOverrides). Empty means the
// caller saved no customization.
func memoryPromptOption(parserConfig map[string]any, key string) string {
	options := common.GetMap(parserConfig, "options")
	if options == nil {
		return ""
	}
	value, _ := options[key].(string)
	return strings.TrimSpace(value)
}

// MemoryUserInstruction returns the caller-supplied user prompt for a memory
// extraction, or "" when none was saved. The compiler appends it to the user
// message so a per-memory instruction reaches the model instead of being stored
// and ignored.
func MemoryUserInstruction(parserConfig map[string]any) string {
	return memoryPromptOption(parserConfig, "memory_user_prompt")
}

// HypergraphPrompts mirrors _struct_hypergraph_prompts: it renders the node
// (entity) and edge (relation) system prompts from the parser_config template.
// The returned edge prompt still contains the "{known_nodes}" placeholder,
// filled per batch from the stage-1 entities (see fillKnownNodes). An empty
// edge prompt means the config declares no relations and stage 2 is skipped.
func HypergraphPrompts(parserConfig map[string]any, lang string) (nodePrompt, edgePrompt string) {
	autotype := InferType(parserConfig)
	guideline := common.GetMap(parserConfig, "guideline")
	output := common.GetMap(parserConfig, "output")
	options := common.GetMap(parserConfig, "options")

	target := common.Localize(common.Get(guideline, "target"), lang)
	rulesE := common.Localize(common.Get(guideline, "rules_for_entities"), lang)
	rulesR := common.Localize(common.Get(guideline, "rules_for_relations"), lang)
	rulesT := common.Localize(common.Get(guideline, "rules_for_time"), lang)
	globalRules := common.Localize(common.Get(parserConfig, "global_rules"), lang)

	observationTime, _ := common.Get(options, "observation_time").(string)
	hasObservationTime := strings.TrimSpace(observationTime) != ""
	if !hasObservationTime {
		observationTime = time.Now().Format("2006-01-02")
	}
	if strings.Contains(rulesT, "{observation_time}") {
		rulesT = strings.ReplaceAll(rulesT, "{observation_time}", observationTime)
	}

	entitiesCfg := configSection(parserConfig, "entity", "EntitySpecification", "entity_specification", "entitySpecification", "entities")
	relationsCfg := configSection(parserConfig, "relation", "RelationSpecification", "relation_specification", "relationSpecification", "relations")
	usesTemplateShape := entitiesCfg != nil || relationsCfg != nil
	if !usesTemplateShape {
		entitiesCfg = common.GetMap(output, "entities")
		relationsCfg = common.GetMap(output, "relations")
	}
	entDesc := common.Localize(common.Get(entitiesCfg, "description"), lang)
	relDesc := common.Localize(common.Get(relationsCfg, "description"), lang)
	entFields := configFields(entitiesCfg)
	relFields := configFields(relationsCfg)

	var entFieldsText, entSkel, relFieldsText, relSkel string
	if usesTemplateShape {
		// The action contract reaches the prompt only through a template that
		// declares the action entity: the six fields are system-fixed, so a model
		// without actions must not be told about them (it would invent actions).
		entityOutputFields := withActionContractFields(configOutputFields(entitiesCfg), entFields)
		entFieldsText, entSkel = renderTypeFields(entFields, lang, "entity", entityOutputFields, ontologyAttributeSpecs(parserConfig))
		relFieldsText, relSkel = renderTypeFields(relFields, lang, "relation", configOutputFields(relationsCfg))
	} else {
		entFieldsText, entSkel = renderFields(entFields, lang)
		relFieldsText, relSkel = renderFields(relFields, lang)
	}

	var nodeParts []string
	if target != "" {
		nodeParts = append(nodeParts, "# Role and Task:\n"+target)
	}
	if globalRules != "" {
		nodeParts = append(nodeParts, "## Global Rules:\n"+globalRules)
	}
	// A prompt saved on the memory rides as its own section below the template's
	// rules. The template keeps owning the JSON contract: replacing the prompt
	// wholesale would let a saved edit drop the response schema.
	if custom := memoryPromptOption(parserConfig, "memory_system_prompt"); custom != "" {
		nodeParts = append(nodeParts, "## Caller Instructions for This Memory:\n"+custom)
	}
	if rulesE != "" {
		nodeParts = append(nodeParts, "## Entity Extraction Rules:\n"+rulesE)
	}
	// Memory facts supply an observation time for the node stage, which may
	// be the only extraction call in the template.
	if hasObservationTime && rulesT != "" {
		nodeParts = append(nodeParts, "## Time Rules:\n"+rulesT)
	}
	if entDesc != "" {
		nodeParts = append(nodeParts, "## Entity Description:\n"+entDesc)
	}
	nodeParts = append(nodeParts, "## Entity Fields:\n"+entFieldsText)
	unique := ""
	if autotype == TypeSet {
		unique = "Items must be unique. "
	}
	nodeParts = append(nodeParts,
		"## Response Format:\n"+
			"Reply with a single JSON object of the form: "+
			fmt.Sprintf(`{"items": [%s, ...]}.`, entSkel)+"\n"+
			fmt.Sprintf(`Auto-type: %q. `, string(autotype))+unique+"Return JSON only, no commentary.")
	nodePrompt = strings.Join(nodeParts, "\n\n")

	if len(relationsCfg) == 0 {
		return nodePrompt, ""
	}

	var edgeParts []string
	if target != "" {
		edgeParts = append(edgeParts, "# Role and Task:\n"+target)
	}
	if globalRules != "" {
		edgeParts = append(edgeParts, "## Global Rules:\n"+globalRules)
	}
	if rulesR != "" {
		edgeParts = append(edgeParts, "## Relation Extraction Rules:\n"+rulesR)
	}
	if rulesT != "" {
		edgeParts = append(edgeParts, "## Time Rules:\n"+rulesT)
	}
	if relDesc != "" {
		edgeParts = append(edgeParts, "## Relation Description:\n"+relDesc)
	}
	edgeParts = append(edgeParts, "## Relation Fields:\n"+relFieldsText)
	edgeParts = append(edgeParts, "## Known Entities:\n{known_nodes}")
	edgeParts = append(edgeParts,
		"## Response Format:\n"+
			"Reply with a single JSON object of the form: "+
			fmt.Sprintf(`{"items": [%s, ...]}.`, relSkel)+"\n"+
			"Only create relations between entities listed in 'Known Entities'. "+
			"Return JSON only, no commentary.")
	edgePrompt = strings.Join(edgeParts, "\n\n")
	return nodePrompt, edgePrompt
}

// fillKnownNodes renders the stage-2 edge prompt by substituting the
// {known_nodes} placeholder with the bulleted known-entity list ("(none)"
// when stage 1 found nothing), mirroring _struct_extract_hypergraph.
func fillKnownNodes(edgePromptTemplate string, knownKeys []string) string {
	knownStr := "(none)"
	if len(knownKeys) > 0 {
		knownStr = "- " + strings.Join(knownKeys, "\n- ")
	}
	return strings.ReplaceAll(edgePromptTemplate, "{known_nodes}", knownStr)
}

// UserPrompt wraps one batch's packed chunk text exactly as
// _struct_extract_hypergraph's node-stage user prompt does.
func UserPrompt(packedText string) string {
	return "## Source Text:\n" +
		"Each source chunk is enclosed by [CHUNK_ID: ...] and [END_CHUNK]. " +
		"For every entity and relation, return source_chunk_ids containing only " +
		"the IDs of chunks that support that item.\n" +
		packedText + "\n\n## Output (JSON only):"
}

// EdgeUserPrompt wraps one batch's packed chunk text for the relation stage,
// mirroring _struct_extract_relations' edge_user_prompt. The wording differs
// from the node stage: this call emits relations only, so asking for "every
// entity and relation" would be wrong.
func EdgeUserPrompt(packedText string) string {
	return "## Source Text:\n" +
		"Each source chunk is enclosed by [CHUNK_ID: ...] and [END_CHUNK]. " +
		"For every relation, return source_chunk_ids containing only the IDs of chunks that support that relation.\n" +
		packedText + "\n\n## Output (JSON only):"
}

// PackBatch renders one batch's chunks as [CHUNK_ID: id]...[END_CHUNK]
// segments (mirrors _struct_process_batch) and returns the batch chunk ids in
// order. Chunks without text are skipped, matching isinstance check
func PackBatch(batch []common.Chunk) (string, []string) {
	segments := make([]string, 0, len(batch))
	ids := make([]string, 0, len(batch))
	for i, c := range batch {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			id = fmt.Sprintf("chunk-%d", i+1)
		}
		text := common.FirstNonEmpty(c.Text, c.Content)
		if strings.TrimSpace(text) == "" {
			continue
		}
		ids = append(ids, id)
		segments = append(segments, "[CHUNK_ID: "+id+"]\n"+text+"\n[END_CHUNK]")
	}
	return strings.Join(segments, "\n\n"), ids
}

// EntityIDField mirrors _struct_entity_id_field.
func EntityIDField(parserConfig map[string]any) string {
	if configSection(parserConfig, "entity", "EntitySpecification", "entity_specification", "entitySpecification") != nil {
		return "name"
	}
	identifiers := common.GetMap(parserConfig, "identifiers")
	if entityID, ok := common.Get(identifiers, "entity_id").(string); ok {
		if s := strings.TrimSpace(entityID); s != "" && !strings.Contains(s, "{") {
			return s
		}
	}
	output := common.GetMap(parserConfig, "output")
	entitiesCfg := common.GetMap(output, "entities")
	for _, raw := range configFields(entitiesCfg) {
		if f, ok := raw.(map[string]any); ok {
			if req, isBool := f["required"].(bool); !isBool || req {
				if name, _ := f["name"].(string); name != "" {
					return name
				}
			}
		}
	}
	return "name"
}

// RelationMemberFields mirrors _struct_relation_member_fields: it returns the
// payload keys carrying a relation's endpoints, or ("","") when the schema
// declares none.
func RelationMemberFields(parserConfig map[string]any) (string, string) {
	identifiers := common.GetMap(parserConfig, "identifiers")
	if members := common.GetMap(identifiers, "relation_members"); members != nil {
		src, _ := members["source"].(string)
		if src == "" {
			src, _ = members["src"].(string)
		}
		tgt, _ := members["target"].(string)
		if tgt == "" {
			tgt, _ = members["tgt"].(string)
		}
		if src != "" || tgt != "" {
			return src, tgt
		}
	}
	if configSection(parserConfig, "relation", "RelationSpecification", "relation_specification", "relationSpecification") != nil {
		return "source", "target"
	}
	output := common.GetMap(parserConfig, "output")
	relationsCfg := common.GetMap(output, "relations")
	names := map[string]bool{}
	for _, raw := range configFields(relationsCfg) {
		if f, ok := raw.(map[string]any); ok {
			if name, _ := f["name"].(string); name != "" {
				names[name] = true
			}
		}
	}
	var srcField, tgtField string
	for _, k := range []string{"source", "from", "from_entity", "src", "source_entity", "head", "subject"} {
		if names[k] {
			srcField = k
			break
		}
	}
	for _, k := range []string{"target", "to", "to_entity", "tgt", "target_entity", "tail", "object"} {
		if names[k] {
			tgtField = k
			break
		}
	}
	if srcField != "" && tgtField != "" {
		return srcField, tgtField
	}
	return "", ""
}

// configFields extracts cfg["fields"] as a []any (nil when absent).
func configFields(cfg map[string]any) []any {
	if cfg == nil {
		return nil
	}
	switch v := cfg["fields"].(type) {
	case []any:
		return v
	case []map[string]any:
		out := make([]any, 0, len(v))
		for _, f := range v {
			out = append(out, f)
		}
		return out
	}
	return nil
}

// configOutputFields extracts cfg["output_fields"] as a []any (nil when
// absent). These declare extra keys the model should emit beyond the fixed
// shape — claim/evidence compilation uses it for "evidence". See
// renderTypeFields for why they must reach the skeleton.
func configOutputFields(cfg map[string]any) []any {
	if cfg == nil {
		return nil
	}
	switch v := cfg["output_fields"].(type) {
	case []any:
		return v
	case []map[string]any:
		out := make([]any, 0, len(v))
		for _, f := range v {
			out = append(out, f)
		}
		return out
	}
	return nil
}

func firstStringOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// fieldOutputFields extracts one field type's own output keys (field["output"]).
// A template declares them here when different types need different keys.
func fieldOutputFields(field map[string]any) []any {
	if field == nil {
		return nil
	}
	switch v := field["output"].(type) {
	case []any:
		return v
	case []map[string]any:
		out := make([]any, 0, len(v))
		for _, f := range v {
			out = append(out, f)
		}
		return out
	}
	return nil
}

// describeOutputField renders one declared output key as a bullet, the same
// wording the section-level output_fields use.
func describeOutputField(raw any, lang string) string {
	ef, ok := raw.(map[string]any)
	if !ok {
		return ""
	}
	name := strings.TrimSpace(firstStringOf(ef["name"]))
	if name == "" {
		return ""
	}
	ftype, _ := ef["type"].(string)
	if ftype == "" {
		ftype = "str"
	}
	optional := "required"
	if req, exists := ef["required"].(bool); exists && !req {
		optional = "optional, omit when not applicable"
	}
	header := fmt.Sprintf("- %s (%s, %s)", name, ftype, optional)
	if desc := common.Localize(common.Get(ef, "description"), lang); desc != "" {
		return header + ": " + desc
	}
	return header
}

// entitySectionKeys / relationSectionKeys mirror the alias list configSection
// accepts, so a narrowing request finds the section whichever spelling the
// template uses.
var (
	entitySectionKeys = []string{
		"entity", "EntitySpecification", "entity_specification", "entitySpecification", "entities",
	}
	relationSectionKeys = []string{
		"relation", "RelationSpecification", "relation_specification", "relationSpecification", "relations",
	}
)

// FilterConfigFields returns a copy of a template config with the entity and
// relation field types narrowed to the given lists. nil leaves that section
// untouched; a non-nil empty list removes it. Requesting a type the template
// does not declare — or narrowing a section the template does not have — is an
// error: compiling an empty section is exactly what this narrowing exists to
// prevent. Callers use it to run one template with a subset of its extraction
// shapes, which is how a builtin compiler names the fields it compiles.
func FilterConfigFields(cfg map[string]any, entityTypes, relationTypes []string) (map[string]any, error) {
	if entityTypes == nil && relationTypes == nil {
		return cfg, nil
	}
	if cfg == nil {
		return nil, fmt.Errorf("structure: template config is empty, cannot narrow fields to %v / relations to %v", entityTypes, relationTypes)
	}
	out := make(map[string]any, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	for _, section := range []struct {
		label string
		keys  []string
		allow []string
	}{
		{"entity", entitySectionKeys, entityTypes},
		{"relation", relationSectionKeys, relationTypes},
	} {
		if section.allow == nil {
			continue
		}
		key, current := findConfigSection(out, section.keys)
		if current == nil {
			if len(section.allow) == 0 {
				continue // removing an absent section is a no-op
			}
			return nil, fmt.Errorf("structure: template declares no %s section, cannot narrow it to %v", section.label, section.allow)
		}
		allowed := make(map[string]struct{}, len(section.allow))
		for _, typ := range section.allow {
			allowed[strings.ToLower(strings.TrimSpace(typ))] = struct{}{}
		}
		kept := make([]any, 0, len(allowed))
		declared := make(map[string]struct{})
		for _, raw := range configFields(current) {
			f, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ := strings.ToLower(strings.TrimSpace(firstStringOf(f["type"])))
			declared[typ] = struct{}{}
			if _, ok := allowed[typ]; ok {
				kept = append(kept, f)
			}
		}
		var missing []string
		for typ := range allowed {
			if _, ok := declared[typ]; !ok {
				missing = append(missing, typ)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("structure: template %s section declares no field type(s) %v (declared: %v)", section.label, slices.Sorted(slices.Values(missing)), slices.Sorted(maps.Keys(declared)))
		}
		if len(kept) == 0 {
			// An empty section must disappear: a present-but-empty relation
			// section would still render an edge prompt with no field types.
			delete(out, key)
			continue
		}
		sectionCopy := make(map[string]any, len(current))
		for k, v := range current {
			sectionCopy[k] = v
		}
		sectionCopy["fields"] = kept
		out[key] = sectionCopy
	}
	return out, nil
}

// findConfigSection returns the key and value of the first section alias
// present in cfg.
func findConfigSection(cfg map[string]any, keys []string) (string, map[string]any) {
	for _, key := range keys {
		if section, ok := cfg[key].(map[string]any); ok && section != nil {
			return key, section
		}
	}
	return "", nil
}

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

package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/permission"
	"ragflow/internal/utility"

	"gopkg.in/yaml.v3"
)

// fillConfigDefaultLLM lazily fills the current member's default chat model id
// when the config has no explicit llm_id (read-side only; the DB row is left
// untouched).
func fillConfigDefaultLLM(ctx context.Context, config entity.JSONMap, tenantID string) entity.JSONMap {
	if len(config) == 0 || tenantID == "" {
		return config
	}
	if _, ok := config["llm_id"]; ok {
		return config
	}
	info, err := NewModelFactory().DefaultModelRefPreservingGroup(permission.WithTenantID(ctx, tenantID), entity.ModelTypeChat)
	if err != nil {
		return config
	}
	modelID := info
	if modelID == "" {
		return config
	}
	out := make(entity.JSONMap, len(config)+1)
	for k, v := range config {
		out[k] = v
	}
	out["llm_id"] = modelID
	return out
}

// capitalizeTitle capitalizes the first letter of a lowercase section name for
// error messages (replaces deprecated strings.Title).
func capitalizeTitle(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// TemplateListItem is the read-side representation of a compilation template,
// mirroring Python CompilationTemplateService._to_saved_dict.
type TemplateListItem struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Kind        string         `json:"kind"`
	Config      entity.JSONMap `json:"config"`
	CreateTime  *int64         `json:"create_time,omitempty"`
	UpdateTime  *int64         `json:"update_time,omitempty"`
}

// BuiltinTemplate is the palette representation of a built-in template,
// mirroring Python CompilationTemplateService._to_builtin_dict.
type BuiltinTemplate struct {
	ID          string         `json:"id"`
	Kind        string         `json:"kind"`
	DisplayName string         `json:"display_name"`
	Description string         `json:"description"`
	Config      entity.JSONMap `json:"config"`
}

// WikiPreset is a wiki page-structure preset loaded from YAML, mirroring
// Python load_wiki_presets_from_files.
type WikiPreset struct {
	ID          string `json:"id"`
	Topic       string `json:"topic"`
	Instruction string `json:"instruction"`
	Example     string `json:"example"`
}

// CompilationTemplateService implements the read-side compilation template
// operations (read-only YAML palette + wiki presets) used by the REST APIs.
type CompilationTemplateService struct {
	tenantDAO *dao.TenantDAO
}

// NewCompilationTemplateService creates a CompilationTemplateService.
func NewCompilationTemplateService() *CompilationTemplateService {
	return &CompilationTemplateService{
		tenantDAO: dao.NewTenantDAO(),
	}
}

// ListBuiltins returns the read-only template palette loaded from the YAML
// definitions. Built-in templates are never persisted in the database.
func (s *CompilationTemplateService) ListBuiltins(ctx context.Context) ([]*BuiltinTemplate, error) {
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return nil, err
	}
	templates, err := loadBuiltinTemplates()
	if err != nil {
		return nil, err
	}
	for _, template := range templates {
		template.Config = fillConfigDefaultLLM(ctx, template.Config, tenantID)
	}
	return s.sortBuiltins(templates), nil
}

// LoadWikiPresets loads the wiki page-structure presets from the
func (s *CompilationTemplateService) LoadWikiPresets() ([]*WikiPreset, error) {
	dir, err := resolveKnowledgeCompileTemplateDir(knowledgeCompileTemplateDirCandidates())
	if err != nil {
		return []*WikiPreset{}, nil
	}
	wikiDir := filepath.Join(dir, "wiki")
	entries, err := os.ReadDir(wikiDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []*WikiPreset{}, nil
		}
		return nil, err
	}
	var presets []*WikiPreset
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") && !strings.HasSuffix(entry.Name(), ".yml") {
			continue
		}
		path := filepath.Join(wikiDir, entry.Name())
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			continue
		}
		var doc map[string]interface{}
		if yerr := yaml.Unmarshal(data, &doc); yerr != nil || doc == nil {
			continue
		}
		presets = append(presets, &WikiPreset{
			ID:          strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())),
			Topic:       strings.TrimSpace(yamlStr(doc["topic"])),
			Instruction: yamlStr(doc["instruction"]),
			Example:     yamlStr(doc["example"]),
		})
	}
	return presets, nil
}

// ontologyDatatypeKinds are the datatype ranges an ontology template may
// declare for a datatype property. The declared range decides which JSON value
// the projection writes into the entity row's `attr` column, so an unknown one
// has to be rejected at save time rather than silently mis-stored later.
var ontologyDatatypeKinds = map[string]bool{
	"string": true, "list": true,
	"int": true, "integer": true,
	"float": true, "number": true,
	"bool": true, "boolean": true,
	"date": true,
}

const (
	// maxOntologyEnumValues bounds a declared closed value set. An enum is
	// rendered into every extraction prompt, so an unbounded one is a prompt-size
	// bug wearing a declaration's clothes.
	maxOntologyEnumValues = 64
	// maxOntologyTermLength bounds one alias or enum value, for the same reason.
	maxOntologyTermLength = 64
)

// validateOntologyTemplate checks the cross-references a standard ontology
// template carries: rdfs:subClassOf (entity `parent`), and a property's
// `domain` / `range` / `datatype`. Every one of them is a reference from one
// field to another, so none can be checked inside the per-field loop.
//
// A dangling reference is not a cosmetic problem: the projection flips edges
// whose endpoints do not match the declaration, so a typo in `range` silently
// kills every edge of that property (see common.md §8).
func ValidateOntologyTemplate(configMap map[string]interface{}) error {
	fieldsOf := func(section string) []map[string]interface{} {
		sec, _ := configMap[section].(map[string]interface{})
		raw, _ := sec["fields"].([]interface{})
		out := make([]map[string]interface{}, 0, len(raw))
		for _, f := range raw {
			if fm, ok := f.(map[string]interface{}); ok {
				out = append(out, fm)
			}
		}
		return out
	}

	entities := map[string]bool{}
	parentOf := map[string][]string{}
	terms := make([]declaredTerm, 0, 8)
	for _, f := range fieldsOf("entity") {
		name := strings.TrimSpace(yamlStr(f["type"]))
		if name == "" {
			continue
		}
		entities[name] = true
		if err := validateEntityContractDeclaration(name, f["contract"]); err != nil {
			return err
		}
		terms = append(terms, declaredTerm{
			kind:    "entity",
			name:    name,
			aliases: splitTemplateValues(f["aliases"]),
		})
		if parents := utility.SplitTypeList(yamlStr(f["parent"])); len(parents) > 0 {
			parentOf[name] = parents
		}
	}
	if len(entities) == 0 {
		return errors.New("ontology template must declare at least one entity")
	}

	// A entity may declare several superclasses (`|`-separated), so both checks
	// below walk the whole parent set rather than one chain.
	for child, parents := range parentOf {
		for _, p := range parents {
			if !entities[p] {
				return fmt.Errorf("entity %q declares unknown parent %q", child, p)
			}
		}
	}
	// A cyclic parent chain would make the inherited-attribute walk used by the
	// ontology queries (entity -> all its attributes) never terminate.
	for child := range parentOf {
		seen := map[string]bool{}
		queue := append([]string{}, parentOf[child]...)
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if cur == "" || seen[cur] {
				continue
			}
			if cur == child {
				return fmt.Errorf("entity %q has a cyclic parent chain", child)
			}
			seen[cur] = true
			queue = append(queue, parentOf[cur]...)
		}
	}

	for _, f := range fieldsOf("relation") {
		name := strings.TrimSpace(yamlStr(f["type"]))
		if name == "" {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(yamlStr(f["kind"])))
		domain := strings.TrimSpace(yamlStr(f["domain"]))
		rangeRaw := strings.TrimSpace(yamlStr(f["range"]))
		datatype := strings.ToLower(strings.TrimSpace(yamlStr(f["datatype"])))
		enumValues := splitTemplateValues(f["enum"])
		required, _ := templateBool(f["required"])
		terms = append(terms, declaredTerm{
			kind:    "property",
			name:    name,
			aliases: splitTemplateValues(f["aliases"]),
		})

		if kind == "" {
			// Infer from the declaration: a range naming a declared entity is an
			// object property, anything else a datatype property.
			kind = "datatype"
			for _, r := range utility.SplitTypeList(rangeRaw) {
				if entities[r] {
					kind = "object"
					break
				}
			}
		}

		switch kind {
		case "object":
			if len(utility.SplitTypeList(domain)) == 0 {
				return fmt.Errorf("object property %q declares no domain", name)
			}
			if len(utility.SplitTypeList(rangeRaw)) == 0 {
				return fmt.Errorf("object property %q declares no range", name)
			}
			for _, d := range utility.SplitTypeList(domain) {
				if !entities[d] {
					return fmt.Errorf("property %q declares unknown domain entity %q", name, d)
				}
			}
			for _, r := range utility.SplitTypeList(rangeRaw) {
				if !entities[r] {
					return fmt.Errorf("property %q declares unknown range entity %q", name, r)
				}
			}
			// A closed value set and a mandatory value are both datatype-property
			// ideas. On an object property they would be silently ignored, which is
			// worse than refusing them: "required" there could only mean a minimum
			// cardinality, and that judgment needs a review queue this build does
			// not have yet.
			if len(enumValues) > 0 {
				return fmt.Errorf("object property %q declares an enum, which only applies to datatype properties", name)
			}
			if required {
				return fmt.Errorf("object property %q declares required, which only applies to datatype properties", name)
			}
		case "datatype":
			if len(utility.SplitTypeList(domain)) == 0 {
				return fmt.Errorf("datatype property %q declares no domain", name)
			}
			for _, d := range utility.SplitTypeList(domain) {
				if !entities[d] {
					return fmt.Errorf("property %q declares unknown domain entity %q", name, d)
				}
			}
			if datatype != "" && !ontologyDatatypeKinds[datatype] {
				return fmt.Errorf("property %q declares unsupported datatype %q", name, datatype)
			}
			if len(enumValues) > maxOntologyEnumValues {
				return fmt.Errorf("property %q declares %d enum values, at most %d are allowed", name, len(enumValues), maxOntologyEnumValues)
			}
			for _, v := range enumValues {
				if utf8.RuneCountInString(v) > maxOntologyTermLength {
					return fmt.Errorf("property %q declares an enum value longer than %d characters", name, maxOntologyTermLength)
				}
			}
		default:
			return fmt.Errorf("property %q has invalid kind %q (want object or datatype)", name, kind)
		}
	}
	return validateDeclaredAliases(terms)
}

// validateEntityContractDeclaration checks the contract narrowing an action entity
// declares.
//
// The declaration is what narrows the contract output skeleton (see the
// knowledge compiler's action_contract.go): a name it does not recognise is
// dropped there, so a typo saved silently would ask the model for fewer fields
// than the author intended — and a field the model was never asked for reads
// downstream exactly like a field the document did not state. Only the action
// entity may declare one, because the contract is read off that entity alone.
func validateEntityContractDeclaration(entityName string, raw interface{}) error {
	declared := splitTemplateValues(raw)
	if !strings.EqualFold(entityName, common.ActionEntityType) {
		if len(declared) > 0 {
			return fmt.Errorf("entity %q declares contract fields, which only the %q entity may declare",
				entityName, common.ActionEntityType)
		}
		return nil
	}
	allowed := map[string]bool{}
	for _, name := range common.ActionContractFields() {
		allowed[name] = true
	}
	hasAuthorization := false
	for _, name := range declared {
		if !allowed[name] {
			return fmt.Errorf("entity %q declares unknown contract field %q (want one of %s)",
				entityName, name, strings.Join(common.ActionContractFields(), ", "))
		}
		if name == common.AuthorizationField {
			hasAuthorization = true
		}
	}
	// Authorization is not narrowable. It is the only field whose presence decides
	// whether an action may ever run unattended, and a field the extractor was never
	// asked for cannot be stated — so dropping it would pin every action of this
	// model at `manual` instead of letting the document say "no approval required".
	if len(declared) > 0 && !hasAuthorization {
		return fmt.Errorf("entity %q declares contract fields without %q, which is always asked: it decides whether the action may run",
			entityName, common.AuthorizationField)
	}
	return nil
}

// declaredTerm is one entity or property plus the alternative names it declares.
// Aliases are resolved back to their term at compile time, so two terms claiming
// the same string would resolve to whichever the map happened to hold.
type declaredTerm struct {
	kind    string
	name    string
	aliases []string
}

// validateDeclaredAliases rejects an alias that collides with another term of the
// same kind, or with its own name.
//
// The collision is not cosmetic: the compiler maps every alias back to its
// canonical name (ontologyTermIndex), so two claimants would put the same row in
// different entities depending on map order — a model graph that changes between
// restarts. A term aliasing itself is refused for the same reason: it reads as a
// pasted duplicate and its mapping is a no-op.
//
// Class and property namespaces are checked separately on purpose. A entity and a
// property sharing a name is a warning-level finding the model graph already
// reports (class_property_name_collision), not an error, and the two alias maps
// are separate so the ambiguity cannot leak across kinds.
func validateDeclaredAliases(terms []declaredTerm) error {
	for _, kind := range []string{"entity", "property"} {
		owner := map[string]string{}
		for _, t := range terms {
			if t.kind == kind {
				owner[strings.ToLower(t.name)] = t.name
			}
		}
		for _, t := range terms {
			if t.kind != kind {
				continue
			}
			for _, alias := range t.aliases {
				if utf8.RuneCountInString(alias) > maxOntologyTermLength {
					return fmt.Errorf("%s %q declares an alias longer than %d characters", kind, t.name, maxOntologyTermLength)
				}
				if strings.EqualFold(alias, t.name) {
					return fmt.Errorf("%s %q lists itself as an alias", kind, t.name)
				}
				if prev, taken := owner[strings.ToLower(alias)]; taken && !strings.EqualFold(prev, t.name) {
					return fmt.Errorf("%s %q declares alias %q, which already names %s %q", kind, t.name, alias, kind, prev)
				}
				owner[strings.ToLower(alias)] = t.name
			}
		}
	}
	return nil
}

// splitTemplateValues reads a declared value list from a template field. The
// editor writes a YAML list, a hand-edited config may carry a "|"-separated
// string; both mean the same closed set.
func splitTemplateValues(v interface{}) []string {
	var raw []string
	switch x := v.(type) {
	case string:
		raw = strings.Split(x, "|")
	case []string:
		raw = x
	case []interface{}:
		raw = make([]string, 0, len(x))
		for _, item := range x {
			raw = append(raw, yamlStr(item))
		}
	default:
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// templateBool reads a declared boolean, tolerating the string form a hand-edited
// config may carry. reported is false when the field is absent.
func templateBool(v interface{}) (value, reported bool) {
	switch x := v.(type) {
	case nil:
		return false, false
	case bool:
		return x, true
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "yes", "1":
			return true, true
		case "false", "no", "0", "":
			return false, true
		}
	}
	return false, false
}

// ValidateTemplatePayload validates a single template payload, mirroring the
// Python compilation_template_validation module. It returns an error describing
// the first problem found.
func ValidateTemplatePayload(req map[string]interface{}, requireAll bool) error {
	if err := validateTemplateHeader(req, requireAll); err != nil {
		return err
	}
	config, hasConfig := req["config"]
	if !hasConfig {
		return nil
	}
	return validateTemplateConfig(config, req["kind"])
}

func validateTemplateHeader(req map[string]interface{}, requireAll bool) error {
	if requireAll {
		for _, key := range []string{"name", "kind", "config"} {
			if _, ok := req[key]; !ok {
				return fmt.Errorf("missing required field: %s", key)
			}
		}
	}
	if name, ok := req["name"]; ok {
		nameStr, ok2 := name.(string)
		if !ok2 || common.ValidateNameRunes(nameStr, common.NameLimit128) != nil {
			return errors.New("invalid template name")
		}
	}
	if desc, ok := req["description"]; ok {
		if descStr, ok2 := desc.(string); !ok2 || utf8.RuneCountInString(descStr) > 1024 {
			return errors.New("invalid template description")
		}
	}
	if kind, ok := req["kind"]; ok {
		if kindStr, ok2 := kind.(string); !ok2 || kindStr == "" {
			return errors.New("invalid template kind")
		}
	}
	return nil
}

func validateTemplateConfig(config interface{}, kind interface{}) error {
	// config may arrive as map[string]interface{} (raw payloads) or as
	// entity.JSONMap (payloads built from a typed GroupTemplate, whose Config
	// field is JSONMap). A bare type assertion on the former would reject the
	// latter because JSONMap is a distinct named type, so normalize both.
	var configMap map[string]interface{}
	switch c := config.(type) {
	case map[string]interface{}:
		configMap = c
	case entity.JSONMap:
		configMap = map[string]interface{}(c)
	default:
		return errors.New("invalid template config")
	}
	if utf8.RuneCountInString(yamlStr(configMap["global_rules"])) > 4096 {
		return errors.New("global compilation rules is too long")
	}
	if err := validateGraphTemplateSections(configMap); err != nil {
		return err
	}
	// Ontology fields can also refer to other entities and properties.
	if kccommon.IsOntologyKind(yamlStr(configMap["kind"])) || kccommon.IsOntologyKind(yamlStr(kind)) {
		if err := ValidateOntologyTemplate(configMap); err != nil {
			return err
		}
	}
	if configMap["kind"] == "wiki" || kind == "wiki" {
		return validateWikiTemplateSections(configMap)
	}
	return nil
}

func validateGraphTemplateSections(configMap map[string]interface{}) error {
	for _, section := range []string{"entity", "relation"} {
		if err := validateGraphTemplateSection(configMap, section); err != nil {
			return err
		}
	}
	return nil
}

func validateGraphTemplateSection(configMap map[string]interface{}, section string) error {
	fields, err := templateSectionFields(configMap, section)
	if err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for _, f := range fields {
		fm, _ := f.(map[string]interface{})
		fieldType := strings.TrimSpace(yamlStr(fm["type"]))
		if fieldType == "" {
			return fmt.Errorf("%s type is required", capitalizeTitle(section))
		}
		if _, dup := seen[fieldType]; dup {
			return fmt.Errorf("%s type can not be duplicated", capitalizeTitle(section))
		}
		seen[fieldType] = struct{}{}
		if strings.TrimSpace(yamlStr(fm["description"])) == "" {
			return fmt.Errorf("%s field description is required", capitalizeTitle(section))
		}
		if utf8.RuneCountInString(yamlStr(fm["description"])) > 1024 {
			return fmt.Errorf("%s field description is too long", capitalizeTitle(section))
		}
		if utf8.RuneCountInString(yamlStr(fm["rule"])) > 1024 {
			return fmt.Errorf("%s field rule is too long", capitalizeTitle(section))
		}
	}
	return nil
}

func validateWikiTemplateSections(configMap map[string]interface{}) error {
	for _, group := range []string{"claim", "concept"} {
		fields, err := templateSectionFields(configMap, group)
		if err != nil {
			return err
		}
		for _, f := range fields {
			fm, _ := f.(map[string]interface{})
			switch group {
			case "claim":
				if strings.TrimSpace(yamlStr(fm["statement"])) == "" {
					return errors.New("claim statement is required")
				}
				if strings.TrimSpace(yamlStr(fm["subject"])) == "" {
					return errors.New("claim subject is required")
				}
				if utf8.RuneCountInString(yamlStr(fm["statement"])) > 1024 {
					return errors.New("claim statement is too long")
				}
				if utf8.RuneCountInString(yamlStr(fm["subject"])) > 1024 {
					return errors.New("claim subject is too long")
				}
			case "concept":
				if strings.TrimSpace(yamlStr(fm["term"])) == "" {
					return errors.New("concept term is required")
				}
				if strings.TrimSpace(yamlStr(fm["definition_excerpt"])) == "" {
					return errors.New("concept definition excerpt is required")
				}
				if utf8.RuneCountInString(yamlStr(fm["term"])) > 1024 {
					return errors.New("concept term is too long")
				}
				if utf8.RuneCountInString(yamlStr(fm["definition_excerpt"])) > 1024 {
					return errors.New("concept definition excerpt is too long")
				}
			}
		}
	}
	return nil
}

// templateSectionFields checks only sections that were supplied. Sections and
// their fields may be omitted, but a supplied value must have the declared shape.
func templateSectionFields(config map[string]interface{}, section string) ([]interface{}, error) {
	raw, exists := config[section]
	if !exists {
		return nil, nil
	}
	sec, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("%s must be an object", capitalizeTitle(section))
	}
	rawFields, exists := sec["fields"]
	if !exists {
		return nil, nil
	}
	fields, ok := rawFields.([]interface{})
	if !ok {
		return nil, fmt.Errorf("%s fields must be a list", capitalizeTitle(section))
	}
	return fields, nil
}

// sortBuiltins orders built-in templates with empty-kind entries first, then
// by display name.
func (s *CompilationTemplateService) sortBuiltins(templates []*BuiltinTemplate) []*BuiltinTemplate {
	sort.SliceStable(templates, func(i, j int) bool {
		emptyI := templates[i].Kind == "empty" || templates[i].ID == "empty"
		emptyJ := templates[j].Kind == "empty" || templates[j].ID == "empty"
		if emptyI != emptyJ {
			return emptyI
		}
		return strings.ToLower(templates[i].DisplayName) < strings.ToLower(templates[j].DisplayName)
	})
	return templates
}

// knowledgeCompileTemplateDirCandidates returns the directories the built-in
// compilation templates may live in, in trial order.
//
// The source tree keeps them under internal/ingestion/knowledge_compile/templates.
// A packaged desktop build has no source tree: desktop/stage-resources.sh copies
// the directory into conf/knowledge_compile_templates, next to the other staged
// catalogues, and that path resolves from the executable rather than the working
// directory. Resolving only from the working directory is why a clean install
// could not find memory_facts.yaml and every memory extraction produced zero
// facts with a "template not found" warning nobody saw.
func knowledgeCompileTemplateDirCandidates() []string {
	candidates := make([]string, 0, 12)
	if conf := utility.ConfDir(); conf != "" {
		candidates = append(candidates, filepath.Join(conf, "knowledge_compile_templates"))
	}
	relative := filepath.Join("internal", "ingestion", "knowledge_compile", "templates")
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for depth := 0; depth < 8; depth++ {
			candidates = append(candidates, filepath.Join(dir, relative))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	candidates = append(candidates, filepath.Join(utility.GetProjectBaseDirectory(), relative), relative)
	return candidates
}

// resolveKnowledgeCompileTemplateDir returns the first candidate that exists as
// a directory, or an error naming every place that was tried.
func resolveKnowledgeCompileTemplateDir(candidates []string) (string, error) {
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("knowledge compile templates directory not found (tried %s)",
		strings.Join(candidates, ", "))
}

func loadBuiltinTemplates() ([]*BuiltinTemplate, error) {
	dir, err := resolveKnowledgeCompileTemplateDir(knowledgeCompileTemplateDirCandidates())
	if err != nil {
		return nil, err
	}
	templates, err := loadBuiltinTemplatesFromFS(os.DirFS(dir))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(templates, func(template *BuiltinTemplate) bool {
		_, err := kccommon.KindToVariant(template.Kind)
		return err != nil || kccommon.RequireCompilationFeature(template.Kind) != nil
	}), nil
}

// BuiltinTemplateByID returns the built-in YAML template with this id.
//
// Built-in templates live only on disk: they are never inserted into the
// compilation_template table. Anything that takes a template id from user
// configuration (a canvas node, the memory pipeline) has to be able to resolve
// one, or the template exists and still cannot be selected.
func BuiltinTemplateByID(id string) (*BuiltinTemplate, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("compilation template id is required")
	}
	templates, err := loadBuiltinTemplates()
	if err != nil {
		return nil, err
	}
	for _, template := range templates {
		if template.ID == id {
			return template, nil
		}
	}
	return nil, fmt.Errorf("compilation template %q not found", id)
}

// builtinTemplateDoc is one built-in template YAML file. The template ID is the
// file stem without the edition suffix.
type builtinTemplateDoc struct {
	Kind        string                 `yaml:"kind"`
	DisplayName string                 `yaml:"display_name"`
	Description string                 `yaml:"description"`
	Config      map[string]interface{} `yaml:"config"`
}

func loadBuiltinTemplatesFromFS(files fs.FS) ([]*BuiltinTemplate, error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []*BuiltinTemplate{}, nil
		}
		return nil, err
	}
	templates := make([]*BuiltinTemplate, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") && !strings.HasSuffix(entry.Name(), ".yml") {
			continue
		}
		data, rerr := fs.ReadFile(files, entry.Name())
		if rerr != nil {
			continue
		}
		var doc builtinTemplateDoc
		if uerr := yaml.Unmarshal(data, &doc); uerr != nil {
			continue
		}
		if doc.Kind == "" || doc.DisplayName == "" || doc.Config == nil {
			continue
		}
		templates = append(templates, &BuiltinTemplate{
			ID:          strings.TrimSuffix(strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())), "-ee"),
			Kind:        doc.Kind,
			DisplayName: doc.DisplayName,
			Description: doc.Description,
			Config:      entity.JSONMap(doc.Config),
		})
	}
	return templates, nil
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// yamlStr safely stringifies a YAML value, returning "" when the key is absent
// (instead of fmt.Sprint(nil) which yields "<nil>").
func yamlStr(v interface{}) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

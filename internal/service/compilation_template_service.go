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
	CreateTime  string         `json:"create_time,omitempty"`
	UpdateTime  string         `json:"update_time,omitempty"`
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
	wikiDir := filepath.Join(utility.GetProjectBaseDirectory(), "internal", "ingestion", "knowledge_compile", "templates", "wiki")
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

func loadBuiltinTemplates() ([]*BuiltinTemplate, error) {
	dir := filepath.Join(utility.GetProjectBaseDirectory(), "internal", "ingestion", "knowledge_compile", "templates")
	templates, err := loadBuiltinTemplatesFromFS(os.DirFS(dir))
	if err != nil {
		return nil, err
	}
	extra, err := additionalBuiltinTemplates()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(append(templates, extra...), func(template *BuiltinTemplate) bool {
		_, err := kccommon.KindToVariant(template.Kind)
		return err != nil
	}), nil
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
		var doc struct {
			Kind        string                 `yaml:"kind"`
			DisplayName string                 `yaml:"display_name"`
			Description string                 `yaml:"description"`
			Config      map[string]interface{} `yaml:"config"`
		}
		if yerr := yaml.Unmarshal(data, &doc); yerr != nil {
			continue
		}
		if doc.Kind == "" || doc.DisplayName == "" || doc.Config == nil {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		templates = append(templates, &BuiltinTemplate{
			ID:          id,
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

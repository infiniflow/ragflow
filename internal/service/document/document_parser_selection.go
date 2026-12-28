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

package document

import (
	"context"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	componentpkg "ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/schema"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/utility"

	"go.uber.org/zap"
)

// generalParserID is the built-in catch-all ingestion pipeline. A file whose
// family the dataset's selection does not declare and which no dedicated
// pipeline owns falls back to it.
const generalParserID = "general"

// General parses JSON and EPUB with the runtime defaults even when its template
// omits those setup blocks. The historical naive ID resolves to the same template.
func isImplicitGeneralParserFamily(parserID, family string) bool {
	return (parserID == generalParserID || parserID == "naive") &&
		(family == string(utility.FileTypeJSON) || family == string(utility.FileTypeEPUB))
}

// dedicatedDocumentParserID returns the pipeline that owns a document of the
// given file type, or "" when no pipeline owns it and the dataset's selection
// governs the file. Images and video are parsed by the picture pipeline, audio
// by audio, presentations by presentation and mail by email. An edition may add
// a file type of its own through dedicatedParserExtension.
func dedicatedDocumentParserID(filetype utility.FileType, filename string) string {
	if id := dedicatedParserExtension(filetype, filename); id != "" {
		return id
	}

	switch filetype {
	case utility.FileTypeVISUAL:
		return "picture"
	case utility.FileTypeAURAL:
		return "audio"
	}

	switch utility.GetFileType(filename) {
	case utility.FileTypePPT, utility.FileTypePPTX:
		return "presentation"
	}

	// Remaining presentation and email formats are selected by filename because
	// their upload category is the shared document bucket.
	name := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(name, ".pages"):
		return "presentation"
	case strings.HasSuffix(name, ".msg"),
		strings.HasSuffix(name, ".eml"):
		return "email"
	}
	return ""
}

// parserParamsDeclaresFamily reports whether a Parser component's params
// declare the given file family ("pdf", "text&code", "slides", ...). The
// declaration is the one the web parser-gap validation reads
// (transformParserConfigSetups), so both sides judge files by one contract.
func parserParamsDeclaresFamily(params map[string]any, family string) bool {
	_, declared := schema.NormalizeParserSetups(params)[family]
	return declared
}

// configDeclaredFamily reports whether a parser_config declares the family.
// found is false when the config has no readable Parser entry (a legacy flat
// config, or a malformed one): the config cannot answer then.
func configDeclaredFamily(config entity.JSONMap, family string) (declared, found bool) {
	for cpnID, raw := range config {
		if !common.IsParserComponentID(cpnID) {
			continue
		}
		params, ok := raw.(map[string]any)
		if !ok {
			return false, false
		}
		declared = declared || parserParamsDeclaresFamily(params, family)
		found = true
	}
	return declared, found
}

// templateDeclaredFamily reports whether a builtin template declares the family.
// found is false when the template cannot be loaded or carries no Parser
// component. The registry resolves legacy aliases ("naive" -> "general"), so a
// dataset row storing a historical parser_id is judged by the template it
// actually runs.
func templateDeclaredFamily(parserID, family string) (declared, found bool) {
	registry, err := pipelinepkg.DefaultRegistry()
	if err != nil || registry == nil {
		return false, false
	}
	schemas, ok := registry.DatasetComponentSchemas(parserID)
	if !ok {
		return false, false
	}
	for _, s := range schemas {
		if !common.IsParserComponent(s.CpnID, s.ComponentName) {
			continue
		}
		return parserParamsDeclaresFamily(s.ParamsDefaults, family), true
	}
	return false, false
}

// selectionGovernsFamily reports whether the dataset's selection declares a
// file family.
//
// An explicit family on the saved Parser entry is always honored. For built-in
// selections whose saved Parser entry is absent or sparse after an upgrade,
// the embedded template is consulted so built-in families are never hidden.
// Custom canvases have no built-in template and keep their saved declaration
// (or answer true when unreadable).
func selectionGovernsFamily(sel *service.ParserSelection, config entity.JSONMap, family string) bool {
	declared, found := configDeclaredFamily(config, family)
	if found && declared {
		return true
	}
	if sel != nil && sel.IsBuiltIn() {
		if tplDeclared, tplFound := templateDeclaredFamily(sel.ParserID, family); tplFound {
			return tplDeclared
		}
	}
	return !found
}

// parserSelectionColumns maps a resolved parser selection onto the document
// row's (parser_id, pipeline_id) columns. A canvas selection leaves parser_id
// empty: parser_id is not applicable in canvas pipeline mode.
func parserSelectionColumns(sel *service.ParserSelection) (string, *string) {
	if sel != nil && sel.IsPipeline() {
		pipelineID := sel.PipelineID
		return "", &pipelineID
	}
	parserID := ""
	if sel != nil {
		parserID = sel.ParserID
	}
	return parserID, nil
}

// resolveDocumentParser returns the parser selection and parser_config a newly
// created document should carry.
//
// The dataset's selection governs every file family its config declares; a file
// the selection does not declare is handed to the pipeline that owns its family
// (picture / audio / presentation / email), and failing that to the catch-all
// general pipeline, with the config reseeded from that template. A family the
// pipeline vocabulary cannot name cannot be judged against a declaration: the
// owning pipeline still takes the file, and with no owner (rtf, ...) the
// dataset's choice is honored. The row then matches the pipeline that actually
// runs it: document parser_config drives both the parser-gap validation and the
// runtime override params, and a row left on a parser that cannot run its file
// is reported as unsupported by its own type. An unchanged parser keeps its
// config, and on a DSL failure the selection and config are kept: a registry
// lookup must not fail an upload, and a half-switched row (new parser, old
// config) is the inconsistent state this function exists to avoid.
func resolveDocumentParser(ctx context.Context, kb *entity.Knowledgebase, filename string, filetype utility.FileType, base entity.JSONMap) (*service.ParserSelection, entity.JSONMap) {
	selection := service.CurrentSelection(kb.ParserID, kb.PipelineID)
	family := componentpkg.ParserFileFamily(utility.GetFileExtension(filename))
	if family != "" && selectionGovernsFamily(selection, kb.ParserConfig, family) {
		if selection.IsBuiltIn() && len(base) > 0 {
			if declared, found := configDeclaredFamily(base, family); !found || !declared {
				normalized := pipelinepkg.NormalizeBuiltinParserConfig(selection.ParserID, nil, base)
				// Preserve upload-time flat table column overrides (read by indexdoc.resolveTableColumnConfig).
				for _, key := range []string{"table_column_mode", "table_column_roles", "table_column_names"} {
					if v, ok := base[key]; ok {
						normalized[key] = common.DeepCopyValue(v)
					}
				}
				return selection, normalized
			}
		}
		return selection, base
	}

	target := dedicatedDocumentParserID(filetype, filename)
	if target == "" {
		if family == "" {
			return selection, base
		}
		target = generalParserID
	}
	if selection.IsBuiltIn() && selection.ParserID == target {
		return selection, base
	}
	if rebuilt, ok := rebuildParserConfig(ctx, kb, target, filename, base); ok {
		return &service.ParserSelection{Mode: service.ParseModeBuiltIn, ParserID: target}, rebuilt
	}
	return selection, base
}

// rebuildParserConfig reseeds a document's parser_config from the target
// built-in pipeline's DSL. It reports false when the DSL cannot be loaded, so
// the caller keeps the dataset's selection instead of writing a half-switched
// row.
func rebuildParserConfig(ctx context.Context, kb *entity.Knowledgebase, target, filename string, base entity.JSONMap) (entity.JSONMap, bool) {
	dslJSON, err := service.LoadPipelineDSL(ctx, false, target, nil, nil)
	if err != nil {
		common.Warn("document: target pipeline DSL unavailable, keeping dataset selection",
			zap.String("parser_id", target), zap.String("filename", filename), zap.Error(err))
		return nil, false
	}
	raw := map[string]interface{}(base)
	cleaned, err := pipelinepkg.BuildParserConfig(dslJSON, raw)
	if err != nil {
		common.Warn("document: invalid target pipeline DSL",
			zap.String("parser_id", target), zap.Error(err))
		return nil, false
	}
	// The dataset-level metadata group is parser-independent; keep it so the
	// target pipeline's Extractor node inherits the dataset setting instead of
	// falling back to disabled.
	if meta, ok := raw["metadata"]; ok {
		cleaned["metadata"] = meta
	}
	inheritFallbackParserOptions(cleaned, raw, componentpkg.ParserFileFamily(utility.GetFileExtension(filename)))
	pipelinepkg.ApplyParentChildChunkerConfig(cleaned, raw)
	llmID := ""
	if modelInfo, modelErr := service.NewModelFactory().DefaultModelRefPreservingGroup(permission.WithTenantID(ctx, kb.TenantID), entity.ModelTypeChat); modelErr == nil {
		llmID = modelInfo
	}
	cleaned = service.ApplyComponentScopedParserConfig(cleaned, llmID)
	return cleaned, true
}

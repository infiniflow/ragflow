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

package dataset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/permission"
	"ragflow/internal/service"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// keepDatasetOrderTerms narrows the requested terms to the columns the dataset
// list has always accepted, which is a smaller set than the knowledge base row
// exposes. A list with nothing left falls back to create_time in the first
// requested direction, which is what an unrecognised single name did.
func keepDatasetOrderTerms(terms []dao.OrderTerm) []dao.OrderTerm {
	kept := make([]dao.OrderTerm, 0, len(terms))
	for _, term := range terms {
		column := strings.TrimSpace(term.Column)
		if _, ok := datasetAllowedOrderByFields[column]; ok {
			kept = append(kept, dao.OrderTerm{Column: column, Desc: term.Desc})
		}
	}
	if len(kept) == 0 {
		return []dao.OrderTerm{{Column: "create_time", Desc: len(terms) > 0 && terms[0].Desc}}
	}
	return kept
}

// Package-level vars and constants used by the dataset service.
var (
	datasetSupportedAvatarMIMETypes = map[string]struct{}{
		"image/jpeg": {},
		"image/png":  {},
	}
	datasetAllowedOrderByFields = map[string]struct{}{
		"create_time": {},
		"update_time": {},
	}
	datasetAllowedMetadataTypes = map[string]struct{}{
		"string": {},
		"list":   {},
		"time":   {},
		"number": {},
	}
)

const (
	maximumTaskPageNumber    = int64(100000000)
	serverQueueNamePrefix    = "te"
	defaultEmbeddingCheckNum = 5

	graphPhaseResolutionDone = "resolution_done"
	graphPhaseCommunityDone  = "community_done"
)

// canonicalDatasetParserID resolves a parser ID to its canonical builtin ID.
// The registry retains legacy aliases such as naive -> general for old clients.
func canonicalDatasetParserID(parserID string) (string, error) {
	registry, err := pipelinepkg.DefaultRegistry()
	if err != nil || registry == nil {
		return "", errors.New("parser_id validation unavailable: builtin pipeline registry not loaded")
	}
	template, ok := registry.DatasetTemplate(parserID)
	if ok {
		return template.ParserID, nil
	}
	return "", parserIDError()
}

// validateParserID validates parser_id against the built-in pipeline registry.
func validateParserID(parserID string) error {
	_, err := canonicalDatasetParserID(parserID)
	return err
}

// datasetParserIDForResponse returns the canonical parser ID when a legacy
// persisted value remains resolvable. Unknown stored values are preserved.
func datasetParserIDForResponse(parserID string) string {
	canonicalID, err := canonicalDatasetParserID(parserID)
	if err != nil {
		return parserID
	}
	return canonicalID
}

func parserIDError() error {
	registry, err := pipelinepkg.DefaultRegistry()
	if err != nil || registry == nil {
		return errors.New("invalid parser_id")
	}
	refs := registry.Refs()
	switch len(refs) {
	case 0:
		return errors.New("invalid parser_id")
	case 1:
		return fmt.Errorf("input should be '%s'", refs[0])
	default:
		return fmt.Errorf("input should be %s or '%s'", quoteList(refs[:len(refs)-1]), refs[len(refs)-1])
	}
}

func quoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, v := range items {
		quoted[i] = "'" + v + "'"
	}
	return strings.Join(quoted, ", ")
}

func validateDatasetAvatar(avatar string) error {
	if avatar == "" {
		return nil
	}
	if !strings.Contains(avatar, ",") {
		return errors.New("missing MIME prefix. Expected format: data:<mime>;base64,<data>")
	}
	prefix, _, _ := strings.Cut(avatar, ",")
	if !strings.HasPrefix(prefix, "data:") {
		return errors.New("invalid MIME prefix format. Must start with 'data:'")
	}
	mimeType, _, _ := strings.Cut(strings.TrimPrefix(prefix, "data:"), ";")
	if _, ok := datasetSupportedAvatarMIMETypes[mimeType]; !ok {
		return errors.New("unsupported MIME type. Allowed: [image/jpeg image/png]")
	}
	return nil
}

func isHexID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

func validateDatasetEmbeddingModel(embeddingModel string) error {
	if isHexID(embeddingModel) {
		return nil
	}

	// A gp- model group reference resolves through the group picker at use
	// time (verifyEmbeddingAvailability -> ResolveInfo), so it passes format
	// validation here.
	if _, ok := common.ParseGroupModelRef(embeddingModel); ok {
		return nil
	}

	if !strings.Contains(embeddingModel, "@") {
		return errors.New("embedding model identifier must follow <model_name>@<provider> format")
	}

	parts := strings.SplitN(embeddingModel, "@", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return errors.New("both model_name and provider must be non-empty strings")
	}
	if strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return errors.New("both model_name and provider must be non-empty strings")
	}
	return nil
}

func normalizeDatasetPipelineID(pipelineID string) (*string, error) {
	pipelineID = strings.TrimSpace(pipelineID)
	if pipelineID == "" {
		return nil, nil
	}
	if len(pipelineID) != 32 {
		return nil, errors.New("pipeline_id must be 32 hex characters")
	}
	for _, char := range pipelineID {
		if !strings.ContainsRune("0123456789abcdefABCDEF", char) {
			return nil, errors.New("pipeline_id must be hexadecimal")
		}
	}
	normalized := strings.ToLower(pipelineID)
	return &normalized, nil
}

func validateDatasetParserConfigSize(parserConfig map[string]interface{}) error {
	if len(parserConfig) == 0 {
		return nil
	}
	data, err := json.Marshal(parserConfig)
	if err != nil {
		return errors.New("parser_config must be valid JSON")
	}
	if len(data) > 65535 {
		return fmt.Errorf("Parser config exceeds size limit (max 65,535 characters). Current size: %d", len(data))
	}
	return nil
}

// DropUnscopedParserConfigKeys removes top-level parser_config keys that
// common.IsComponentKey does not recognize as component-scoped. Flat keys are
// transport artifacts that BuildParserConfig never reads, so they are dropped
// rather than rejected. Only top-level keys are affected; nested keys keep
// their names. It mutates parserConfig and returns the dropped names so callers
// can log them. A nil or empty map is returned untouched.
func DropUnscopedParserConfigKeys(parserConfig map[string]any) []string {
	if len(parserConfig) == 0 {
		return nil
	}
	var dropped []string
	for key := range parserConfig {
		if !common.IsComponentKey(key) {
			dropped = append(dropped, key)
		}
	}
	for _, key := range dropped {
		delete(parserConfig, key)
	}
	return dropped
}

// ValidateParserConfig validates the shared REST parser_config schema. Flat
// (non-component-scoped) keys are no longer rejected: they are silently dropped
// because downstream consumers never read them. The size limit is still
// enforced. It returns the names of the dropped (unscoped) keys so the caller
// can log the silent drop; this is the single drop point shared by every entry
// path, so callers should not call DropUnscopedParserConfigKeys again.
func ValidateParserConfig(parserConfig map[string]interface{}) ([]string, error) {
	dropped := DropUnscopedParserConfigKeys(parserConfig)
	return dropped, validateDatasetParserConfigSize(parserConfig)
}

// ValidateDocumentParserConfig validates the parser_config attached to a
// document. Documents follow the same component-scoped contract as datasets:
// every key must be scoped under a node id (e.g. "Extractor:AutoExtractDefault"
// or "GeneralChunker:SixApplesFall"). A document's Extractor/GeneralChunker
// nodes come from the same pipeline DSL as the dataset, so flat keys are dropped
// (not kept) and the size limit is enforced. It returns the dropped key names
// for logging, mirroring ValidateParserConfig.
func ValidateDocumentParserConfig(parserConfig map[string]interface{}) ([]string, error) {
	dropped := DropUnscopedParserConfigKeys(parserConfig)
	return dropped, validateDatasetParserConfigSize(parserConfig)
}

// NormalizeDatasetID validates the dataset ID format and returns its
// dash-less UUID form. Exported so HTTP handlers can mirror the pydantic
// UUID validation of the Python request models (error code 101).
func NormalizeDatasetID(id string) (string, error) {
	return normalizeDatasetID(id)
}

func normalizeDatasetID(id string) (string, error) {
	parsedUUID, err := uuid.Parse(id)
	if err != nil {
		return "", errors.New("Invalid UUID format")
	}
	if parsedUUID == (uuid.UUID{}) {
		return "", errors.New("Invalid UUID format")
	}
	return strings.ReplaceAll(parsedUUID.String(), "-", ""), nil
}

// datasetLanguageLimit mirrors the max_length of CreateDatasetReq.language in
// the Python request model.
const datasetLanguageLimit = 32

// normalizeDatasetLanguage trims a dataset language and applies the same
// constraints as CreateDatasetReq.language in Python
// (strip_whitespace=True, min_length=1, max_length=32), so both backends accept
// and reject the same values. The length is counted in characters, not bytes,
// because pydantic counts characters — a byte count would reject valid
// non-ASCII language names well below the documented limit.
func normalizeDatasetLanguage(language string) (string, error) {
	normalized := strings.TrimSpace(language)
	if normalized == "" {
		return "", errors.New("String should have at least 1 character")
	}
	if utf8.RuneCountInString(normalized) > datasetLanguageLimit {
		return "", fmt.Errorf("String should have at most %d characters", datasetLanguageLimit)
	}
	return normalized, nil
}

// pythonStringListRepr renders a string slice the way Python prints a list of
// strings, e.g. ['a', 'b'], for error messages that mirror the Python API.
func pythonStringListRepr(items []string) string {
	quoted := make([]string, 0, len(items))
	for _, item := range items {
		quoted = append(quoted, "'"+item+"'")
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func canvasAccessibleForUser(ctx context.Context, canvasID string) (bool, error) {
	err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindCanvas, ID: canvasID}, permission.OperationUse)
	if errors.Is(err, permission.ErrResourceNotFound) || errors.Is(err, permission.ErrPermissionDenied) {
		return false, nil
	}
	return err == nil, err
}

func parserConfigValueOrEmptyList(parserConfig map[string]interface{}, key string) interface{} {
	if parserConfig == nil {
		return []interface{}{}
	}
	value, ok := parserConfig[key]
	if !ok || value == nil {
		return []interface{}{}
	}
	return value
}

func datasetConnectorsOrEmpty(connectors []*dao.ConnectorDatasetListItem) []*dao.ConnectorDatasetListItem {
	if connectors == nil {
		return make([]*dao.ConnectorDatasetListItem, 0)
	}
	return connectors
}

func datasetUpdateParserID(req service.UpdateDatasetRequest) (string, bool, error) {
	parserID := ""
	provided := false
	if req.ParserID != nil {
		parserID = strings.TrimSpace(*req.ParserID)
		provided = true
	}
	if !provided {
		return "", false, nil
	}
	canonicalID, err := canonicalDatasetParserID(parserID)
	if err != nil {
		return "", true, err
	}
	return canonicalID, true, nil
}

func datasetUpdateEmbeddingID(req service.UpdateDatasetRequest) (string, bool, error) {
	embdID := ""
	provided := false
	if req.EmbdID != nil {
		embdID = strings.TrimSpace(*req.EmbdID)
		provided = true
	}
	if req.EmbeddingModel != nil {
		embdID = strings.TrimSpace(*req.EmbeddingModel)
		provided = true
	}
	if !provided {
		return "", false, nil
	}
	if err := validateDatasetEmbeddingModel(embdID); err != nil {
		return "", true, err
	}
	return embdID, true, nil
}

func preserveDatasetParserConfigState(next, existing entity.JSONMap, incoming map[string]interface{}) entity.JSONMap {
	if next == nil {
		next = entity.JSONMap{}
	}
	var mm map[string]any
	if incoming != nil {
		mm = extractorNodeMetadata(incoming, next)
	}
	if mm == nil && existing != nil {
		mm = extractorNodeMetadata(existing, next)
	}
	if mm != nil {
		next["metadata"] = mm
	}
	// Resolve the dataset-level parent_child setting (component-scoped on a
	// chunker node) and scope it onto every chunker node in next. There is no
	// flat aggregation key.
	parentChild := resolveParentChild(incoming, existing)
	if parentChild != nil {
		for componentID, value := range next {
			if !pipelinepkg.IsChunkerComponent(componentID) {
				continue
			}
			params, ok := value.(map[string]interface{})
			if !ok {
				params = map[string]interface{}{}
				next[componentID] = params
			}
			params["parent_child"] = parentChild
		}
	}
	requestedChildren := make(map[string]interface{})
	for componentID, value := range incoming {
		if !pipelinepkg.IsChunkerComponent(componentID) {
			continue
		}
		if requested, ok := value.(map[string]interface{}); ok {
			if enabled, provided := requested["enable_children"].(bool); provided && !enabled {
				requestedChildren[componentID] = []string{}
			} else if _, provided := requested["children_delimiters"]; provided {
				if params, ok := next[componentID].(map[string]interface{}); ok {
					requestedChildren[componentID] = params["children_delimiters"]
				}
			}
		}
	}
	// Re-derive delimiters from parent_child, then keep explicit chunker edits
	// (or an existing chunker setting on a partial update) over that fallback.
	parentChildConfig := map[string]interface{}{}
	for componentID, value := range incoming {
		if pipelinepkg.IsChunkerComponent(componentID) {
			parentChildConfig[componentID] = value
		}
	}
	pipelinepkg.ApplyParentChildChunkerConfig(next, parentChildConfig)
	parentChildUpdated := parentChild != nil
	for componentID, value := range next {
		if !pipelinepkg.IsChunkerComponent(componentID) {
			continue
		}
		params, ok := value.(map[string]interface{})
		if !ok {
			continue
		}
		if delimiters, provided := requestedChildren[componentID]; provided {
			params["children_delimiters"] = delimiters
			continue
		}
		if parentChildUpdated {
			continue
		}
		if previous, ok := existing[componentID].(map[string]interface{}); ok {
			if delimiters, present := previous["children_delimiters"]; present {
				params["children_delimiters"] = delimiters
			}
			if enabled, present := previous["enable_children"]; present {
				params["enable_children"] = enabled
			}
		}
	}
	return next
}

// extractorNodeMetadata returns the modular metadata object ({enabled, metadata,
// built_in_metadata}) from the first Extractor node present in validConfig, or
// nil if none is present. validConfig is the rebuilt parser_config for the
// current DSL; keys outside it are ignored so stale nodes cannot override the
// active configuration.
func extractorNodeMetadata(parserConfig, validConfig map[string]interface{}) map[string]any {
	if parserConfig == nil {
		return nil
	}
	for _, cpnID := range common.SortedExtractorKeys(parserConfig) {
		if _, ok := validConfig[cpnID]; !ok {
			continue
		}
		raw := parserConfig[cpnID]
		params, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if meta, ok := params["metadata"].(map[string]any); ok {
			return meta
		}
	}
	return nil
}

// resolveParentChild extracts the dataset-level parent_child setting from one or
// more parser_configs. It reads the component-scoped "parent_child" sub-object on
// a chunker node only; flat top-level keys are not accepted. Returns nil when
// absent.
func resolveParentChild(configs ...map[string]interface{}) map[string]any {
	for _, cfg := range configs {
		if cfg == nil {
			continue
		}
		for componentID, raw := range cfg {
			if !pipelinepkg.IsChunkerComponent(componentID) {
				continue
			}
			params, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if pc, ok := params["parent_child"].(map[string]any); ok {
				return pc
			}
		}
	}
	return nil
}

func parserConfigJSONMap(value interface{}) entity.JSONMap {
	switch typed := value.(type) {
	case nil:
		return nil
	case entity.JSONMap:
		return typed
	case map[string]interface{}:
		return entity.JSONMap(typed)
	default:
		return nil
	}
}

func cloneJSONMap(source entity.JSONMap) entity.JSONMap {
	if source == nil {
		return nil
	}
	cloned := make(entity.JSONMap, len(source))
	for key, value := range source {
		cloned[key] = cloneJSONValue(value)
	}
	return cloned
}

func cloneJSONValue(value interface{}) interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		nested := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			nested[key] = cloneJSONValue(item)
		}
		return nested
	case []interface{}:
		nested := make([]interface{}, len(typed))
		for idx, item := range typed {
			nested[idx] = cloneJSONValue(item)
		}
		return nested
	default:
		return typed
	}
}

func normalizeMetadataConfigFields(fields []service.MetadataConfigField, fieldName string) ([]map[string]interface{}, error) {
	normalizedFields := make([]map[string]interface{}, 0, len(fields))
	for i, field := range fields {
		key := strings.TrimSpace(field.Key)
		if key == "" {
			return nil, fmt.Errorf("%s[%d].key is required", fieldName, i)
		}
		// The limits are in characters, as the messages say; counting bytes
		// would reject valid non-ASCII keys and descriptions well short of them.
		if utf8.RuneCountInString(key) > 255 {
			return nil, fmt.Errorf("%s[%d].key should have at most 255 characters", fieldName, i)
		}
		fieldType := strings.TrimSpace(field.Type)
		if _, ok := datasetAllowedMetadataTypes[fieldType]; !ok {
			return nil, fmt.Errorf("%s[%d].type should be one of 'string', 'list', 'time' or 'number'", fieldName, i)
		}
		if field.Description != nil && utf8.RuneCountInString(*field.Description) > 65535 {
			return nil, fmt.Errorf("%s[%d].description should have at most 65535 characters", fieldName, i)
		}
		precision, err := declaredTimePrecision(key, fieldType, field.TimePrecision)
		if err != nil {
			return nil, err
		}
		normalized := map[string]interface{}{
			"key":         key,
			"type":        fieldType,
			"description": field.Description,
			"enum":        field.Enum,
		}
		if precision != "" {
			normalized["time_precision"] = precision
		}
		normalizedFields = append(normalizedFields, normalized)
	}
	return normalizedFields, nil
}

// declaredTimePrecision returns the canonical precision a field declares, or an
// error for one that does not exist or that its type cannot have.
func declaredTimePrecision(key, fieldType, raw string) (string, error) {
	precision, ok := common.NormalizeMetadataTimePrecision(raw)
	if !ok {
		return "", fmt.Errorf("metadata field %q: time_precision should be one of 'year', 'month', 'day' or 'datetime'", key)
	}
	if precision != "" && !strings.EqualFold(strings.TrimSpace(fieldType), common.MetadataTypeTime) {
		return "", fmt.Errorf("metadata field %q: only a 'time' field can have a time_precision", key)
	}
	return precision, nil
}

// validateDeclaredTimePrecisions checks a parser_config that did not go through
// normalizeMetadataConfigFields. The config keeps the metadata of each extractor,
// so every one is checked, not only the one that sets the dataset's contract.
func validateDeclaredTimePrecisions(parserConfig map[string]any) error {
	configs := make([]map[string]any, 0, 1)
	if config, ok := common.DatasetMetadataConfig(parserConfig); ok {
		configs = append(configs, config)
	}
	for _, key := range common.SortedExtractorKeys(parserConfig) {
		if config, ok := common.DatasetMetadataConfig(parserConfigJSONMap(parserConfig[key])); ok {
			configs = append(configs, config)
		}
	}
	for _, config := range configs {
		for _, raw := range []any{config["metadata"], config["built_in_metadata"]} {
			for _, field := range common.MetadataFieldDefsFromRaw(raw) {
				if _, err := declaredTimePrecision(field.Key, field.Type, field.TimePrecision); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// recordDeclaredMetadataContracts brings the registry to a declaration that is
// being saved: the precision of recorded time fields, and a check of the stored
// values against the new contracts. It runs in the transaction of the save. The
// request goes first: a check that ends locks its request and then the rows, and
// the other order could deadlock with it.
func recordDeclaredMetadataContracts(ctx context.Context, tx *gorm.DB, datasetID string, parserConfig map[string]any) error {
	fieldDAO := dao.NewDatasetMetadataFieldDAO()
	precisions := map[string]string{}
	for key, contract := range common.DeclaredMetadataContracts(parserConfig) {
		if contract.Type == common.MetadataTypeTime {
			precisions[key] = contract.TimePrecision
		}
	}
	if err := fieldDAO.RequestCheck(ctx, tx, datasetID); err != nil {
		return fmt.Errorf("failed to queue the metadata contract check: %w", err)
	}
	if err := fieldDAO.SetTimePrecisions(ctx, tx, datasetID, precisions); err != nil {
		return fmt.Errorf("failed to record the metadata time precisions: %w", err)
	}
	return nil
}

// validateMetadataConfigTypes rejects a metadata config that declares the same
// key with two different types. The metadata and built_in_metadata lists share
// one namespace, so a key declared as "string" in one and "list" in the other
// would leave every stored value's type ambiguous.
func validateMetadataConfigTypes(lists ...[]map[string]interface{}) error {
	seen := make(map[string]string)
	for _, fields := range lists {
		for _, field := range fields {
			key, _ := field["key"].(string)
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			fieldType, ok := normalizedDeclaredMetadataType(field["type"])
			if !ok {
				// A type no metadata field supports is rejected by the config
				// validation itself; comparing it here would only report the
				// spelling of one declaration against the spelling of another.
				continue
			}
			if existing, seenBefore := seen[key]; seenBefore && existing != fieldType {
				return fmt.Errorf("metadata key %q is declared as both %q and %q; a metadata field can have only one type", key, existing, fieldType)
			}
			seen[key] = fieldType
		}
	}
	return nil
}

// normalizedDeclaredMetadataType normalizes one declaration's type so the
// duplicate check compares meanings rather than spellings: "String" and "string"
// are one declaration, not a conflict. A field declared without a type is a
// string field - that is the default every reader applies - so it compares as
// one instead of as a type of its own. A type the metadata vocabulary does not
// know is not comparable at all.
func normalizedDeclaredMetadataType(raw any) (string, bool) {
	fieldType, _ := raw.(string)
	fieldType = strings.ToLower(strings.TrimSpace(fieldType))
	if fieldType == "" {
		return common.MetadataTypeString, true
	}
	if !common.IsMetadataValueType(fieldType) {
		return "", false
	}
	return fieldType, true
}

// validateBuiltInMetadataTypes refuses a built-in field declared as anything but
// string or time. The ingestion pipeline writes file_name as text and
// update_time as either text or the metadata index's time shape
// (applyBuiltInMetadata honours the declared type), so any other type would
// disagree with every value it writes and would be recorded as a contract the
// data does not meet.
func validateBuiltInMetadataTypes(parserConfig map[string]any) error {
	metaObj, ok := common.DatasetMetadataConfig(parserConfig)
	if !ok {
		metaObj, ok = common.ExtractorMetadataConfig(parserConfig)
	}
	if !ok {
		return nil
	}
	for _, field := range common.MetadataFieldDefsFromRaw(metaObj["built_in_metadata"]) {
		fieldType := strings.ToLower(strings.TrimSpace(field.Type))
		switch fieldType {
		case "", common.MetadataTypeString, common.MetadataTypeTime:
			continue
		}
		return fmt.Errorf(
			"built-in metadata field %q is written as text by the ingestion pipeline, so its type cannot be %q; use \"string\" or \"time\"",
			field.Key, fieldType)
	}
	return nil
}

// validateDeclaredMetadataTypeChanges refuses a declaration that changes the
// type of a field the dataset already holds values for.
//
// A recorded type (dataset_metadata_field) is the contract every write is
// checked against, and a row is never rewritten: letting the declaration drift
// would leave the stored values and the declaration disagreeing, and every
// later write of the field would fail the type check. Adding a field, or
// removing a declaration, stay allowed - neither changes the type a stored
// value already has.
func validateDeclaredMetadataTypeChanges(ctx context.Context, db *gorm.DB, datasetID string, declared map[string]string) error {
	if db == nil || len(declared) == 0 {
		return nil
	}
	datasetID = strings.TrimSpace(datasetID)
	if datasetID == "" {
		return nil
	}
	recorded, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, db, datasetID, nil)
	if err != nil {
		return fmt.Errorf("failed to read the dataset's metadata field types: %w", err)
	}
	if len(recorded) == 0 {
		return nil
	}
	for key, fieldType := range declared {
		held, ok := recorded[key]
		if !ok || held == "" {
			continue
		}
		if strings.ToLower(strings.TrimSpace(fieldType)) == held {
			continue
		}
		return fmt.Errorf(
			"metadata field %q is %s in this dataset; its type cannot be changed to %s while documents hold it. Delete the field's values first",
			key, held, fieldType)
	}
	return nil
}

// datasetJSONEqual reports whether two configuration values encode to the same
// JSON. It lives here, untagged, because both the shared update path (deciding
// whether a submitted parser_config is a no-op) and the edition-gated history
// compare snapshots with it.
func datasetJSONEqual(left, right interface{}) bool {
	leftEncoded, leftErr := json.Marshal(left)
	rightEncoded, rightErr := json.Marshal(right)
	if leftErr != nil || rightErr != nil {
		return fmt.Sprintf("%v", left) == fmt.Sprintf("%v", right)
	}
	return string(leftEncoded) == string(rightEncoded)
}

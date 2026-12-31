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

package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"ragflow/internal/dao"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
)

// retrievalToolName preserves the Python typo ("dateset") for backward
// compatibility with existing Canvas DSLs that reference the tool by name.
const retrievalToolName = "search_my_dateset"

const retrievalToolDescription = "This tool can be utilized for relevant content searching in the datasets."

// retrievalArgs is the JSON schema the model sends into InvokableRun. We
// accept both `query` (canonical) and `dataset_ids` etc. to
// match the Python ToolMeta field set.
type retrievalArgs struct {
	Query                    string         `json:"query" doc:"The keywords to search the dataset. The keywords should be the most important words/terms (including synonyms) from the original request." required:"true"`
	DatasetIDs               []string       `json:"dataset_ids,omitempty" schema:"-"`
	KBIDs                    []string       `json:"kb_ids,omitempty" schema:"-"`
	MemoryIDs                []string       `json:"memory_ids,omitempty" schema:"-"`
	UserID                   string         `json:"user_id,omitempty" schema:"-"`
	TopN                     int            `json:"top_n,omitempty" schema:"-"`
	RerankCandidatesCount    int            `json:"rerank_candidates_count,omitempty" schema:"-"`
	TopK                     int            `json:"top_k,omitempty" schema:"-"`
	KeywordsSimilarityWeight *float64       `json:"keywords_similarity_weight,omitempty" schema:"-"`
	SimilarityThreshold      *float64       `json:"similarity_threshold,omitempty" schema:"-"`
	RerankID                 string         `json:"rerank_id,omitempty" schema:"-"`
	CrossLanguages           []string       `json:"cross_languages,omitempty" schema:"-"`
	Highlight                *bool          `json:"highlight,omitempty" schema:"-"`
	MetaDataFilter           map[string]any `json:"meta_data_filter,omitempty" schema:"-"`
	RetrievalFrom            string         `json:"retrieval_from,omitempty" schema:"-"`
	EmptyResponse            string         `json:"empty_response,omitempty" schema:"-"`
	// FunctionName is the agent-visible tool name from the DSL. It is not
	// exposed to the model as part of the tool arguments.
	FunctionName string `json:"-"`
	// Description is the agent-visible tool description from the DSL. It is
	// not exposed to the model as part of the tool arguments.
	Description string `json:"-"`
}

// retrievalResult is the JSON shape returned to the model. The `_ERROR`
// field matches the Python tool's output convention; downstream components
// can pattern-match on it.
type retrievalResult struct {
	FormalizedContent string         `json:"formalized_content"`
	Chunks            []chunkPayload `json:"chunks,omitempty"`
	Stub              bool           `json:"stub,omitempty"`
	Error             string         `json:"_ERROR,omitempty"`
}

// chunkPayload is the minimal chunk shape we surface. We don't try to
// match every Python field — the stub returns empty data; the wired
// implementation will populate the real shape.
type chunkPayload struct {
	ID         string  `json:"id,omitempty"`
	Content    string  `json:"content,omitempty"`
	DocumentID string  `json:"document_id,omitempty"`
	Score      float64 `json:"score,omitempty"`
	Highlight  string  `json:"highlight,omitempty"`
}

// RetrievalTool is the Retrieval tool. It validates the input and
// dispatches to the registered RetrievalService via
// SetRetrievalService. When no service is registered, the call
// surfaces ErrRetrievalServiceMissing.
type RetrievalTool struct {
	defaults retrievalArgs
	name     string
	desc     string
}

// NewRetrievalTool returns a RetrievalTool implementing eino's
// tool.InvokableTool interface.
func NewRetrievalTool() *RetrievalTool {
	return NewRetrievalToolWithDefaults(retrievalArgs{})
}

// NewRetrievalToolWithDefaults returns a RetrievalTool with node-level
// defaults from the Agent tool configuration.
func NewRetrievalToolWithDefaults(defaults retrievalArgs) *RetrievalTool {
	if len(defaults.DatasetIDs) == 0 && len(defaults.KBIDs) != 0 {
		defaults.DatasetIDs = append([]string(nil), defaults.KBIDs...)
	}
	name := defaults.FunctionName
	if strings.TrimSpace(name) == "" {
		name = retrievalToolName
	}
	desc := defaults.Description
	if strings.TrimSpace(desc) == "" {
		desc = retrievalToolDescription
	}
	return &RetrievalTool{defaults: defaults, name: name, desc: desc}
}

// Info returns the tool's metadata for the chat model. The schema mirrors
// the Python RetrievalParam ToolMeta (plan, field alignment).
func (r *RetrievalTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(r.name, r.desc, retrievalArgs{})
}

// InvokableRun executes the tool. It validates the input and
// dispatches to the registered RetrievalService. When no
// service is registered, the call surfaces
// ErrRetrievalServiceMissing.
func (r *RetrievalTool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	var args retrievalArgs
	if argumentsInJSON != "" {
		if err := json.Unmarshal([]byte(argumentsInJSON), &args); err != nil {
			return "", fmt.Errorf("retrieval: parse arguments: %w", err)
		}
	}
	args = r.mergeDefaults(args)
	resolvedQuery, err := resolveRetrievalQuery(ctx, args.Query)
	if err != nil {
		return "", err
	}
	args.Query = resolvedQuery
	resolvedUserID, err := resolveRetrievalUserID(ctx, args.UserID)
	if err != nil {
		return "", err
	}
	args.UserID = resolvedUserID
	common.Debug("agent retrieval tool: parsed arguments",
		zap.String("query", args.Query),
		zap.Strings("dataset_ids", args.DatasetIDs),
		zap.Int("top_n", args.TopN),
		zap.Int("top_k", args.TopK),
		zap.Float64p("keywords_similarity_weight", args.KeywordsSimilarityWeight),
	)
	if args.Query == "" {
		return stubJSONWithErr(retrievalResult{FormalizedContent: args.EmptyResponse})
	}
	if args.RetrievalFrom == "" {
		return stubJSONWithErr(retrievalResult{FormalizedContent: args.EmptyResponse})
	}
	if args.RetrievalFrom != "dataset" && args.RetrievalFrom != "memory" {
		return "", fmt.Errorf("retrieval: unsupported retrieval_from %q", args.RetrievalFrom)
	}
	if args.RetrievalFrom == "memory" && len(args.MemoryIDs) == 0 {
		return "", fmt.Errorf("retrieval: memory_ids is required")
	}
	ctx, err = resolveDatasetArgs(ctx, &args)
	if err != nil {
		return "", err
	}
	resolvedFilter, err := resolveRetrievalFilter(ctx, args.MetaDataFilter)
	if err != nil {
		return "", err
	}
	args.MetaDataFilter = resolvedFilter

	// Dispatch to the registered RetrievalService. When the
	// default stub is in place, the call surfaces
	// ErrRetrievalServiceMissing; once a real impl is installed
	// via SetRetrievalService (or SetSimpleRetrievalService for
	// dev), the chunks flow through normally.
	//
	// Agentic: no dense-only rescue — a row the query's own words never
	// matched is not evidence the model asked for.
	searchReq := RetrievalRequest{
		Query:                    args.Query,
		DatasetIDs:               args.DatasetIDs,
		MemoryIDs:                args.MemoryIDs,
		TopN:                     args.TopN,
		RerankCandidatesCount:    args.RerankCandidatesCount,
		TopK:                     args.TopK,
		KeywordsSimilarityWeight: args.KeywordsSimilarityWeight,
		SimilarityThreshold:      args.SimilarityThreshold,
		AllowDenseFallback:       new(false),
		RerankID:                 args.RerankID,
		CrossLanguages:           append([]string(nil), args.CrossLanguages...),
		Highlight:                highlightEnabled(args.Highlight),
		MetaDataFilter:           maps.Clone(args.MetaDataFilter),
		RetrievalFrom:            args.RetrievalFrom,
		UserID:                   args.UserID,
		TenantID:                 canvasTenantID(ctx),
	}

	var chunks []RetrievalChunk
	if args.RetrievalFrom == "memory" {
		chunks, err = GetMemoryRetrievalService().Search(ctx, dao.DB, searchReq)
	} else {
		chunks, err = GetRetrievalService().Search(ctx, dao.DB, searchReq)
	}
	if err != nil {
		return stubJSON(retrievalResult{
			Stub:  true,
			Error: err.Error(),
		}), err
	}
	common.Debug("agent retrieval tool: search result",
		zap.Int("chunks_count", len(chunks)),
	)
	// Map the chunks into the result envelope. The retrievalResult
	// type carries the eino-tool envelope shape (chunkPayload, not
	// RetrievalChunk), so we translate.
	payload := make([]chunkPayload, 0, len(chunks))
	for _, c := range chunks {
		payload = append(payload, chunkPayload{
			ID:         c.ID,
			Content:    c.Content,
			DocumentID: c.DocumentID,
			Score:      c.Score,
			Highlight:  c.Highlight,
		})
	}
	formalizedContent := renderChunks(chunks, args.Query)
	if args.RetrievalFrom == "memory" {
		formalizedContent = renderMemoryChunks(chunks)
	}
	if len(chunks) == 0 {
		formalizedContent = args.EmptyResponse
	}
	out := retrievalResult{FormalizedContent: formalizedContent, Chunks: payload}
	// Record chunks into canvas state so the Agent's post-stream
	// citation grounding call can read them. The recording is
	// best-effort — when the canvas state is not
	// attached (e.g. unit tests), we skip silently.
	if state, sErr := runtime.GetStateFromContext(ctx); sErr == nil && state != nil && len(chunks) > 0 && args.RetrievalFrom == "dataset" {
		state.SetRetrievalReferences(referenceChunksFromRetrieval(chunks), referenceDocAggsFromRetrieval(chunks))
	}
	result, err := stubJSONWithErr(out)
	if err != nil {
		return "", err
	}
	return result, nil
}

func (r *RetrievalTool) mergeDefaults(args retrievalArgs) retrievalArgs {
	if len(args.DatasetIDs) == 0 && len(args.KBIDs) != 0 {
		args.DatasetIDs = append([]string(nil), args.KBIDs...)
	}
	if len(args.DatasetIDs) == 0 && len(r.defaults.DatasetIDs) != 0 {
		args.DatasetIDs = append([]string(nil), r.defaults.DatasetIDs...)
	}
	if len(args.MemoryIDs) == 0 && len(r.defaults.MemoryIDs) != 0 {
		args.MemoryIDs = append([]string(nil), r.defaults.MemoryIDs...)
	}
	if args.TopN <= 0 {
		args.TopN = r.defaults.TopN
	}
	if args.RerankCandidatesCount <= 0 {
		args.RerankCandidatesCount = r.defaults.RerankCandidatesCount
	}
	if args.TopK <= 0 {
		args.TopK = r.defaults.TopK
	}
	if args.KeywordsSimilarityWeight == nil {
		args.KeywordsSimilarityWeight = r.defaults.KeywordsSimilarityWeight
	}
	if args.SimilarityThreshold == nil {
		args.SimilarityThreshold = r.defaults.SimilarityThreshold
	}
	if args.EmptyResponse == "" {
		args.EmptyResponse = r.defaults.EmptyResponse
	}
	if args.UserID == "" {
		args.UserID = r.defaults.UserID
	}
	if args.RerankID == "" {
		args.RerankID = r.defaults.RerankID
	}
	if len(args.CrossLanguages) == 0 && len(r.defaults.CrossLanguages) != 0 {
		args.CrossLanguages = append([]string(nil), r.defaults.CrossLanguages...)
	}
	if args.MetaDataFilter == nil && r.defaults.MetaDataFilter != nil {
		args.MetaDataFilter = maps.Clone(r.defaults.MetaDataFilter)
	}
	if args.RetrievalFrom == "" {
		args.RetrievalFrom = r.defaults.RetrievalFrom
	}
	if args.RetrievalFrom == "" && len(args.DatasetIDs) > 0 {
		args.RetrievalFrom = "dataset"
	}
	if args.RetrievalFrom == "" && len(args.MemoryIDs) > 0 {
		args.RetrievalFrom = "memory"
	}
	if args.Highlight == nil {
		args.Highlight = r.defaults.Highlight
	}
	return args
}

func highlightEnabled(value *bool) bool {
	return value != nil && *value
}

func resolveRetrievalQuery(ctx context.Context, query string) (string, error) {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return query, nil
	}
	resolved, err := runtime.ResolveTemplateAuto(query, state)
	if err != nil {
		return "", fmt.Errorf("retrieval: resolve query variables: %w", err)
	}
	return resolved, nil
}

// resolveRetrievalUserID resolves the memory user_id filter. A variable
// reference — `{sys.user_id}` template or bare `sys.*` / `env.*` /
// `component@param` form — is looked up in the canvas state; anything else
// is a literal user id and passes through.
//
// Resolution rules:
//
//   - bare ref forms are resolved too, so a canvas storing `sys.user_id`
//     unbraced still filters per user; as a corollary, a literal user id
//     that collides with a live state variable name is substituted (RAGFlow
//     user ids are UUID-like and never look like refs);
//   - an unset bare `sys.*` / `env.*` ref resolves to "" (no user filter)
//     instead of the literal ref string, which could never match a real user
//     id and would silently empty the result. Bare `component@param` refs
//     keep the literal fallback because an "@" in the value is ambiguous
//     with an email-style literal user id.
func resolveRetrievalUserID(ctx context.Context, userID string) (string, error) {
	trimmed := strings.TrimSpace(userID)
	if trimmed == "" {
		return "", nil
	}
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return trimmed, nil
	}
	if strings.ContainsAny(trimmed, "{}") {
		resolved, err := runtime.ResolveTemplateAuto(trimmed, state)
		if err != nil {
			return "", fmt.Errorf("retrieval: resolve user_id variable: %w", err)
		}
		return strings.TrimSpace(resolved), nil
	}
	if value, getErr := state.GetVar(trimmed); getErr == nil && value != nil {
		if text, ok := value.(string); ok {
			return text, nil
		}
		return fmt.Sprintf("%v", value), nil
	}
	if strings.HasPrefix(trimmed, "sys.") || strings.HasPrefix(trimmed, "env.") {
		// An unset sys./env. ref cannot be a literal user id; treat it as
		// "no user filter" per the RetrievalRequest.UserID contract.
		return "", nil
	}
	return trimmed, nil
}

// IsDatasetVariable reports whether a dataset selection entry has the form of a
// canvas variable reference.
func IsDatasetVariable(entry string) bool {
	return strings.Contains(entry, "@") || strings.HasPrefix(entry, "sys.") || strings.HasPrefix(entry, "env.") ||
		entry == "item" || entry == "index"
}

type datasetEntriesKey struct{}

// WithDatasetEntries records the selection entry, as the user or the model wrote
// it, behind each resolved dataset. Errors name the entry, so that they do not
// show the value of a variable to the model or in the chat.
func WithDatasetEntries(ctx context.Context, entries map[string]string) context.Context {
	if len(entries) == 0 {
		return ctx
	}
	return context.WithValue(ctx, datasetEntriesKey{}, entries)
}

// datasetEntry returns the selection entry that a dataset ID or name came from.
func datasetEntry(ctx context.Context, dataset string) string {
	if ctx == nil {
		return dataset
	}
	entries, _ := ctx.Value(datasetEntriesKey{}).(map[string]string)
	if entry, ok := entries[dataset]; ok {
		return entry
	}
	return dataset
}

// datasetEntryError keeps the cause of an error whose message was rewritten.
type datasetEntryError struct {
	message string
	cause   error
}

func (e *datasetEntryError) Error() string { return e.message }

func (e *datasetEntryError) Unwrap() error { return e.cause }

// NameDatasetEntries makes the message of err name the selection entry behind
// each dataset ID. Lower layers can put an ID anywhere in an error, such as in
// the name of a table.
func NameDatasetEntries(err error, entries map[string]string) error {
	if err == nil {
		return nil
	}
	replacements := make([]string, 0, 2*len(entries))
	for id, entry := range entries {
		replacements = append(replacements, id, entry)
	}
	message := strings.NewReplacer(replacements...).Replace(err.Error())
	if message == err.Error() {
		return err
	}
	return &datasetEntryError{message: message, cause: err}
}

// ResolveDatasetVariable returns the IDs of the datasets that a variable holds
// by ID or name, or none when it is blank.
func ResolveDatasetVariable(ctx context.Context, db *gorm.DB, ref string) ([]string, error) {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil {
		return nil, err
	}
	held, err := datasetVariableValue(state, ref)
	if err != nil {
		return nil, err
	}
	if held = compactStrings(held); len(held) == 0 {
		return nil, nil
	}
	entries := make(map[string]string, len(held))
	for _, dataset := range held {
		entries[dataset] = ref
	}
	ctx = WithDatasetEntries(ctx, entries)
	adapter := &NLPRetrievalAdapter{kbDAO: dao.NewKnowledgebaseDAO()}
	datasets, err := adapter.resolveDatasets(ctx, db, RetrievalRequest{DatasetIDs: held, TenantID: canvasTenantID(ctx)})
	if err != nil {
		return nil, err
	}
	return datasets.kbIDs, nil
}

// resolveDatasetArgs replaces the variables in the dataset selection of args, and
// records in the returned context which entry each dataset came from. A memory
// search does not use the selection, so it is left alone.
func resolveDatasetArgs(ctx context.Context, args *retrievalArgs) (context.Context, error) {
	if args.RetrievalFrom != "dataset" {
		return ctx, nil
	}
	if len(args.DatasetIDs) == 0 {
		return ctx, fmt.Errorf("retrieval: dataset_ids is required")
	}
	datasetIDs, entries, err := resolveRetrievalDatasetIDs(ctx, args.DatasetIDs)
	if err != nil {
		return ctx, err
	}
	args.DatasetIDs = datasetIDs
	return WithDatasetEntries(ctx, entries), nil
}

// resolveRetrievalDatasetIDs replaces the variables in a dataset selection with
// what they hold, and returns the variable that each of those values came from.
func resolveRetrievalDatasetIDs(ctx context.Context, datasetIDs []string) ([]string, map[string]string, error) {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return compactStrings(datasetIDs), nil, nil
	}
	resolved := make([]string, 0, len(datasetIDs))
	entries := map[string]string{}
	for _, datasetID := range datasetIDs {
		isVariable := strings.Contains(datasetID, "@")
		if !isVariable && dao.DB != nil && IsDatasetVariable(datasetID) {
			// The tool also accepts dataset names, and a name can look like a variable.
			_, err := dao.NewKnowledgebaseDAO().GetByName(ctx, dao.DB, strings.TrimSpace(datasetID), canvasTenantID(ctx))
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil, fmt.Errorf("retrieval: resolve dataset %q by name: %w", datasetID, err)
			}
			isVariable = err != nil
		}
		if !isVariable {
			resolved = append(resolved, datasetID)
			continue
		}
		held, err := datasetVariableValue(state, datasetID)
		if err != nil {
			return nil, nil, err
		}
		for _, dataset := range compactStrings(held) {
			resolved = append(resolved, dataset)
			entries[dataset] = datasetID
		}
	}
	return compactStrings(resolved), entries, nil
}

func datasetVariableValue(state *runtime.CanvasState, ref string) ([]string, error) {
	value, err := state.GetVar(ref)
	if err != nil {
		return nil, fmt.Errorf("retrieval: resolve dataset variable %q: %w", ref, err)
	}
	if value == nil {
		return nil, fmt.Errorf("retrieval: dataset variable %q is empty", ref)
	}
	switch typed := value.(type) {
	case string:
		return []string{typed}, nil
	case []string:
		return typed, nil
	case []any:
		held := make([]string, 0, len(typed))
		for _, item := range typed {
			text, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("retrieval: dataset variable %q contains non-string value", ref)
			}
			held = append(held, text)
		}
		return held, nil
	default:
		return nil, fmt.Errorf("retrieval: dataset variable %q must be a string or string list", ref)
	}
}

func resolveRetrievalFilter(ctx context.Context, filter map[string]any) (map[string]any, error) {
	if filter == nil {
		return nil, nil
	}
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return maps.Clone(filter), nil
	}
	resolved, err := resolveRetrievalValue(filter, state)
	if err != nil {
		return nil, err
	}
	result, ok := resolved.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("retrieval: metadata filter must be an object")
	}
	return result, nil
}

func resolveRetrievalValue(value any, state *runtime.CanvasState) (any, error) {
	switch typed := value.(type) {
	case string:
		resolved, err := runtime.ResolveTemplateAuto(typed, state)
		if err != nil {
			return nil, fmt.Errorf("retrieval: resolve metadata filter value: %w", err)
		}
		return resolved, nil
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			resolved, err := resolveRetrievalValue(item, state)
			if err != nil {
				return nil, err
			}
			result[key] = resolved
		}
		return result, nil
	case []any:
		result := make([]any, len(typed))
		for index, item := range typed {
			resolved, err := resolveRetrievalValue(item, state)
			if err != nil {
				return nil, err
			}
			result[index] = resolved
		}
		return result, nil
	default:
		return value, nil
	}
}

// renderChunks concatenates the retrieved chunks into a human-
// readable content string, prefixing each chunk with its `[ID:...]` header
// and, when it is known, the name of its document.
func renderChunks(chunks []RetrievalChunk, query string) string {
	var sb strings.Builder
	lineBreaks := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")
	for _, c := range chunks {
		fmt.Fprintf(&sb, "[ID:%s] ", c.ID)
		if c.DocumentName != "" {
			fmt.Fprintf(&sb, "Title: %s\n", lineBreaks.Replace(c.DocumentName))
		}
		fmt.Fprintf(&sb, "%s\n", c.Content+c.ImageEvidence)
	}
	return sb.String()
}

func renderMemoryChunks(chunks []RetrievalChunk) string {
	var builder strings.Builder
	for index, chunk := range chunks {
		if index > 0 {
			builder.WriteByte('\n')
		}
		builder.WriteString(chunk.Content)
	}
	return builder.String()
}

func referenceChunksFromRetrieval(chunks []RetrievalChunk) []map[string]any {
	out := make([]map[string]any, 0, len(chunks))
	for idx, c := range chunks {
		id := c.ID
		if id == "" {
			id = fmt.Sprint(idx)
		}
		chunk := map[string]any{
			"id":                  id,
			"chunk_id":            c.ID,
			"content":             c.Content,
			"content_with_weight": c.Content,
			"document_id":         c.DocumentID,
			"doc_id":              c.DocumentID,
			"document_name":       c.DocumentName,
			"docnm_kwd":           c.DocumentName,
			"dataset_id":          c.DatasetID,
			"kb_id":               c.DatasetID,
			"image_id":            c.ImageID,
			"img_id":              c.ImageID,
			"similarity":          c.Score,
			"term_similarity":     c.TermSimilarity,
			"vector_similarity":   c.VectorSimilarity,
		}
		if len(c.ImageRefs) > 0 {
			chunk["image_refs"] = c.ImageRefs
		}
		if c.URL != "" {
			chunk["url"] = c.URL
			chunk["document_url"] = c.URL
		}
		if c.Positions != nil {
			chunk["positions"] = c.Positions
			chunk["position_int"] = c.Positions
		}
		out = append(out, chunk)
	}
	return out
}

func referenceDocAggsFromRetrieval(chunks []RetrievalChunk) []map[string]any {
	byDocID := make(map[string]map[string]any)
	order := make([]string, 0, len(chunks))
	for _, c := range chunks {
		if c.DocumentID == "" && c.DocumentName == "" {
			continue
		}
		key := c.DocumentID
		if key == "" {
			key = c.DocumentName
		}
		agg, exists := byDocID[key]
		if !exists {
			agg = map[string]any{
				"count":    0,
				"doc_id":   c.DocumentID,
				"doc_name": c.DocumentName,
			}
			if c.URL != "" {
				agg["url"] = c.URL
			}
			byDocID[key] = agg
			order = append(order, key)
		}
		agg["count"] = agg["count"].(int) + 1
	}

	out := make([]map[string]any, 0, len(order))
	for _, key := range order {
		out = append(out, byDocID[key])
	}
	return out
}

// stubJSONWithErr is the (string, error) variant for call sites
// that need to propagate marshal failures.
func stubJSONWithErr(r retrievalResult) (string, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return "", fmt.Errorf("retrieval: marshal result: %w", err)
	}
	return string(b), nil
}

// stubJSON marshals the result and returns it as a string. Marshaling
// failures are converted to a plain string error so the model can still
// surface something to the user.
func stubJSON(r retrievalResult) string {
	b, err := json.Marshal(r)
	if err != nil {
		return fmt.Sprintf(`{"_ERROR":"retrieval: marshal stub result: %s","stub":true}`, err)
	}
	return string(b)
}

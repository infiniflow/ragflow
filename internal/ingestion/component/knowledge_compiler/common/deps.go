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

package common

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	appcommon "ragflow/internal/common"
	"ragflow/internal/ingestion/component/progress"
)

// DefaultLLMContextLength is the fallback chat-model context window (tokens)
// used for per-cluster text truncation when the model's real max length is
// unknown (e.g. in tests). Mirrors default llm_model.max_length
const DefaultLLMContextLength = 8192

// ChatRequest is the minimal surface a variant needs to dispatch one LLM call.
type ChatRequest struct {
	LLMID        string
	SystemPrompt string
	UserPrompt   string
	JSONMode     bool
	// These fields are per-call defaults. Run-level ChatSettings override them
	// when the caller explicitly enables a setting in the compiler node.
	Temperature      *float64
	TopP             *float64
	PresencePenalty  *float64
	FrequencyPenalty *float64
	MaxTokens        *int
	// Thinking explicitly controls reasoning when non-nil. DisableThinking is a
	// call-site default retained for compiler steps that must avoid reasoning;
	// an explicit Thinking setting takes precedence.
	Thinking        *bool
	DisableThinking bool
	APIKey          string
	BaseURL         string
	// DisableRetry tells the production ChatInvoker that the caller owns
	// transient-error retries (GenJSON is such a caller). It is internal
	// plumbing and is not part of the user-facing model request.
	DisableRetry bool
	// JSONArray marks callers whose JSON reply may be a top-level array
	// (GenJSONOrArray). It is internal cache-validation plumbing.
	JSONArray bool
}

// ChatSettings are caller-provided LLM overrides for every request in one
// knowledge-compilation run. Nil values leave each call site's defaults intact;
// ThinkingSet distinguishes an explicit "default" choice from no setting.
type ChatSettings struct {
	Temperature      *float64
	TopP             *float64
	PresencePenalty  *float64
	FrequencyPenalty *float64
	MaxTokens        *int
	Thinking         *bool
	ThinkingSet      bool
}

type chatSettingsInvoker struct {
	next     ChatInvoker
	settings ChatSettings
}

// WithChatSettings applies explicit run-level settings over each compiler
// call's defaults while preserving fields the caller did not configure.
func WithChatSettings(next ChatInvoker, settings ChatSettings) ChatInvoker {
	settingsEmpty := settings.Temperature == nil && settings.TopP == nil && settings.PresencePenalty == nil && settings.FrequencyPenalty == nil && settings.MaxTokens == nil && !settings.ThinkingSet
	if next == nil || settingsEmpty {
		return next
	}
	return chatSettingsInvoker{next: next, settings: settings}
}

func (c chatSettingsInvoker) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	if c.settings.Temperature != nil {
		req.Temperature = c.settings.Temperature
	}
	if c.settings.TopP != nil {
		req.TopP = c.settings.TopP
	}
	if c.settings.PresencePenalty != nil {
		req.PresencePenalty = c.settings.PresencePenalty
	}
	if c.settings.FrequencyPenalty != nil {
		req.FrequencyPenalty = c.settings.FrequencyPenalty
	}
	if c.settings.MaxTokens != nil {
		req.MaxTokens = c.settings.MaxTokens
	}
	if c.settings.ThinkingSet {
		req.Thinking = c.settings.Thinking
		req.DisableThinking = false
	}
	return c.next.Chat(ctx, req)
}

// ChatResponse holds the LLM's text answer.
type ChatResponse struct {
	Content string
}

// ChatInvoker dispatches a single LLM chat call. The production path routes
// through internal/entity/models (same factory as other ingestion components);
// tests inject a canned responder.
type ChatInvoker interface {
	Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error)
}

// Embedder wraps a text embedding model. Encode returns one vector per input.
type Embedder interface {
	Encode(ctx context.Context, texts []string) ([][]float32, error)
	Dimensions() int
}

// ProvenanceEmbedder is an optional extension of Embedder implemented by
// adapters that can attest both the concrete serving model ID (excluding
// failover group references) and the exact accepted input text for each
// returned vector (after any over-limit retry trimming).
type ProvenanceEmbedder interface {
	EncodeWithProvenance(ctx context.Context, texts []string) (vectors [][]float32, acceptedTexts []string, modelID string, err error)
}

// EncodeWithProvenance encodes texts and returns verified provenance only when
// the embedder explicitly attests it. Embedders that do not implement
// ProvenanceEmbedder return empty provenance so downstream callers fail closed.
func EncodeWithProvenance(ctx context.Context, embed Embedder, texts []string) ([][]float32, []string, string, error) {
	if pe, ok := embed.(ProvenanceEmbedder); ok {
		return pe.EncodeWithProvenance(ctx, texts)
	}
	vecs, err := embed.Encode(ctx, texts)
	return vecs, nil, "", err
}

// AssignProductEmbeddings attaches vectors (when provided) and attested
// embedding provenance to products by index. Provenance is stamped only when
// modelID, the product's vector, and acceptedTexts[i] are all non-empty.
func AssignProductEmbeddings(products []Product, vectors [][]float32, acceptedTexts []string, modelID string) {
	for i := range products {
		if i < len(vectors) {
			products[i].Vector = vectors[i]
		}
		if len(products[i].Vector) > 0 && modelID != "" && i < len(acceptedTexts) && acceptedTexts[i] != "" {
			products[i].EmbeddedModel = modelID
			products[i].EmbeddedText = acceptedTexts[i]
		}
	}
}

// FirstEmbeddingWithProvenance extracts the first vector and its attested
// model/text provenance from a single-text EncodeWithProvenance result.
func FirstEmbeddingWithProvenance(vectors [][]float32, acceptedTexts []string, modelID string) (vec []float32, embeddedModel, embeddedText string) {
	if len(vectors) == 0 {
		return nil, "", ""
	}
	vec = vectors[0]
	if len(vec) > 0 && modelID != "" && len(acceptedTexts) > 0 && acceptedTexts[0] != "" {
		return vec, modelID, acceptedTexts[0]
	}
	return vec, "", ""
}

// Tokenizer estimates token counts for budget packing.
type Tokenizer interface {
	NumTokens(text string) int
}

// HistoricalHit is one cross-run KNN candidate returned by HistoricalKNN.
type HistoricalHit struct {
	ID    string
	Score float64
}

// HistoricalKNN is the read-only ES KNN candidate lookup used by the wiki
// variant for cross-run dedup. nil in M1; wired in M5/M9.
type HistoricalKNN interface {
	TopKHistory(ctx context.Context, tenantID, datasetID, variant string, vec []float32, k int, threshold float64) ([]HistoricalHit, error)
}

// WikiPageCandidate is one existing wiki page returned from the backing store.
type WikiPageCandidate struct {
	ID          string
	Slug        string
	Title       string
	PageType    string
	Topic       string
	PlanGroup   string
	Summary     string
	EntityNames []string
	// RoutedEntityNames is populated only when the topic route LLM explicitly
	// returns a new membership set. An empty value means preserve the existing
	// membership for backward-compatible direct-match routing.
	RoutedEntityNames []string
	// RoutedTopic is the topic selected by the topic route LLM. Empty means
	// preserve the existing topic value.
	RoutedTopic    string
	RelatedKBPages []string
	Outlinks       []string
	SourceChunkIDs []string
	Score          float64
}

// WikiPageStore is the read-only storage seam the wiki variant uses to
// reconcile planned pages against existing dataset-level pages.
type WikiPageStore interface {
	FindSimilarPages(ctx context.Context, tenantID, datasetID string, queryVec []float32, k int) ([]WikiPageCandidate, error)
	GetPageBySlug(ctx context.Context, tenantID, datasetID, slug string) (*WikiPageCandidate, error)
}

// WikiPageCooccurrenceStore is an optional recall signal for topic routing.
// It returns pages whose source evidence contains one of the supplied chunks.
type WikiPageCooccurrenceStore interface {
	FindPagesBySourceChunks(ctx context.Context, tenantID, datasetID string, chunkIDs []string, k int) ([]WikiPageCandidate, error)
}

// WikiMapVersion identifies one immutable MAP extraction for a source chunk
// version. Key is a deterministic digest over the remaining identity fields;
// Payload is the variant-owned JSON representation of the extraction.
type WikiMapVersion struct {
	Key                 string
	TenantID            string
	DatasetID           string
	DocumentID          string
	ChunkID             string
	ContentHash         string
	TemplateFingerprint string
	LLMFingerprint      string
	Payload             []byte
}

// WikiMapVersionStore persists immutable, reusable Wiki MAP results. Removing
// or disabling a source chunk does not delete its historical versions; the
// dataset semantic compiler decides which versions are active.
type WikiMapVersionStore interface {
	GetWikiMapVersions(ctx context.Context, tenantID, datasetID string, keys []string) (map[string][]byte, error)
	PutWikiMapVersions(ctx context.Context, versions []WikiMapVersion) error
}

// WikiMapActiveState is the mutable pointer to the chunk/hash MAP versions and
// page plan used by the latest successful document Wiki compile. Payload is
// owned by the wiki variant so the storage layer remains schema-independent.
type WikiMapActiveState struct {
	Key        string
	TenantID   string
	DatasetID  string
	DocumentID string
	Payload    []byte
}

// WikiMapActiveStateStore persists the active MAP/plan snapshot separately
// from immutable WikiMapVersion history.
type WikiMapActiveStateStore interface {
	GetWikiMapActiveState(ctx context.Context, tenantID, datasetID, key string) ([]byte, error)
	PutWikiMapActiveState(ctx context.Context, state WikiMapActiveState) error
}

// RedisClient is injected only for the datasetnav variant (M8).
type RedisClient interface {
	// Minimal lock surface; full API added in M8.
}

// MapCheckpointStore persists successful MAP batches until a memory task can
// finish its ordered embedding and deduplication phases.
type MapCheckpointStore interface {
	Get(context.Context, string) (string, error)
	Set(context.Context, string, string, time.Duration) bool
}

type mapCheckpointContextKey struct{}

// WithMapCheckpointStore attaches a MAP checkpoint store to one run context
// without requiring the compiler's static wiring to know the caller's store.
func WithMapCheckpointStore(ctx context.Context, store MapCheckpointStore) context.Context {
	if ctx == nil || store == nil {
		return ctx
	}
	return context.WithValue(ctx, mapCheckpointContextKey{}, store)
}

// MapCheckpointStoreFromContext returns the run-scoped MAP checkpoint store.
func MapCheckpointStoreFromContext(ctx context.Context) MapCheckpointStore {
	if ctx == nil {
		return nil
	}
	store, _ := ctx.Value(mapCheckpointContextKey{}).(MapCheckpointStore)
	return store
}

// ErrConfigUnavailable marks compiler configuration/dependency resolution
// failures so callers can classify them as permanent.
var ErrConfigUnavailable = errors.New("knowledge_compiler: compile config unavailable")

// BatchSubmitter fans out independent compiler jobs on the shared worker
// pool. Production wiring supplies knowledge_compile.SubmitCompilerLLMJobs;
// nil falls back to bounded local concurrency so direct package use never
// silently serializes work.
type BatchSubmitter func(ctx context.Context, jobs []func() error) error

// RunBatches executes jobs with the configured submitter, or with a bounded
// local concurrent runner when none is injected. Permanent errors cancel
// queued work; transient provider errors let sibling jobs finish.
func RunBatches(ctx context.Context, submit BatchSubmitter, jobs []func() error) error {
	if len(jobs) == 0 {
		return nil
	}
	if submit != nil {
		return submit(ctx, jobs)
	}
	return runLocalBatches(ctx, jobs)
}

func runLocalBatches(ctx context.Context, jobs []func() error) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}
	if workers > len(jobs) {
		workers = len(jobs)
	}
	jobCh := make(chan func() error)
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	recordErr := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
		if !appcommon.IsTransientError(err) {
			cancel()
		}
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobCh {
				if runCtx.Err() != nil {
					continue
				}
				if err := job(); err != nil {
					recordErr(err)
				}
			}
		}()
	}
	for _, job := range jobs {
		select {
		case <-runCtx.Done():
			goto drain
		case jobCh <- job:
		}
	}
drain:
	close(jobCh)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// Deps bundles the runtime capabilities a variant needs. All fields are
// interfaces so tests inject stubs; production wiring lives in
// internal/ingestion/task.
type Deps struct {
	// Progress is the fraction budget allocated to this compilation template.
	Progress             progress.Window
	BatchSubmitter       BatchSubmitter
	MapCheckpoints       MapCheckpointStore
	MapCheckpointAttempt int
	Chat                 ChatInvoker
	Embed                Embedder
	Tokenizer            Tokenizer
	HistoricalKNN        HistoricalKNN // optional (wiki)
	WikiPages            WikiPageStore // optional (wiki)
	// WikiMapVersions requires BOTH TenantID and DatasetID on every access:
	// the DocStore-backed store keys its rows ragflow_<tenant_id>/<kb_id> and
	// fails loudly on an empty scope.
	WikiMapVersions WikiMapVersionStore // optional (wiki version cache)
	Redis           RedisClient         // optional (datasetnav)
	TenantID        string
	DatasetID       string
	// ModelContextLen is the chat model's context window in tokens
	// (content_length). Prompt-packing helpers use it to size input quotas.
	ModelContextLen int
	// ModelMaxOutput is the chat model's generation cap (max_output), the most
	// tokens one LLM response may emit. Cross-document merge judging packs many
	// pairs into a single call, so the caller must cap the batch by both the
	// input window (ModelContextLen) and this output cap; otherwise a large
	// candidate set can overflow the model's max_output and it returns a
	// truncated/non-JSON reply. Mirrors max_tokens generation config
	ModelMaxOutput int
}

// DepsResolver resolves the per-run Deps from the active task context and
// tenant/model references.
type DepsResolver func(ctx context.Context, tenantID, llmID, embeddingModel string) (Deps, error)

// DepsResolver / SetDepsResolver / ResolveDeps are the only injection seams the
// component exposes. The component is DB-independent: it compiles knowledge
// units into chunk-aligned docs (see conf/infinity_mapping.json) and returns
// them merged into the upstream chunk stream, so it owns the product schema but
// not the storage engine. Persistence (if any) is the caller's concern.

var (
	depsResolverMu sync.RWMutex
	depsResolver   DepsResolver
)

// SetDepsResolver installs the production (or test) DepsResolver. Tests call
// this to inject stubs; production wiring calls it from an init() in
// internal/ingestion/task.
func SetDepsResolver(r DepsResolver) {
	depsResolverMu.Lock()
	defer depsResolverMu.Unlock()
	depsResolver = r
}

// ResolveDeps resolves Deps via the installed resolver.
func ResolveDeps(ctx context.Context, tenantID, llmID, embeddingModel string) (Deps, error) {
	depsResolverMu.RLock()
	r := depsResolver
	depsResolverMu.RUnlock()
	if r == nil {
		return Deps{}, fmt.Errorf("knowledge_compiler: no DepsResolver registered (call common.SetDepsResolver in production wiring)")
	}
	return r(ctx, tenantID, llmID, embeddingModel)
}

// GroupResolver resolves compilation-template-group ids to the concrete
// compilation_template ids they contain. It is a DB-backed seam installed by
// production wiring in internal/ingestion/task; the knowledge_compiler package
// itself stays DB-independent. When a component is configured with
// compilation_template_group_id but no GroupResolver is installed, the
// component fails loudly instead of silently emitting rows that miss
// compilation_template_ids (a data-loss path).
type GroupResolver func(ctx context.Context, db *gorm.DB, tenantID string, groupIDs []string) ([]string, error)

var (
	groupResolverMu sync.RWMutex
	groupResolver   GroupResolver
)

// SetGroupResolver installs the production (or test) GroupResolver. Production
// wiring calls this from an init() in internal/ingestion/task; tests may inject
// a stub.
func SetGroupResolver(r GroupResolver) {
	groupResolverMu.Lock()
	defer groupResolverMu.Unlock()
	groupResolver = r
}

// ResolveGroupTemplateIDs resolves the given group ids to template ids via the
// installed resolver. Returns (nil, nil) when there are no group ids to
// resolve. Returns an error if group ids are requested but no resolver is
// installed, surfacing the misconfiguration instead of silently dropping the
// compilation_template_ids stamp.
func ResolveGroupTemplateIDs(ctx context.Context, db *gorm.DB, tenantID string, groupIDs []string) ([]string, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}
	groupResolverMu.RLock()
	r := groupResolver
	groupResolverMu.RUnlock()
	if r == nil {
		return nil, fmt.Errorf("knowledge_compiler: compilation_template_group_id provided but no GroupResolver installed (production wiring must call common.SetGroupResolver)")
	}
	return r(ctx, db, tenantID, groupIDs)
}

// TemplateResolver loads a single compilation template by id for the tenant.
type TemplateResolver func(ctx context.Context, db *gorm.DB, tenantID, templateID string) (TemplateInfo, error)

// TemplateInfo is a resolved compilation template: its id, the kind that
// selects the Go compiler variant (see KindToVariant), and its config blob (the
// template "content"). It is dependency-light so common can return it without
// importing entity/gorm — production wiring (internal/ingestion/task) converts
// the entity row into this shape.
type TemplateInfo struct {
	ID     string
	Kind   string
	Config map[string]any
	// Version is the published version Config was resolved from; 0 means nothing
	// has ever been published and the working config is in force. It is stamped
	// on every compiled row because an edit takes effect on publish, not on
	// save: rows outlive the version that wrote them, and without the stamp a
	// reader cannot tell "this assertion is stale" from "the model says this".
	Version int
}

var (
	templateResolverMu sync.RWMutex
	templateResolver   TemplateResolver
)

// SetTemplateResolver installs the production (or test) TemplateResolver.
// Production wiring calls this from an init() in internal/ingestion/task; tests
// may inject a stub.
func SetTemplateResolver(r TemplateResolver) {
	templateResolverMu.Lock()
	defer templateResolverMu.Unlock()
	templateResolver = r
}

// ResolveTemplate loads a single compilation template by id via the installed
// resolver. Returns an error when no resolver is installed (compilation_template_id
// provided but unwired) rather than silently compiling with no template config.
func ResolveTemplate(ctx context.Context, db *gorm.DB, tenantID, templateID string) (TemplateInfo, error) {
	templateResolverMu.RLock()
	r := templateResolver
	templateResolverMu.RUnlock()
	if r == nil {
		return TemplateInfo{}, fmt.Errorf("knowledge_compiler: compilation_template_id provided but no TemplateResolver installed (production wiring must call common.SetTemplateResolver)")
	}
	return r(ctx, db, tenantID, templateID)
}

// BuiltinCompilerResolver loads a compiler definition shipped with the product
// by its id. It is deliberately narrower than TemplateResolver: it takes no db
// and no tenant, because a built-in compiler must resolve to the same template
// for every tenant. A built-in id that also names a tenant's template row must
// not depend on which tenant happens to run the pipeline, otherwise the same
// saved canvas would compile differently per tenant.
type BuiltinCompilerResolver func(ctx context.Context, id string) (TemplateInfo, error)

var (
	builtinCompilerResolverMu sync.RWMutex
	builtinCompilerResolver   BuiltinCompilerResolver
)

// SetBuiltinCompilerResolver installs the production (or test)
// BuiltinCompilerResolver. Production wiring calls this from an init() in
// internal/ingestion/task; tests may inject a stub.
func SetBuiltinCompilerResolver(r BuiltinCompilerResolver) {
	builtinCompilerResolverMu.Lock()
	defer builtinCompilerResolverMu.Unlock()
	builtinCompilerResolver = r
}

// ResolveBuiltinCompiler resolves a built-in compiler id to its template
// definition. Returns an error when no resolver is installed (a
// builtin_compiler_id was provided but the wiring is missing) rather than
// falling through to the tenant table, so a misconfigured deployment fails
// loudly instead of silently compiling from a possibly unrelated template.
func ResolveBuiltinCompiler(ctx context.Context, id string) (TemplateInfo, error) {
	builtinCompilerResolverMu.RLock()
	r := builtinCompilerResolver
	builtinCompilerResolverMu.RUnlock()
	if r == nil {
		return TemplateInfo{}, fmt.Errorf("knowledge_compiler: builtin_compiler_id provided but no BuiltinCompilerResolver installed (production wiring must call common.SetBuiltinCompilerResolver)")
	}
	info, err := r(ctx, id)
	if err != nil {
		return TemplateInfo{}, err
	}
	if strings.TrimSpace(info.ID) == "" {
		info.ID = id
	}
	return info, nil
}

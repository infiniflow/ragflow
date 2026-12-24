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

package datasetartifact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync/atomic"

	"go.uber.org/zap"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/service/nav"
	"ragflow/internal/tokenizer"
)

// Compile keyword constants used by the knowledge-compilation artifacts stored
// in the document engine.
const (
	CompileKwdWikiPage     = "wiki_page"
	CompileKwdWikiEntity   = "wiki_entity"
	CompileKwdWikiRelation = "wiki_relation"
	CompileKwdWikiAlter    = "wiki_alter"
	CompileKwdSkill        = "skill"
	CompileKwdSkillAll     = "skill_all"
	CompileKwdDatasetNav   = "dataset_nav"
	defaultWikiGraphTopN   = 512
	maxWikiGraphTopN       = 1024
)

// DatasetArtifactService reads knowledge-compilation artifacts (wiki pages,
// graphs, structures, navigation, skills) from the document engine.
type DatasetArtifactService struct {
	// docEngine, when set, overrides the global engine returned by engine.Get()
	// for compiled-search calls. Tests inject a fake here; production leaves it
	// nil and falls back to the global engine.
	docEngine engine.DocEngine
}

// NewDatasetArtifactService creates a DatasetArtifactService.
func NewDatasetArtifactService() *DatasetArtifactService {
	return &DatasetArtifactService{}
}

// NewWithEngine builds the service over an engine the caller already holds.
// Production goes through NewDatasetArtifactService; the integration tests open
// their own store and need to hand it in.
func NewWithEngine(docEngine engine.DocEngine) *DatasetArtifactService {
	return &DatasetArtifactService{docEngine: docEngine}
}

// WikiIndexName returns the tenant document index name.
func WikiIndexName(tenantID string) string {
	return fmt.Sprintf("ragflow_%s", tenantID)
}

// searchCompiled runs a filtered search over the tenant's document index for
// the given dataset, returning the matching chunks.
func (s *DatasetArtifactService) searchCompiled(ctx context.Context, tenantID, datasetID string, filter map[string]interface{}, selectFields []string, offset, limit int, orderBy *types.OrderByExpr) ([]map[string]interface{}, int64, error) {
	return s.searchCompiledWithMatch(ctx, tenantID, datasetID, filter, selectFields, offset, limit, orderBy, nil)
}

func (s *DatasetArtifactService) searchCompiledWithMatch(ctx context.Context, tenantID, datasetID string, filter map[string]interface{}, selectFields []string, offset, limit int, orderBy *types.OrderByExpr, matchExprs []interface{}) ([]map[string]interface{}, int64, error) {
	docEngine := s.compiledSearchEngine()
	if docEngine == nil {
		return nil, 0, fmt.Errorf("document engine is not initialized")
	}
	// Copy caller filters first, then pin the dataset scope so kb_id always wins
	// even if a caller passes its own kb_id.
	merged := make(map[string]interface{}, len(filter)+1)
	for k, v := range filter {
		merged[k] = v
	}
	merged["kb_id"] = []string{datasetID}
	res, err := docEngine.Search(ctx, &types.SearchRequest{
		IndexNames:   []string{WikiIndexName(tenantID)},
		KbIDs:        []string{datasetID},
		Offset:       offset,
		Limit:        limit,
		SelectFields: selectFields,
		Filter:       merged,
		OrderBy:      orderBy,
		MatchExprs:   matchExprs,
	})
	if err != nil {
		return nil, 0, err
	}
	if res == nil {
		return nil, 0, nil
	}
	return res.Chunks, res.Total, nil
}

func (s *DatasetArtifactService) compiledSearchEngine() engine.DocEngine {
	// Read the optional injected engine only when the receiver is non-nil so
	// that callers passing a nil *DatasetArtifactService (which the wiki-graph
	// error-path tests rely on) keep getting a clean error instead of a nil
	// dereference.
	if s != nil && s.docEngine != nil {
		return s.docEngine
	}
	return engine.Get()
}

// walkCompiled visits every row a compiled read matches, one page at a time.
//
// It is the read for callers that need each row - folding a page set, replaying a
// version - and not the one for a caller that only wants to know which pages
// exist: that caller should let the engine count instead of reading every body.
//
// The dataset scope is pinned the way searchCompiled pins it: kb_id wins even if a
// caller passes its own. pageSize is the hint per request; engine.WalkRows keeps
// going until the result is read out, so a page the engine caps below the hint is
// not the end.
func (s *DatasetArtifactService) walkCompiled(ctx context.Context, tenantID, datasetID string, filter map[string]interface{}, selectFields []string, pageSize int, visit func(page []map[string]interface{}) error) error {
	merged := make(map[string]interface{}, len(filter)+1)
	for k, v := range filter {
		merged[k] = v
	}
	merged["kb_id"] = []string{datasetID}
	return engine.WalkRows(ctx, s.compiledSearchEngine(), &types.SearchRequest{
		IndexNames:   []string{WikiIndexName(tenantID)},
		KbIDs:        []string{datasetID},
		SelectFields: selectFields,
		Filter:       merged,
		Limit:        pageSize,
	}, visit)
}

// intValue coerces an engine field value into an int, tolerating the numeric
// types a document engine may decode a number as (float64, int, int64,
// json.Number) as well as a string form and a list-valued form (first element
// wins). It returns 0 for anything else.
func intValue(v interface{}) int {
	if v == nil {
		return 0
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case int32:
		return int(n)
	case float64:
		return int(n)
	case float32:
		return int(n)
	case json.Number:
		if iv, err := n.Int64(); err == nil {
			return int(iv)
		}
		if fv, err := n.Float64(); err == nil {
			return int(fv)
		}
	case string:
		var iv int
		if _, err := fmt.Sscanf(n, "%d", &iv); err == nil {
			return iv
		}
	case []interface{}:
		if len(n) > 0 {
			return intValue(n[0])
		}
	}
	return 0
}

// HasWiki reports whether the dataset has any compiled wiki artifact.
func (s *DatasetArtifactService) HasWiki(ctx context.Context, tenantID, datasetID string) (bool, error) {
	_, total, err := s.searchCompiled(ctx, tenantID, datasetID,
		map[string]interface{}{"type_kwd": []string{CompileKwdWikiPage}}, nil, 0, 1, nil)
	if err != nil {
		return false, err
	}
	return total > 0, nil
}

// HasWikiWithSourceAccess checks whether any merged Wiki page is readable.
func (s *DatasetArtifactService) HasWikiWithSourceAccess(ctx context.Context, tenantID, datasetID string, canAccess func([][]string) ([]bool, error)) (bool, error) {
	req := types.ChunkGroupRequest{
		IndexName: WikiIndexName(tenantID),
		DatasetID: datasetID,
		Fields:    []string{"source_doc_ids"},
		Filter:    map[string]any{"type_kwd": []string{CompileKwdWikiPage}, "available_int": 1},
	}
	return s.hasReadableSourceGroup(ctx, req, canAccess)
}

// HasSkill reports whether the dataset has any compiled skill artifact.
func (s *DatasetArtifactService) HasSkill(ctx context.Context, tenantID, datasetID string) (bool, error) {
	_, total, err := s.searchCompiled(ctx, tenantID, datasetID,
		map[string]interface{}{"compile_kwd": []string{CompileKwdSkillAll}}, nil, 0, 1, nil)
	if err != nil {
		return false, err
	}
	return total > 0, nil
}

// HasSkillWithSourceAccess checks whether any skill has a readable source group.
func (s *DatasetArtifactService) HasSkillWithSourceAccess(ctx context.Context, tenantID, datasetID string, canAccess func([][]string) ([]bool, error)) (bool, error) {
	return s.hasReadableSourceGroup(ctx, skillSourceGroupRequest(tenantID, datasetID, ""), canAccess)
}

// WikiPageItem is a single wiki page summary returned by ListWikiPages.
type WikiPageItem struct {
	Slug         string   `json:"slug"`
	Title        string   `json:"title"`
	PageType     string   `json:"page_type"`
	Topic        string   `json:"topic"`
	Summary      string   `json:"summary"`
	SourceDocIDs []string `json:"-"`
}

// wikiPageSelectFields are the engine fields ListWikiPages reads.
var wikiPageSelectFields = []string{"slug_kwd", "title_kwd", "page_type_kwd", "compile_kwd", "entity_type_kwd", "type_kwd", "topic_kwd", "outlinks_int", "summary_with_weight", "source_doc_ids"}

// wikiPageOrderBy ranks wiki pages by connectivity then title.
func wikiPageOrderBy() *types.OrderByExpr {
	return (&types.OrderByExpr{}).Desc("outlinks_int").Asc("title_kwd")
}

// ListWikiPages lists wiki pages for a dataset with optional page_type/topic/
// keywords filters and pagination. keywords is a case-insensitive substring
// match over title/slug/summary.
func (s *DatasetArtifactService) ListWikiPages(ctx context.Context, tenantID, datasetID, pageType, topic, keywords string, page, pageSize int) ([]WikiPageItem, int64, error) {
	// Only surface the merged dataset-level pages (available_int=1). Each unique
	// (page_type, slug) can also have a per-document source row (available_int=0);
	// without this filter the same entity/concept would appear once per source doc.
	filter := map[string]interface{}{
		"type_kwd":      []string{CompileKwdWikiPage},
		"available_int": 1, // merged dataset-level rows only (see engine available_int handling)
	}
	if pageType != "" {
		filter["or"] = []map[string]interface{}{
			{"entity_type_kwd": []string{pageType}},
			{"page_type_kwd": []string{pageType}},
		}
	}
	if topic != "" {
		filter["topic_kwd"] = []string{kccommon.NormalizeWikiTopicPath(topic)}
	}
	offset := (page - 1) * pageSize
	if keywords == "" {
		chunks, total, err := s.searchCompiled(ctx, tenantID, datasetID, filter,
			wikiPageSelectFields, offset, pageSize, wikiPageOrderBy())
		if err != nil {
			return nil, 0, err
		}
		return wikiPageItemsFromChunks(chunks), total, nil
	}
	// Wiki list search is intentionally metadata-based (substring over
	// title/slug/summary): those fields exist on every row and behave the same
	// across document-store backends, unlike full-text token fields. The engine
	// has no cross-field substring filter, so scan the filtered rows in
	// batches, match in memory, then apply the requested page slice — exactly
	// what Python list_wiki_pages does for keywords.
	kw := strings.ToLower(keywords)
	matched := make([]WikiPageItem, 0)
	const batchSize = 1000
	for scanOffset := 0; ; scanOffset += batchSize {
		batch, _, err := s.searchCompiled(ctx, tenantID, datasetID, filter,
			wikiPageSelectFields, scanOffset, batchSize, wikiPageOrderBy())
		if err != nil {
			return nil, 0, err
		}
		if len(batch) == 0 {
			break
		}
		for _, item := range wikiPageItemsFromChunks(batch) {
			if wikiPageItemMatchesKeyword(item, kw) {
				matched = append(matched, item)
			}
		}
		if len(batch) < batchSize {
			break
		}
	}
	total := int64(len(matched))
	if offset >= len(matched) {
		return []WikiPageItem{}, total, nil
	}
	end := offset + pageSize
	if end > len(matched) {
		end = len(matched)
	}
	return matched[offset:end], total, nil
}

// ListWikiPagesWithSourceAccess filters merged pages by all of their source
// documents before applying pagination. The access callback receives each
// engine batch's source-document lists and returns one visibility result per
// page. A page with no source documents is hidden when a callback is supplied.
func (s *DatasetArtifactService) ListWikiPagesWithSourceAccess(ctx context.Context, tenantID, datasetID, pageType, topic, keywords string, page, pageSize int, canAccess func([][]string) ([]bool, error)) ([]WikiPageItem, int64, error) {
	if canAccess == nil {
		return s.ListWikiPages(ctx, tenantID, datasetID, pageType, topic, keywords, page, pageSize)
	}
	filter := map[string]interface{}{"type_kwd": []string{CompileKwdWikiPage}, "available_int": 1}
	if pageType != "" {
		filter["or"] = []map[string]interface{}{
			{"entity_type_kwd": []string{pageType}},
			{"page_type_kwd": []string{pageType}},
		}
	}
	if topic != "" {
		filter["topic_kwd"] = []string{kccommon.NormalizeWikiTopicPath(topic)}
	}
	kw := strings.ToLower(keywords)
	matched := make([]WikiPageItem, 0)
	const batchSize = 1000
	for offset := 0; ; offset += batchSize {
		chunks, total, err := s.searchCompiled(ctx, tenantID, datasetID, filter, wikiPageSelectFields, offset, batchSize, wikiPageOrderBy())
		if err != nil {
			return nil, 0, err
		}
		if len(chunks) == 0 {
			break
		}
		items := wikiPageItemsFromChunks(chunks)
		sourceIDs := make([][]string, len(items))
		for i := range items {
			sourceIDs[i] = items[i].SourceDocIDs
		}
		visible, err := canAccess(sourceIDs)
		if err != nil {
			return nil, 0, err
		}
		for i, item := range items {
			if i >= len(visible) || !visible[i] {
				continue
			}
			if keywords == "" || wikiPageItemMatchesKeyword(item, kw) {
				matched = append(matched, item)
			}
		}
		if int64(offset+len(chunks)) >= total {
			break
		}
	}
	total := int64(len(matched))
	offset := (page - 1) * pageSize
	if offset < 0 || offset >= len(matched) {
		return []WikiPageItem{}, total, nil
	}
	end := offset + pageSize
	if end > len(matched) {
		end = len(matched)
	}
	return matched[offset:end], total, nil
}

// wikiPageItemsFromChunks maps engine rows to wiki page summaries.
func wikiPageItemsFromChunks(chunks []map[string]interface{}) []WikiPageItem {
	items := make([]WikiPageItem, 0, len(chunks))
	for _, c := range chunks {
		items = append(items, wikiPageItemFromChunk(c))
	}
	return items
}

func wikiPageItemFromChunk(c map[string]interface{}) WikiPageItem {
	pageType := types.WikiPageCategory(c)
	// slug_kwd is stored as the full "<page_type>/<slug>" form (Python
	// contract); expose the bare slug to the frontend so it can be placed in
	// a single URL path segment (gin :slug does not match '/').
	bareSlug := common.FirstEngineString(c["slug_kwd"])
	if pageType != "" {
		bareSlug = strings.TrimPrefix(bareSlug, pageType+"/")
	}
	return WikiPageItem{
		Slug:         bareSlug,
		Title:        common.FirstEngineString(c["title_kwd"]),
		PageType:     pageType,
		Topic:        kccommon.NormalizeWikiTopicPath(common.FirstEngineString(c["topic_kwd"])),
		Summary:      common.FirstEngineString(c["summary_with_weight"]),
		SourceDocIDs: toStringSlice(c["source_doc_ids"]),
	}
}

// wikiPageItemMatchesKeyword reports whether the lowercased keyword occurs in
// the page title, slug or summary.
func wikiPageItemMatchesKeyword(item WikiPageItem, lowerKeyword string) bool {
	return containsFold(item.Title, lowerKeyword) ||
		containsFold(item.Slug, lowerKeyword) ||
		containsFold(item.Summary, lowerKeyword)
}

// containsFold reports whether lowerKeyword (already lowercased) occurs in s,
// case-insensitively.
func containsFold(s, lowerKeyword string) bool {
	return strings.Contains(strings.ToLower(s), lowerKeyword)
}

// WikiPageDetail is the full wiki page payload. The content field is exposed as
// content_md_rendered to match the frontend IArtifactPage contract, which
// renders the page's Markdown body directly.
type WikiPageDetail struct {
	Slug           string   `json:"slug"`
	Title          string   `json:"title"`
	PageType       string   `json:"page_type"`
	Topic          string   `json:"topic"`
	ContentMd      string   `json:"content_md_rendered"`
	Summary        string   `json:"summary"`
	EntityNames    []string `json:"entity_names"`
	Outlinks       []string `json:"outlinks"`
	RelatedKbPages []string `json:"related_kb_pages"`
	SourceChunkIDs []string `json:"source_chunk_ids"`
	SourceDocIDs   []string `json:"source_doc_ids"`
	// Vector is the vector the body was last written with. It stays out of the
	// response (`json:"-"`): the version recorded for an edit saves it beside the
	// body, and no client has a use for it.
	Vector  []float64 `json:"-"`
	CanEdit bool      `json:"can_edit"`
}

// GetWikiPage returns a single wiki page by page_type and slug.
func (s *DatasetArtifactService) GetWikiPage(ctx context.Context, tenantID, datasetID, pageType, slug string) (*WikiPageDetail, error) {
	// slug_kwd is stored as the full "<page_type>/<slug>" form while
	// ListWikiPages returns the bare slug. Reconstruct the full form
	// deterministically so the filter matches the stored value exactly.
	slugKwd := pageType + "/" + slug
	filter := map[string]interface{}{
		"type_kwd":      []string{CompileKwdWikiPage},
		"slug_kwd":      []string{slugKwd},
		"available_int": 1, // merged dataset-level page, not the per-doc source row
	}
	chunks, _, err := s.searchCompiled(ctx, tenantID, datasetID, filter,
		[]string{"id", "slug_kwd", "title_kwd", "page_type_kwd", "compile_kwd", "entity_type_kwd", "type_kwd", "topic_kwd",
			"content_with_weight", "summary_with_weight", "entity_names_kwd", "outlinks_kwd",
			"related_kb_pages_kwd", "source_chunk_ids", "source_doc_ids"},
		0, 1, nil)
	if err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return nil, nil
	}
	c := chunks[0]
	content, err := loadWikiPageBody(ctx, engine.Get(), WikiIndexName(tenantID), datasetID, c)
	if err != nil {
		return nil, err
	}
	// slug_kwd is the full "<page_type>/<slug>" form; expose the bare slug so a
	// client can pass it straight back to GetWikiPage/UpdateWikiPage without the
	// "<page_type>/" prefix being doubled (matches ListWikiPages).
	detailPageType := types.WikiPageCategory(c)
	detailSlug := common.FirstEngineString(c["slug_kwd"])
	if detailPageType != "" {
		detailSlug = strings.TrimPrefix(detailSlug, detailPageType+"/")
	}
	detail := &WikiPageDetail{
		Slug:           detailSlug,
		Title:          common.FirstEngineString(c["title_kwd"]),
		PageType:       detailPageType,
		Topic:          kccommon.NormalizeWikiTopicPath(common.FirstEngineString(c["topic_kwd"])),
		ContentMd:      content,
		Summary:        common.FirstEngineString(c["summary_with_weight"]),
		EntityNames:    toStringSlice(c["entity_names_kwd"]),
		Outlinks:       toStringSlice(c["outlinks_kwd"]),
		RelatedKbPages: toStringSlice(c["related_kb_pages_kwd"]),
		SourceChunkIDs: toStringSlice(c["source_chunk_ids"]),
		SourceDocIDs:   toStringSlice(c["source_doc_ids"]),
	}
	return detail, nil
}

func loadWikiPageBody(ctx context.Context, docEngine engine.DocEngine, indexName, datasetID string, row map[string]interface{}) (string, error) {
	if content := types.WikiPageContent(row); content != "" {
		return content, nil
	}
	raw, err := docEngine.GetChunk(ctx, indexName, common.FirstEngineString(row["id"]), []string{datasetID})
	if err != nil {
		return "", err
	}
	stored, _ := raw.(map[string]interface{})
	return types.WikiPageContent(stored), nil
}

// UpdateWikiPage performs a partial field update of a wiki page's content,
// title and outlinks through the document engine, then returns the refreshed
// page.
//
// A content change re-embeds the page: the merged row is KNN-matched by the
// compile pass, so its vector has to describe the body being written (see
// wikiPageEmbedding).
func (s *DatasetArtifactService) UpdateWikiPage(ctx context.Context, tenantID, datasetID, pageType, slug, contentMd, title string, outlinks []string) (*WikiPageDetail, error) {
	docEngine := s.compiledSearchEngine()
	if docEngine == nil {
		return nil, fmt.Errorf("document engine is not initialized")
	}
	// Python contract: slug_kwd is stored as "page_type/slug"; reconstruct it
	// deterministically from the bare slug (see GetWikiPage).
	slugKwd := pageType + "/" + slug
	filter := map[string]interface{}{
		"type_kwd":      []string{CompileKwdWikiPage},
		"slug_kwd":      []string{slugKwd},
		"available_int": 1, // merged dataset-level page only
	}
	chunks, _, err := s.searchCompiled(ctx, tenantID, datasetID, filter, []string{"id"}, 0, 1, nil)
	if err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return nil, nil
	}
	id, ok := chunks[0]["id"].(string)
	if !ok || id == "" {
		return nil, fmt.Errorf("wiki page chunk has no id")
	}
	// The body and the vector that describes it move in the same write. The compile
	// pass KNN-matches new wiki products against this page's vector (see
	// wikiPageEmbedding), so a page whose text changed under a vector that still
	// describes the old text is merged against the topic it no longer has. The
	// embedding runs before the engine is touched, so a provider failure refuses the
	// edit instead of storing a body and a vector that disagree.
	update := map[string]interface{}{}
	var written []float64
	if contentMd != "" {
		field, vector, err := wikiPageEmbedding(ctx, tenantID, datasetID, contentMd)
		if err != nil {
			return nil, err
		}
		update["content_with_weight"] = contentMd
		if field != "" {
			update[field] = vector
			written = vector
		}
	}
	if title != "" {
		update["title_kwd"] = title
	}
	if len(outlinks) > 0 {
		update["outlinks_kwd"] = outlinks
	}
	if len(update) > 0 {
		if err := populateWikiPageLexicalFields(ctx, docEngine, tenantID, datasetID, id, update); err != nil {
			return nil, err
		}
		cond := map[string]interface{}{"id": id, "kb_id": datasetID}
		if err := docEngine.UpdateChunks(ctx, cond, update, WikiIndexName(tenantID), datasetID); err != nil {
			return nil, err
		}
	}
	detail, err := s.GetWikiPage(ctx, tenantID, datasetID, pageType, slug)
	if err != nil {
		return nil, err
	}
	if detail != nil {
		// Stays in memory: the caller records it beside the body in the page's own
		// version, so a later restore copies the vector instead of deriving one.
		detail.Vector = written
	}
	return detail, nil
}

// populateWikiPageLexicalFields keeps manual edits and version restores aligned
// with the merged compiler's lexical index.
func populateWikiPageLexicalFields(ctx context.Context, docEngine engine.DocEngine, tenantID, datasetID, id string, fields map[string]interface{}) error {
	if !kccommon.WikiPageUsesLexicalFields(docEngine) {
		return nil
	}
	_, hasTitle := fields["title_kwd"]
	_, hasContent := fields["content_with_weight"]
	var existing map[string]interface{}
	if id != "" && (!hasTitle || !hasContent) {
		raw, err := docEngine.GetChunk(ctx, WikiIndexName(tenantID), id, []string{datasetID})
		if err != nil {
			return err
		}
		var ok bool
		existing, ok = raw.(map[string]interface{})
		if !ok || existing == nil {
			return fmt.Errorf("%w: %s", types.ErrDocumentNotFound, id)
		}
	}
	sources := kccommon.WikiPageLexicalSources(fields, existing)
	if len(sources) == 0 {
		return nil
	}
	language := ""
	if dao.DB != nil {
		kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, dao.DB, datasetID)
		if err != nil {
			return err
		}
		if kb.Language != nil {
			language = *kb.Language
		}
	}
	return kccommon.PopulateWikiPageLexicalFields(tokenizer.New(language), fields, sources)
}

// restorableWikiPageFields are the page fields a restore writes back. They are
// the ones a snapshot carries and the engine indexes: taking the snapshot's own
// keys would also write back ids and hashes, which describe that moment's
// document rather than the page.
//
// The vector is not in this list because its column name carries the dimension
// (see copyWikiPageVector): a snapshot holds it under "q_<dim>_vec", the same way
// the row it describes does, and a restore copies it rather than deriving one.
var restorableWikiPageFields = []string{
	"content_with_weight",
	"title_kwd",
	"summary_with_weight",
	"topic_kwd",
	"entity_names_kwd",
	"entity_type_kwd",
	"outlinks_kwd",
	"related_kb_pages_kwd",
	"source_chunk_ids",
	"source_doc_ids",
	"compile_kwd",
	"plan_kwd",
	"scope_kwd",
}

// WikiPageIdentity names one wiki page: the page type and slug the engine keys it
// by. Together they form the page's slug_kwd.
type WikiPageIdentity struct {
	PageType string
	Slug     string
}

// Key is the identity as the engine stores it and as the page history keys it:
// the page type and the bare slug, with a "page_type/" prefix dropped when the
// slug already carries one.
func (i WikiPageIdentity) Key() string {
	if i.PageType == "" {
		return strings.TrimPrefix(i.Slug, "/")
	}
	return i.PageType + "/" + strings.TrimPrefix(i.Slug, i.PageType+"/")
}

// WikiPageState is one page as the engine holds it: the row to write over and the
// fields a restore compares before deciding whether to write at all.
type WikiPageState struct {
	ID      string
	Content string
	Title   string
	Summary string
	Topic   string
	// Outlinks is the page's link list rendered by canonicalWikiPageList, so it
	// compares by membership: the engine is free to return the same links in
	// another order.
	Outlinks string
}

// wikiPageStateFields are what that comparison reads: the body, the headers a page
// edit moves with it, and the links a page can be given without touching its body
// (UpdateWikiPage edits them on their own).
//
// slug_kwd is not a comparison field - it is the key the answer is stored under.
// Leaving it out of the projection reads every page as absent, and a restore
// answers an absent page by writing it back: the version's pages would be rebuilt
// on every restore instead of the ones that moved.
var wikiPageStateFields = []string{"id", "slug_kwd", "content_with_weight", "title_kwd", "summary_with_weight", "topic_kwd", "outlinks_kwd"}

// wikiPageExistenceFields is the cheap answer to "is the page still there": the
// row id and the key it is stored under, no bodies.
var wikiPageExistenceFields = []string{"id", "slug_kwd"}

// currentWikiPagesBatch bounds one search: a restore asks about every page the
// version holds, and a body comes back with each answer.
const currentWikiPagesBatch = 200

// wikiPageRows reads the engine rows of the given pages, one search per batch,
// selecting only the fields the caller asked for.
func (s *DatasetArtifactService) wikiPageRows(ctx context.Context, tenantID, datasetID string, pages []WikiPageIdentity, fields []string) ([]map[string]interface{}, error) {
	rows := make([]map[string]interface{}, 0, len(pages))
	for start := 0; start < len(pages); start += currentWikiPagesBatch {
		end := start + currentWikiPagesBatch
		if end > len(pages) {
			end = len(pages)
		}
		slugs := make([]string, 0, end-start)
		for _, page := range pages[start:end] {
			if page.PageType == "" || page.Slug == "" {
				continue
			}
			slugs = append(slugs, page.Key())
		}
		if len(slugs) == 0 {
			continue
		}
		// Read the batch until the engine reports it has been read out. A single
		// request capped at the number of identities would silently drop a page when
		// the batch matches more rows than that (a duplicate slug), and a dropped page
		// reads as one the engine lost - which the restore answers by rebuilding it.
		//
		// The batch is read in id order because offset paging needs a total order:
		// without one the engine may hand a row back twice and skip another between
		// requests, which drops a page the same way.
		for offset := 0; ; {
			chunks, total, err := s.searchCompiled(ctx, tenantID, datasetID, map[string]interface{}{
				"type_kwd":      []string{CompileKwdWikiPage},
				"slug_kwd":      slugs,
				"available_int": 1, // merged dataset-level page only
			}, fields, offset, len(slugs), (&types.OrderByExpr{}).AscStored("id"))
			if err != nil {
				return nil, err
			}
			rows = append(rows, chunks...)
			offset += len(chunks)
			if len(chunks) == 0 || int64(offset) >= total {
				break
			}
		}
	}
	return rows, nil
}

// CurrentWikiPages reads the pages the engine holds now, keyed by slug_kwd. A
// restore uses it to see which pages it actually has to write: restoring a version
// after editing a single page should move that page, not rewrite every other page
// in the dataset.
func (s *DatasetArtifactService) CurrentWikiPages(ctx context.Context, tenantID, datasetID string, pages []WikiPageIdentity) (map[string]WikiPageState, error) {
	rows, err := s.wikiPageRows(ctx, tenantID, datasetID, pages, wikiPageStateFields)
	if err != nil {
		return nil, err
	}
	state := make(map[string]WikiPageState, len(rows))
	for _, row := range rows {
		if key, pageState := wikiPageStateFromRow(row); key != "" {
			state[key] = pageState
		}
	}
	return state, nil
}

// wikiPageStateFromRow maps one merged engine row onto the page state a restore
// compares and replays, keyed by slug_kwd (empty when the row carries no slug).
func wikiPageStateFromRow(row map[string]interface{}) (string, WikiPageState) {
	key := common.FirstEngineString(row["slug_kwd"])
	if key == "" {
		return "", WikiPageState{}
	}
	return key, WikiPageState{
		ID:       common.FirstEngineString(row["id"]),
		Content:  common.FirstEngineString(row["content_with_weight"]),
		Title:    common.FirstEngineString(row["title_kwd"]),
		Summary:  common.FirstEngineString(row["summary_with_weight"]),
		Topic:    common.FirstEngineString(row["topic_kwd"]),
		Outlinks: canonicalWikiPageList(row["outlinks_kwd"]),
	}
}

// allWikiPagesBatch is how many merged pages AllWikiPageStates reads per request.
const allWikiPagesBatch = 1000

// AllWikiPageStates reads every merged wiki page the dataset holds now, keyed by
// slug_kwd.
//
// A restore uses it to find the pages a version never had. The replay only writes
// back what the version held, so a page compiled after the anchor has to be found
// and removed separately - otherwise "return to version N" leaves a page the
// dataset did not have at N, and the next restore that version is read against a
// page set that never existed.
func (s *DatasetArtifactService) AllWikiPageStates(ctx context.Context, tenantID, datasetID string) (map[string]WikiPageState, error) {
	state := make(map[string]WikiPageState)
	// Every merged page has to be visited, and the set can outgrow what an offset
	// scan may reach. The order the offset loop asked for was Asc("id"), which the
	// Elasticsearch path drops (the logical id is not sortable), so the paging had
	// no total order to rely on - a page handed back twice was harmless, one
	// skipped was read as a page the engine never held.
	if err := s.walkCompiled(ctx, tenantID, datasetID, map[string]interface{}{
		"type_kwd":      []string{CompileKwdWikiPage},
		"available_int": 1, // merged dataset-level pages only
	}, wikiPageStateFields, allWikiPagesBatch, func(rows []map[string]interface{}) error {
		for _, row := range rows {
			if key, pageState := wikiPageStateFromRow(row); key != "" {
				state[key] = pageState
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return state, nil
}

// deleteWikiPagesBatch is how many ids one delete request names. A dataset's page
// set is read without a bound, so the ids are sent in chunks rather than one query
// the engine may reject.
const deleteWikiPagesBatch = 500

// DeleteWikiPages removes the merged rows of the named engine ids and returns the
// ids it removed. A restore uses it to retract the pages a version never held;
// the per-document source rows (available_int=0) are left alone, because they are
// the compiler's input rather than the page the dataset shows.
//
// The answer is the ids, not a count: the caller records the removal in each
// page's own history, and a count would have to assume the deletion succeeded in
// input order - the one thing a partially failed batch cannot guarantee. A batch
// that fails is not named at all, so a page the engine may still hold gains no
// "removed" entry: a missing history entry is recoverable (the next restore
// rewrites the page), a false one is not.
func (s *DatasetArtifactService) DeleteWikiPages(ctx context.Context, tenantID, datasetID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	docEngine := engine.Get()
	if docEngine == nil {
		return nil, fmt.Errorf("document engine is not initialized")
	}
	deleted := make([]string, 0, len(ids))
	for start := 0; start < len(ids); start += deleteWikiPagesBatch {
		end := start + deleteWikiPagesBatch
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		cond := map[string]interface{}{"id": batch, "kb_id": datasetID}
		if _, err := docEngine.DeleteChunks(ctx, cond, WikiIndexName(tenantID), datasetID); err != nil {
			return deleted, err
		}
		deleted = append(deleted, batch...)
	}
	return deleted, nil
}

// ExistingWikiPages returns the ids of the pages the engine still holds, keyed by
// slug_kwd, reading nothing but the ids. A restore uses it to keep rebuilding the
// pages an index loss dropped, even when their history has not moved since the
// version it is putting back.
func (s *DatasetArtifactService) ExistingWikiPages(ctx context.Context, tenantID, datasetID string, pages []WikiPageIdentity) (map[string]string, error) {
	rows, err := s.wikiPageRows(ctx, tenantID, datasetID, pages, wikiPageExistenceFields)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]string, len(rows))
	for _, row := range rows {
		key := common.FirstEngineString(row["slug_kwd"])
		if key != "" {
			ids[key] = common.FirstEngineString(row["id"])
		}
	}
	return ids, nil
}

// HoldsPage reports whether the engine already holds the page a version describes
// as far as the comparison can tell: the body, the headers a page edit moves with
// it - title, summary and topic - and the page's links all equal. A page that
// differs in any of them is written back, because the restore has to put the
// version's page back.
//
// The rest of what a snapshot carries - entity names, related pages and the source
// ids - is written back with the page but not compared. Those fields are derived or
// cumulative: the compiler regenerates the names from the body on every run and
// unions the source ids across every contribution the page has, so a difference
// there does not mean the page moved - it means a later compile looked at the same
// page again. Comparing them would rewrite pages nothing moved, and each such
// rewrite would write the version's older lists back. A snapshot written before the
// history stored whole pages carries a body and nothing else; the headers it lacks
// are not compared either, because the restore does not write what it does not
// carry - counting them would rewrite that page on every restore without ever
// converging.
func (st WikiPageState) HoldsPage(snapshot map[string]interface{}) bool {
	return len(st.DifferingFields(snapshot)) == 0
}

// DifferingFields names the fields in which the engine's page disagrees with the
// snapshot, in the order the comparison reads them: the body, the three headers
// HoldsPage documents, then the links. A field the snapshot does not carry is
// skipped, so a body-only snapshot compares its body alone.
//
// A restore logs them: "the page was written back" is not actionable on its own,
// while "only its topic differed" names either a page edit the history never
// recorded or a snapshot the compiler stored in another shape than the engine's
// row - the two cases a reader can act on, and the two a bare count hides.
func (st WikiPageState) DifferingFields(snapshot map[string]interface{}) []string {
	var differing []string
	for _, field := range []struct {
		key  string
		held string
	}{
		{"content_with_weight", st.Content},
		{"title_kwd", st.Title},
		{"summary_with_weight", st.Summary},
		{"topic_kwd", st.Topic},
	} {
		value, carried := snapshot[field.key]
		if !carried {
			continue
		}
		if field.held != common.FirstEngineString(value) {
			differing = append(differing, field.key)
		}
	}
	// The links are a list, so they compare by membership: their order belongs to
	// the row that was written, and a page carrying the same links in another order
	// has not moved. They are compared at all because they move without the body -
	// UpdateWikiPage edits them on their own - and a restore that skipped such a
	// page would report success while leaving the newer links in place.
	if value, carried := snapshot["outlinks_kwd"]; carried {
		if st.Outlinks != canonicalWikiPageList(value) {
			differing = append(differing, "outlinks_kwd")
		}
	}
	return differing
}

// canonicalWikiPageList renders a page's list field so two sources compare by
// membership rather than by order: the engine returns a list in whatever order the
// row was written, and a difference in position is not a difference in the page.
func canonicalWikiPageList(value interface{}) string {
	var items []string
	switch typed := value.(type) {
	case string:
		if typed != "" {
			items = []string{typed}
		}
	case []string:
		items = typed
	case []interface{}:
		items = make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok && text != "" {
				items = append(items, text)
			}
		}
	}
	if len(items) == 0 {
		return ""
	}
	sorted := append([]string(nil), items...)
	sort.Strings(sorted)
	kept := sorted[:0]
	for i, item := range sorted {
		if i > 0 && item == sorted[i-1] {
			continue
		}
		kept = append(kept, item)
	}
	return strings.Join(kept, "\x00")
}

// RestoreWikiPage writes a page as a version recorded it: every field the snapshot
// carries, not only the body. A page whose summary and links still describe a later
// edit is not the page the version described, so the whole document moves together.
//
// The caller has already located the engine row through CurrentWikiPages: id names
// it, and an empty id rebuilds the page - a restore has to put back the pages the
// version had and not only fix the ones that survived, and the snapshot is the only
// thing that remembers them.
//
// The vector is copied when the snapshot carries one, so a restore that has it
// costs no model call and needs no grant on the dataset's provider. A snapshot
// taken before vectors were saved carries none, and deriving one is then the only
// way to keep the row off the vector of the body being replaced (see
// restoreWikiPageVector). derivation shares that answer across a run that restores
// many pages; nil asks every time.
//
// The fields actually written come back to the caller, which records them as the
// restored page's own version: a snapshot of the new version that left the vector
// out would lose it for every restore after this one.
func (s *DatasetArtifactService) RestoreWikiPage(ctx context.Context, tenantID, datasetID string, page WikiPageIdentity, id string, snapshot map[string]interface{}, derivation *WikiPageVectorDerivation) (map[string]interface{}, error) {
	docEngine := s.compiledSearchEngine()
	if docEngine == nil {
		return nil, fmt.Errorf("document engine is not initialized")
	}
	if len(snapshot) == 0 {
		return nil, nil
	}
	fields := wikiPageRestoreFields(page, snapshot)
	if err := populateWikiPageLexicalFields(ctx, docEngine, tenantID, datasetID, id, fields); err != nil {
		return nil, err
	}
	restoreWikiPageVector(ctx, tenantID, datasetID, page, fields, derivation)
	indexName := WikiIndexName(tenantID)

	if id != "" {
		cond := map[string]interface{}{"id": id, "kb_id": datasetID}
		if err := docEngine.UpdateChunks(ctx, cond, fields, indexName, datasetID); err != nil {
			return nil, err
		}
		return fields, nil
	}
	fields["id"] = common.GenerateUUID()
	fields["kb_id"] = datasetID
	fields["type_kwd"] = CompileKwdWikiPage
	// The rest of the row's identity, spelled the way the compiler writes a merged
	// page (see mergedChunkMap): doc_id names the dataset on a dataset-level row,
	// compile_kwd is the scope the compiled-artifact filters select on, and
	// scope_kwd is the dataset/document discriminator the clean paths read.
	//
	// doc_id is not decoration: the engine's bulk writer drops a document that has
	// no doc_id ("Skipping chunk without doc_id or id") and reports no error, so a
	// rebuilt page would be recorded in the history while nothing was written - and
	// the next restore would rebuild it again.
	fields["doc_id"] = datasetID
	fields["compile_kwd"] = compileKwdWiki
	fields["scope_kwd"] = "dataset"
	if _, err := docEngine.InsertChunks(ctx, []map[string]interface{}{fields}, indexName, datasetID, ""); err != nil {
		return nil, err
	}
	return fields, nil
}

// compileKwdWiki is the compile_kwd of every dataset-level wiki row (the compiler
// writes types.CanonicalCompilationKind("wiki")). A rebuilt page has to carry it:
// the compiled-artifact filters select a wiki page as "compile_kwd = wiki AND
// type_kwd = wiki_page", so a row without it is invisible to every later read.
const compileKwdWiki = "wiki"

// wikiPageRestoreFields is the engine document a restore writes: the snapshot's own
// fields plus the identity that keeps the page addressable.
func wikiPageRestoreFields(page WikiPageIdentity, snapshot map[string]interface{}) map[string]interface{} {
	fields := make(map[string]interface{}, len(restorableWikiPageFields)+4)
	for _, key := range restorableWikiPageFields {
		if value, ok := snapshot[key]; ok {
			fields[key] = value
		}
	}
	fields["slug_kwd"] = page.Key()
	fields["entity_type_kwd"] = page.PageType
	fields["available_int"] = 1
	copyWikiPageVector(fields, snapshot)
	return fields
}

// NormalizeWikiPageSnapshot is the page a version records for itself: the fields a
// restore reads back (restorableWikiPageFields) plus the vector column.
//
// RestoreWikiPage hands back the row it wrote, which also carries the engine's
// bookkeeping - row id, doc_id, kb_id, type_kwd, the availability flag. None of it
// describes the page, and its id names the row of the moment a page was rebuilt.
// Nothing restorable left means nil, and the caller keeps what it had.
func NormalizeWikiPageSnapshot(fields map[string]interface{}) map[string]interface{} {
	if len(fields) == 0 {
		return nil
	}
	normalized := make(map[string]interface{}, len(restorableWikiPageFields)+1)
	for _, key := range restorableWikiPageFields {
		if value, ok := fields[key]; ok && value != nil {
			normalized[key] = value
		}
	}
	copyWikiPageVector(normalized, fields)
	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

// WikiPageVectorDerivation is one restore's answer about deriving the page vectors
// its snapshots do not hold, shared from page to page.
//
// Snapshots recorded before vectors were saved carry none, and deriving one is a
// model call that can hang on a provider timeout. Once that call fails, the provider
// is down for the rest of this run; a dataset with no model will not grow one
// mid-restore either. The pages that follow then go back without a vector instead of
// each paying the same timeout. The zero value is ready to use, a nil pointer asks
// every time, and it is safe for concurrent use because a restore writes its pages a
// bounded handful at a time.
type WikiPageVectorDerivation struct {
	stop atomic.Bool
}

// stopped reports whether this restore has already given up deriving vectors.
func (d *WikiPageVectorDerivation) stopped() bool {
	return d != nil && d.stop.Load()
}

// giveUp records that the rest of this restore should not ask again.
func (d *WikiPageVectorDerivation) giveUp() {
	if d != nil {
		d.stop.Store(true)
	}
}

// restoreWikiPageVector fills the vector column a snapshot did not carry.
//
// A snapshot recorded before vectors were saved holds a body and nothing else. The
// row such a restore overwrites still carries the vector of the body it replaces, so
// writing the body alone leaves the page ranked by text it no longer has - for
// search, and for the compile pass, which matches new wiki products against these
// rows by q_<dim>_vec. Deriving one here puts the row's vector back on the text the
// restore wrote, and because the fields come back to the caller the version the
// restore records carries it too, so the chain stops losing it.
//
// Best-effort by design: a restore must not depend on the dataset's provider. A
// caller who cannot reach the model, or a dataset that has none, still restores the
// body - the page goes back without a vector and the log says so.
func restoreWikiPageVector(ctx context.Context, tenantID, datasetID string, page WikiPageIdentity, fields map[string]interface{}, derivation *WikiPageVectorDerivation) {
	if hasWikiPageVector(fields) {
		return
	}
	content, ok := fields["content_with_weight"].(string)
	if !ok || strings.TrimSpace(content) == "" {
		return
	}
	// One restore pays a broken provider once: after the first failure the pages
	// that follow go back without a vector rather than each waiting on the same
	// timeout, and the answer is not asked of every one of them either.
	if derivation.stopped() {
		return
	}
	field, vector, err := wikiPageEmbedding(ctx, tenantID, datasetID, content)
	if err != nil {
		derivation.giveUp()
		common.Warn("Wiki page restore: the snapshot carries no vector and one cannot be derived, the rest of this restore goes back without one",
			zap.String("dataset_id", datasetID),
			zap.String("slug", page.Key()),
			zap.Error(err))
		return
	}
	if field == "" {
		derivation.giveUp()
		common.Warn("Wiki page restore: the snapshot carries no vector and the dataset has no embedding model, the rest of this restore goes back without one",
			zap.String("dataset_id", datasetID),
			zap.String("slug", page.Key()))
		return
	}
	fields[field] = vector
}

// copyWikiPageVector moves the vector a snapshot holds into the row being
// written, under the column its dimension names.
//
// The snapshot carries the vector the row was written with (see
// wikiPageSnapshotOfProduct), so putting the page back is a copy: no model call,
// no permission on the dataset's provider, and the page ranks exactly as the
// version did. A snapshot taken before vectors were saved carries none, and the
// caller derives one for the restored body (restoreWikiPageVector).
//
// The dimension in the column name has to match the array it names; a mismatch
// is a malformed snapshot and is dropped rather than written to a column the
// engine would then compare against vectors of another size.
func copyWikiPageVector(fields map[string]interface{}, snapshot map[string]interface{}) {
	for key, value := range snapshot {
		dim, ok := common.VectorColumnDim(key)
		if !ok {
			continue
		}
		vector, ok := snapshotVector(value, dim)
		if !ok {
			continue
		}
		fields[key] = vector
	}
}

// snapshotVector reads a stored vector, accepting what a JSON snapshot decodes
// to as well as the slice the writer builds in memory.
func snapshotVector(value interface{}, dim int) ([]float64, bool) {
	switch vector := value.(type) {
	case []float64:
		if len(vector) != dim {
			return nil, false
		}
		return vector, true
	case []interface{}:
		if len(vector) != dim {
			return nil, false
		}
		out := make([]float64, len(vector))
		for i, item := range vector {
			number, ok := item.(float64)
			if !ok {
				return nil, false
			}
			out[i] = number
		}
		return out, true
	}
	return nil, false
}

// hasWikiPageVector reports whether a rebuilt row carries a vector column.
func hasWikiPageVector(fields map[string]interface{}) bool {
	for key := range fields {
		if _, ok := common.VectorColumnDim(key); ok {
			return true
		}
	}
	return false
}

// WikiTopicItem is a single topic entry returned by ListWikiTopics.
type WikiTopicItem struct {
	Topic     string `json:"topic"`
	Title     string `json:"title"`
	Slug      string `json:"slug"`
	PageCount int    `json:"page_count"`
}

// ListWikiTopics aggregates materialized Wiki topic paths for a dataset. Topic
// is the complete path and Title is its leaf segment; the frontend may derive a
// navigation tree by splitting Topic on '/'. keywords keeps only topics whose
// own path matches or that hold a concept/entity page matching by
// title/slug/summary, mirroring Python list_wiki_topics.
func (s *DatasetArtifactService) ListWikiTopics(ctx context.Context, tenantID, datasetID, keywords string) ([]WikiTopicItem, int64, error) {
	topics := make(map[string]WikiTopicItem)
	req := wikiTopicGroupRequest(tenantID, datasetID, []string{"topic_kwd"})
	req.GroupByMember = true
	err := engine.VisitChunkGroups(ctx, s.compiledSearchEngine(), req, 0, func(group types.ChunkGroup) error {
		addWikiTopicGroup(topics, group)
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	items := sortedWikiTopicItems(topics)
	if keywords != "" {
		// The topic tree must survive searching by a page that lives under a
		// topic (e.g. "Daisy" under "General"), so topics also match when any
		// of their concept/entity pages matches the keyword.
		pageTopics, err := s.wikiTopicsWithKeywordPages(ctx, tenantID, datasetID, strings.ToLower(keywords))
		if err != nil {
			return nil, 0, err
		}
		items = filterWikiTopicItemsByKeyword(items, strings.ToLower(keywords), pageTopics)
	}
	return items, int64(len(items)), nil
}

// ListWikiTopicsWithSourceAccess groups pages by topic and their complete list
// of sources, so each group's page count can use one permission decision.
func (s *DatasetArtifactService) ListWikiTopicsWithSourceAccess(ctx context.Context, tenantID, datasetID string, canAccess func([][]string) ([]bool, error)) ([]WikiTopicItem, error) {
	req := wikiTopicGroupRequest(tenantID, datasetID, []string{"topic_kwd", "source_doc_ids"})
	req.ScalarFields = []string{"topic_kwd"}
	topics := make(map[string]WikiTopicItem)
	if err := s.visitReadableSourceGroups(ctx, req, canAccess, func(group types.ChunkGroup) error {
		addWikiTopicGroup(topics, group)
		return nil
	}); err != nil {
		return nil, err
	}
	return sortedWikiTopicItems(topics), nil
}

// SearchWikiTopicsWithSourceAccess keeps the full count of readable pages for
// each topic matched by its label or the text of one of its readable pages.
func (s *DatasetArtifactService) SearchWikiTopicsWithSourceAccess(ctx context.Context, tenantID, datasetID, keyword string, canAccess func([][]string) ([]bool, error)) ([]WikiTopicItem, error) {
	items, err := s.ListWikiTopicsWithSourceAccess(ctx, tenantID, datasetID, canAccess)
	if err != nil || keyword == "" {
		return items, err
	}
	lowerKeyword := strings.ToLower(keyword)
	pending := make(map[string]string)
	for _, item := range items {
		if !wikiTopicItemMatchesKeyword(item, lowerKeyword) {
			pending[strings.ToLower(item.Topic)] = item.Topic
		}
	}
	if len(pending) == 0 {
		return items, nil
	}

	// Full-text matches do not implement the substring check over the displayed
	// title, slug or summary. Retain only the topics with readable matching pages.
	req := wikiTopicGroupRequest(tenantID, datasetID, nil)
	fields := []string{"topic_kwd", "title_kwd", "slug_kwd", "summary_with_weight", "source_doc_ids", "compile_kwd", "entity_type_kwd", "page_type_kwd"}
	matched := make(map[string]bool)
	err = s.walkCompiled(ctx, tenantID, datasetID, req.Filter, fields, 1000, func(rows []map[string]any) error {
		var keys []string
		var sources [][]string
		for _, row := range rows {
			item := wikiPageItemFromChunk(row)
			key := strings.ToLower(item.Topic)
			if pending[key] != "" && wikiPageItemMatchesKeyword(item, lowerKeyword) {
				keys = append(keys, key)
				sources = append(sources, item.SourceDocIDs)
			}
		}
		if len(keys) == 0 {
			return nil
		}
		visible, err := canAccess(sources)
		if err != nil {
			return err
		}
		for i, key := range keys {
			if topic := pending[key]; topic != "" && i < len(visible) && visible[i] {
				matched[topic] = true
				delete(pending, key)
			}
		}
		if len(pending) == 0 {
			return types.ErrStopWalk
		}
		return nil
	})
	if err != nil && !errors.Is(err, types.ErrStopWalk) {
		return nil, err
	}
	return filterWikiTopicItemsByKeyword(items, lowerKeyword, matched), nil
}

func (s *DatasetArtifactService) hasReadableSourceGroup(ctx context.Context, req types.ChunkGroupRequest, canAccess func([][]string) ([]bool, error)) (bool, error) {
	found := false
	err := s.visitReadableSourceGroups(ctx, req, canAccess, func(types.ChunkGroup) error {
		found = true
		return types.ErrStopWalk
	})
	if found && errors.Is(err, types.ErrStopWalk) {
		return true, nil
	}
	return found, err
}

func (s *DatasetArtifactService) visitReadableSourceGroups(ctx context.Context, req types.ChunkGroupRequest, canAccess func([][]string) ([]bool, error), visit types.ChunkGroupVisitor) error {
	if canAccess == nil {
		return fmt.Errorf("artifact source access check is required")
	}
	const batchSize = 256
	batch := make([]types.ChunkGroup, 0, batchSize)
	sources := make([][]string, 0, batchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		visible, err := canAccess(sources)
		if err != nil {
			return err
		}
		for i, group := range batch {
			if i < len(visible) && visible[i] {
				if err := visit(group); err != nil {
					return err
				}
			}
		}
		clear(batch)
		clear(sources)
		batch = batch[:0]
		sources = sources[:0]
		return nil
	}
	if err := engine.VisitChunkGroups(ctx, s.compiledSearchEngine(), req, 0, func(group types.ChunkGroup) error {
		batch = append(batch, group)
		sources = append(sources, toStringSlice(group.Fields["source_doc_ids"]))
		if len(batch) == batchSize {
			return flush()
		}
		return nil
	}); err != nil {
		return err
	}
	return flush()
}

func wikiTopicGroupRequest(tenantID, datasetID string, fields []string) types.ChunkGroupRequest {
	return types.ChunkGroupRequest{
		IndexName: WikiIndexName(tenantID),
		DatasetID: datasetID,
		Fields:    fields,
		Filter: map[string]any{
			"type_kwd": []string{CompileKwdWikiPage},
			"or": []map[string]any{
				{"entity_type_kwd": []string{"concept", "entity", "topic"}},
				{"page_type_kwd": []string{"concept", "entity", "topic"}},
			},
			"available_int": 1, // count only merged pages
		},
	}
}

func sortedWikiTopicItems(topics map[string]WikiTopicItem) []WikiTopicItem {
	items := slices.AppendSeq(make([]WikiTopicItem, 0, len(topics)), maps.Values(topics))
	// Sort topics by a deterministic rule. Plain UTF-8 byte order is chaotic for
	// CJK (it sorts by Unicode code point, unrelated to pinyin/stroke). We use a
	// CLDR-based collator (golang.org/x/text/collate) with the Chinese locale,
	// which orders Chinese by pinyin and handles Latin/digits/other scripts
	// correctly, case-insensitively, without assuming topics are all-Chinese.
	sort.Slice(items, func(i, j int) bool {
		return wikiTopicCollator.CompareString(items[i].Topic, items[j].Topic) < 0
	})
	return items
}

// wikiTopicsWithKeywordPages scans the dataset's concept/entity wiki pages and
// returns the normalized topic paths of the pages whose title, slug or summary
// contains the keyword.
func (s *DatasetArtifactService) wikiTopicsWithKeywordPages(ctx context.Context, tenantID, datasetID, lowerKeyword string) (map[string]bool, error) {
	filter := map[string]interface{}{
		"type_kwd": []string{CompileKwdWikiPage},
		"or": []map[string]interface{}{
			{"entity_type_kwd": []string{"concept", "entity"}},
			{"page_type_kwd": []string{"concept", "entity"}},
		},
	}
	fields := []string{"topic_kwd", "title_kwd", "slug_kwd", "summary_with_weight"}
	matching := make(map[string]bool)
	err := s.walkCompiled(ctx, tenantID, datasetID, filter, fields, 1000, func(batch []map[string]any) error {
		for _, c := range batch {
			topic := kccommon.NormalizeWikiTopicPath(common.FirstEngineString(c["topic_kwd"]))
			if topic == "" {
				continue
			}
			if containsFold(common.FirstEngineString(c["title_kwd"]), lowerKeyword) ||
				containsFold(common.FirstEngineString(c["slug_kwd"]), lowerKeyword) ||
				containsFold(common.FirstEngineString(c["summary_with_weight"]), lowerKeyword) {
				matching[topic] = true
			}
		}
		return nil
	})
	return matching, err
}

// filterWikiTopicItemsByKeyword keeps topics whose path or leaf title contains
// the keyword, plus topics listed in pageMatched (topics holding a matching
// page).
func filterWikiTopicItemsByKeyword(items []WikiTopicItem, lowerKeyword string, pageMatched map[string]bool) []WikiTopicItem {
	filtered := make([]WikiTopicItem, 0, len(items))
	for _, item := range items {
		if pageMatched[item.Topic] || wikiTopicItemMatchesKeyword(item, lowerKeyword) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

// wikiTopicItemMatchesKeyword reports whether the lowercased keyword occurs in
// the topic path or its leaf title.
func wikiTopicItemMatchesKeyword(item WikiTopicItem, lowerKeyword string) bool {
	return containsFold(item.Topic, lowerKeyword) || containsFold(item.Title, lowerKeyword)
}

func addWikiTopicGroup(topics map[string]WikiTopicItem, group types.ChunkGroup) {
	topic := kccommon.NormalizeWikiTopicPath(common.FirstEngineString(group.Fields["topic_kwd"]))
	if topic == "" {
		return
	}
	key := strings.ToLower(topic)
	item, ok := topics[key]
	if !ok {
		item = WikiTopicItem{Topic: topic, Title: kccommon.WikiTopicLeaf(topic), Slug: topic}
	}
	item.PageCount += int(group.Count)
	topics[key] = item
}

// wikiTopicCollator is a process-wide collator for wiki topics. language.Chinese
// selects the CLDR zh collation (pinyin-based for Han), while Latin/digits and
// other scripts sort naturally, case-insensitively. It is safe for concurrent
// use after construction.
var wikiTopicCollator = collate.New(language.Chinese)

// WikiGraph is the entity/relation graph for a dataset's wiki artifacts.
type WikiGraph struct {
	Entities          []WikiGraphEntity   `json:"entities"`
	Relations         []WikiGraphRelation `json:"relations"`
	TotalEntities     int                 `json:"total_entities"`
	TotalRelations    int                 `json:"total_relations"`
	ReturnedEntities  int                 `json:"returned_entities"`
	ReturnedRelations int                 `json:"returned_relations"`
}

// WikiGraphEntity is a single wiki graph entity.
type WikiGraphEntity struct {
	Slug           string   `json:"slug"`
	Name           string   `json:"name"`
	Aliases        []string `json:"aliases"`
	Description    string   `json:"description"`
	Type           string   `json:"type"`
	Weight         int      `json:"weight"`
	SourceChunkIDs []string `json:"source_chunk_ids"`
	SourceDocIDs   []string `json:"-"`
}

// WikiGraphRelation is a single wiki graph relation.
type WikiGraphRelation struct {
	From         string   `json:"from"`
	To           string   `json:"to"`
	SourceDocIDs []string `json:"-"`
}

// GetWikiGraph returns an incremental wiki graph slice for a dataset. keywords
// seeds the overview with BM25 entity matches; topN overrides the entity cap.
func (s *DatasetArtifactService) GetWikiGraph(ctx context.Context, tenantID, datasetID, keywords string, topN *int) (*WikiGraph, error) {
	entityFilter := map[string]interface{}{"type_kwd": []string{CompileKwdWikiEntity}, "available_int": 1}
	relationFilter := map[string]interface{}{"type_kwd": []string{CompileKwdWikiRelation}, "available_int": 1}
	_, totalEntities, err := s.searchCompiled(ctx, tenantID, datasetID, entityFilter, []string{"id"}, 0, 1, nil)
	if err != nil {
		return nil, err
	}
	_, totalRelations, err := s.searchCompiled(ctx, tenantID, datasetID, relationFilter, []string{"id"}, 0, 1, nil)
	if err != nil {
		return nil, err
	}

	limit := defaultWikiGraphTopN
	if topN != nil {
		limit = *topN
		if limit < 1 {
			limit = 1
		}
		if limit > maxWikiGraphTopN {
			limit = maxWikiGraphTopN
		}
	}

	keywords = strings.TrimSpace(keywords)
	var matchExprs []interface{}
	var orderBy *types.OrderByExpr
	if keywords != "" {
		// The token columns (title_tks / content_ltks / *_sm_ltks) are
		// whitespace-analyzed and hold RAGFlow's pre-tokenized tokens
		// (space-joined). ES analyzes the query with the whitespace analyzer too,
		// so a raw multi-token keyword (e.g. "桃园三结义") never equals a stored
		// token and silently matches nothing. Tokenize the query like the other
		// lexical callers (see navKeywordExpressions); the raw input stays on
		// original_query for engines that analyze the query themselves. The
		// entity rows are tokenized in the dataset language, so the query is too.
		kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, dao.DB, datasetID)
		if err != nil {
			return nil, err
		}
		kbLanguage := ""
		if kb.Language != nil {
			kbLanguage = *kb.Language
		}
		originalQuery := keywords
		if tokenized, err := tokenizer.New(kbLanguage).Tokenize(keywords); err == nil && tokenized != "" {
			keywords = tokenized
		}
		matchExprs = []interface{}{&types.MatchTextExpr{
			Fields:       []string{"title_tks^10", "title_sm_tks^5", "content_ltks^2", "content_sm_ltks"},
			MatchingText: keywords,
			TopN:         limit,
			ExtraOptions: map[string]interface{}{"original_query": originalQuery},
		}}
	} else {
		orderBy = (&types.OrderByExpr{}).Desc("weight_int")
	}
	entityChunks, _, err := s.searchCompiledWithMatch(ctx, tenantID, datasetID, entityFilter,
		[]string{"id", "slug_kwd", "title_kwd", "entity_type_kwd", "weight_int", "source_chunk_ids", "source_doc_ids", "content_with_weight"},
		0, limit, orderBy, matchExprs)
	if err != nil {
		return nil, err
	}
	fromKwds := wikiEntitySlugs(entityChunks)
	graph := &WikiGraph{
		Entities:       []WikiGraphEntity{},
		Relations:      []WikiGraphRelation{},
		TotalEntities:  int(totalEntities),
		TotalRelations: int(totalRelations),
	}
	for _, c := range entityChunks {
		w := intValue(c["weight_int"])
		// Match the GetWikiPage / ListWikiPages contract: expose the bare slug
		// and the pure page_type (no "wiki_" prefix, no "<page_type>/" prefix)
		// so the frontend can build artifact/<page_type>/<slug> links that
		// round-trip. entity_type_kwd stores "wiki_" + page_type (e.g.
		// "wiki_topic"); strip the prefix. slug_kwd stores the full
		// "<page_type>/<slug>" form; preserve nested slug segments.
		fullSlug := common.FirstEngineString(c["slug_kwd"])
		bareSlug := fullSlug
		pageType := strings.TrimPrefix(common.FirstEngineString(c["entity_type_kwd"]), "wiki_")
		if idx := strings.IndexByte(bareSlug, '/'); idx >= 0 {
			pageType = bareSlug[:idx]
			bareSlug = bareSlug[idx+1:]
		}
		// name / aliases / description live in the content_with_weight payload
		// (as Python writes them); the columns they replaced exist in no mapping.
		payload := wikiEntityPayload(c)
		name := common.FirstEngineString(c["title_kwd"])
		if v := payloadString(payload, "name"); v != "" {
			name = v
		}
		entityType := pageType
		if v := payloadString(payload, "type"); v != "" {
			entityType = v
		}
		graph.Entities = append(graph.Entities, WikiGraphEntity{
			Slug:           bareSlug,
			Name:           name,
			Aliases:        payloadStrings(payload, "aliases"),
			Description:    payloadString(payload, "description"),
			Type:           entityType,
			Weight:         w,
			SourceChunkIDs: toStringSlice(c["source_chunk_ids"]),
			SourceDocIDs:   toStringSlice(c["source_doc_ids"]),
		})
	}
	if len(fromKwds) > 0 {
		relationFilter["from_kwd"] = fromKwds
		relChunks, _, err := s.searchCompiled(ctx, tenantID, datasetID,
			relationFilter,
			[]string{"from_kwd", "to_kwd", "source_doc_ids"}, 0, 10000, nil)
		if err != nil {
			return nil, err
		}
		for _, c := range relChunks {
			// Relations reference endpoints by their full "<page_type>/<slug>"
			// form in ES; expose them as bare slugs so the frontend's
			// nodesBySlug (keyed on the entity's bare slug) can resolve edges.
			graph.Relations = append(graph.Relations, WikiGraphRelation{
				From:         bareWikiSlug(common.FirstEngineString(c["from_kwd"])),
				To:           bareWikiSlug(common.FirstEngineString(c["to_kwd"])),
				SourceDocIDs: toStringSlice(c["source_doc_ids"]),
			})
		}
	}
	graph.ReturnedEntities = len(graph.Entities)
	graph.ReturnedRelations = len(graph.Relations)
	return graph, nil
}

// wikiEntitySlugs returns the entity slugs the graph's relation lookup filters
// on. Rows without a slug are skipped: a blank value would render as
// filter_fulltext('from_kwd', ”), which Infinity rejects with 3052 ("Trying to
// match:  on fields: from_kwd failed") and fails the whole graph request, while
// ES happily returns an empty result.
func wikiEntitySlugs(entityChunks []map[string]interface{}) []string {
	slugs := make([]string, 0, len(entityChunks))
	for _, c := range entityChunks {
		if slug := common.FirstEngineString(c["slug_kwd"]); slug != "" {
			slugs = append(slugs, slug)
		}
	}
	return slugs
}

// WikiAlteration is the alteration summary for a dataset's wiki artifacts.
type WikiAlteration struct {
	Removed             int      `json:"removed"`
	NewlyUploaded       int      `json:"newly_uploaded"`
	RemovedDocIDs       []string `json:"removed_doc_ids"`
	NewlyUploadedDocIDs []string `json:"newly_uploaded_doc_ids"`
	InvolvedDocIDs      []string `json:"involved_doc_ids"`
	EligibleDocIDs      []string `json:"eligible_doc_ids"`
}

// GetWikiAlteration returns the wiki alteration summary for a dataset.
func (s *DatasetArtifactService) GetWikiAlteration(ctx context.Context, tenantID, datasetID string) (*WikiAlteration, error) {
	involved := map[string]struct{}{}
	// Scope the read to merged dataset-level pages, the same availability scope
	// ListWikiTopics uses (wikiTopicGroupRequest). Per-document pages stay at
	// available_int=0 until the dataset-level consumer merges them, so counting
	// them would mark a document involved before any page it appears in is
	// visible, and that document would never surface as newly uploaded.
	err := engine.VisitChunkGroups(ctx, s.compiledSearchEngine(), types.ChunkGroupRequest{
		IndexName:     WikiIndexName(tenantID),
		DatasetID:     datasetID,
		Filter:        map[string]any{"type_kwd": []string{CompileKwdWikiPage}, "available_int": 1},
		Fields:        []string{"source_doc_ids"},
		GroupByMember: true,
	}, 0, func(group types.ChunkGroup) error {
		for _, id := range toStringSlice(group.Fields["source_doc_ids"]) {
			if id != "" {
				involved[id] = struct{}{}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// The database is the source of truth for the current document set. The
	// previous implementation returned the source_doc_ids from the compiled
	// pages as both sides of the comparison, which made deletion impossible to
	// observe. In particular, a deleted document remains in source_doc_ids until
	// the dataset-level consumer removes the old page.
	//
	// Only the four columns actually consumed below are projected; the full row
	// (including the potentially large parser_config-independent payload) is
	// never pulled into memory.
	var documents []entity.Document
	if err := dao.DB.WithContext(ctx).
		Select("id", "status", "pipeline_id", "parser_config").
		Where("kb_id = ?", datasetID).Find(&documents).Error; err != nil {
		return nil, fmt.Errorf("list dataset documents for wiki alteration: %w", err)
	}

	// Collect the distinct pipeline ids and load every referenced canvas in a
	// single IN query instead of one point query per document. Wiki datasets
	// typically share one pipeline across many documents, so the naive loop was
	// a classic N+1.
	canvasByID := make(map[string]entity.UserCanvas)
	pipelineIDs := make(map[string]struct{})
	for i := range documents {
		if documents[i].PipelineID != nil && *documents[i].PipelineID != "" {
			pipelineIDs[*documents[i].PipelineID] = struct{}{}
		}
	}
	if len(pipelineIDs) > 0 {
		ids := make([]string, 0, len(pipelineIDs))
		for id := range pipelineIDs {
			ids = append(ids, id)
		}
		var canvases []entity.UserCanvas
		if err := dao.DB.WithContext(ctx).Where("id IN ?", ids).Find(&canvases).Error; err != nil {
			return nil, fmt.Errorf("load pipelines for wiki alteration: %w", err)
		}
		for _, c := range canvases {
			canvasByID[c.ID] = c
		}
	}

	eligible := make(map[string]struct{}, len(documents))
	for i := range documents {
		if documents[i].Status != nil && *documents[i].Status == "0" {
			continue
		}
		pipelineID := ""
		if documents[i].PipelineID != nil {
			pipelineID = *documents[i].PipelineID
		}
		ok, err := s.wikiTemplateEligible(ctx, tenantID, documents[i].ParserConfig, pipelineID, canvasByID)
		if err != nil {
			return nil, err
		}
		if ok {
			eligible[documents[i].ID] = struct{}{}
		}
	}

	removedIDs := setDifference(involved, eligible)
	newlyUploadedIDs := setDifference(eligible, involved)
	return &WikiAlteration{
		Removed:             len(removedIDs),
		NewlyUploaded:       len(newlyUploadedIDs),
		RemovedDocIDs:       removedIDs,
		NewlyUploadedDocIDs: newlyUploadedIDs,
		InvolvedDocIDs:      append([]string{}, slices.Sorted(maps.Keys(involved))...),
		EligibleDocIDs:      append([]string{}, slices.Sorted(maps.Keys(eligible))...),
	}, nil
}

// wikiTemplateEligible reports whether a document is configured for wiki
// compilation. A document is eligible only when it is configured for wiki
// compilation; treating every document in the dataset as eligible would hide
// both template removal and document deletion.
//
// The caller pre-loads the referenced canvases into canvasByID (a single IN
// query) so that the pipeline lookup here is a map read rather than a per-
// document point query. A pipeline id absent from canvasByID is equivalent to
// the original ErrRecordNotFound branch and yields false.
func (s *DatasetArtifactService) wikiTemplateEligible(ctx context.Context, tenantID string, config entity.JSONMap, pipelineID string, canvasByID map[string]entity.UserCanvas) (bool, error) {
	ok, err := s.valueHasWikiTemplate(ctx, tenantID, config)
	if err != nil || ok {
		return ok, err
	}
	if pipelineID == "" {
		return false, nil
	}
	canvas, found := canvasByID[pipelineID]
	if !found {
		return false, nil
	}
	return s.valueHasWikiTemplate(ctx, tenantID, canvas.DSL)
}

// valueHasWikiTemplate recursively inspects persisted parser/pipeline JSON.
// Pipeline DSLs and document parser configs use different nesting layouts, so
// looking only at a single top-level Compiler key misses pipeline documents.
func (s *DatasetArtifactService) valueHasWikiTemplate(ctx context.Context, tenantID string, value interface{}) (bool, error) {
	if items, ok := value.([]interface{}); ok {
		for _, item := range items {
			if found, err := s.valueHasWikiTemplate(ctx, tenantID, item); err != nil || found {
				return found, err
			}
		}
		return false, nil
	}
	params, isMap := value.(map[string]interface{})
	if !isMap {
		if typed, ok := value.(entity.JSONMap); ok {
			params = map[string]interface{}(typed)
			isMap = true
		}
	}
	if !isMap {
		return false, nil
	}
	if id, ok := params["compilation_template_id"].(string); ok && id != "" {
		var template entity.CompilationTemplate
		if err := dao.DB.WithContext(ctx).
			Where("id = ? AND tenant_id = ? AND status = ?", id, tenantID, string(entity.StatusValid)).
			First(&template).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return false, nil
			}
			return false, fmt.Errorf("load wiki compilation template %q: %w", id, err)
		}
		if templateKind(template) == "wiki" {
			return true, nil
		}
	}
	if groupID, ok := params["compilation_template_group_id"].(string); ok && groupID != "" {
		if found, err := s.groupHasWikiTemplate(ctx, tenantID, groupID); err != nil || found {
			return found, err
		}
	}
	if rawGroupIDs, ok := params["compilation_template_group_ids"]; ok {
		groupIDs := []string{}
		switch values := rawGroupIDs.(type) {
		case string:
			groupIDs = append(groupIDs, values)
		case []interface{}:
			for _, value := range values {
				if groupID, ok := value.(string); ok {
					groupIDs = append(groupIDs, groupID)
				}
			}
		case []string:
			groupIDs = values
		}
		for _, groupID := range groupIDs {
			if strings.TrimSpace(groupID) != "" {
				if found, err := s.groupHasWikiTemplate(ctx, tenantID, groupID); err != nil || found {
					return found, err
				}
			}
		}
	}
	for _, child := range params {
		if found, err := s.valueHasWikiTemplate(ctx, tenantID, child); err != nil || found {
			return found, err
		}
	}
	return false, nil
}

func (s *DatasetArtifactService) groupHasWikiTemplate(ctx context.Context, tenantID, groupID string) (bool, error) {
	var group entity.CompilationTemplateGroup
	if err := dao.DB.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND status = ?", groupID, tenantID, string(entity.StatusValid)).
		First(&group).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, nil
		}
		return false, fmt.Errorf("load compilation template group %q: %w", groupID, err)
	}
	var templates []entity.CompilationTemplate
	if err := dao.DB.WithContext(ctx).Where("group_id = ? AND status = ?", groupID, string(entity.StatusValid)).Find(&templates).Error; err != nil {
		return false, fmt.Errorf("load compilation template group %q: %w", groupID, err)
	}
	for _, template := range templates {
		if templateKind(template) == "wiki" {
			return true, nil
		}
	}
	return false, nil
}

func templateKind(template entity.CompilationTemplate) string {
	if kind, ok := template.Config["kind"].(string); ok && strings.TrimSpace(kind) != "" {
		return strings.ToLower(strings.TrimSpace(kind))
	}
	return strings.ToLower(strings.TrimSpace(template.Kind))
}

func setDifference(left, right map[string]struct{}) []string {
	ids := make([]string, 0)
	for id := range left {
		if _, ok := right[id]; !ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// DeleteDocumentGraph deletes the structure graph of a single document.
func (s *DatasetArtifactService) DeleteDocumentGraph(ctx context.Context, tenantID, datasetID, documentID string) (int, error) {
	docEngine := engine.Get()
	if docEngine == nil {
		return 0, fmt.Errorf("document engine is not initialized")
	}
	// The structure compiler stores its output in five row kinds: the model's
	// entity and relation rows, the assertion rows the declared domain/range
	// rejected (dropped_relation, kept so the feedback loop can see them), and
	// the two families the ontology layer derives from the settled rows
	// (hyperedge blocks and their hypernode slots). All five carry the document
	// id, so all five belong to the document's structure graph; leaving the
	// derived kinds behind would leave a graph that no longer matches the
	// document it claims to describe.
	filter := map[string]interface{}{
		"doc_id":   []string{documentID},
		"type_kwd": []string{"entity", "relation", "held", "hyperedge", "hypernode"},
	}
	chunks, _, err := s.searchCompiled(ctx, tenantID, datasetID, filter, []string{"id"}, 0, 10000, nil)
	if err != nil {
		return 0, err
	}
	if len(chunks) == 0 {
		return 0, nil
	}
	ids := make([]string, 0, len(chunks))
	for _, c := range chunks {
		if id, ok := c["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	cond := map[string]interface{}{"id": ids, "kb_id": datasetID}
	if _, err := docEngine.DeleteChunks(ctx, cond, WikiIndexName(tenantID), datasetID); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// ListNavClusters returns the navigation clusters of a dataset. A non-empty
// keywords value searches the navigation rows instead of limiting the result
// to root clusters. It delegates to the ES-backed NavService and returns the
// frontend DatasetNavNode shape (snake_case NavNode JSON), matching Python GET
// /navigation.
func (s *DatasetArtifactService) ListNavClusters(ctx context.Context, tenantID, datasetID, keywords string) ([]nav.NavNode, int64, error) {
	ns := nav.GetNavService()
	if ns == nil {
		return nil, 0, fmt.Errorf("datasetnav: NavService not initialized (SetNavService must be called at bootstrap)")
	}
	nodes, total, err := ns.ListClusters(ctx, tenantID, datasetID, keywords, 0, 10000)
	if err != nil {
		return nil, 0, err
	}
	return nodes, total, nil
}

// ListNavChildren returns the children of a navigation cluster in the frontend
// DatasetNavNode shape, optionally filtered by keywords.
func (s *DatasetArtifactService) ListNavChildren(ctx context.Context, tenantID, datasetID, name, keywords string) ([]nav.NavNode, int64, error) {
	ns := nav.GetNavService()
	if ns == nil {
		return nil, 0, fmt.Errorf("datasetnav: NavService not initialized (SetNavService must be called at bootstrap)")
	}
	nodes, total, err := ns.ListChildren(ctx, tenantID, datasetID, name, keywords, 0, 10000)
	if err != nil {
		return nil, 0, err
	}
	return nodes, total, nil
}

// SkillTreeItem is a single skill-tree page summary.
type SkillTreeItem struct {
	Kwd          string   `json:"kwd"`
	Title        string   `json:"title"`
	PageType     string   `json:"page_type"`
	Outlinks     int      `json:"outlinks"`
	Inlinks      int      `json:"inlinks"`
	SourceDocIDs []string `json:"-"`
}

// GetSkillTree returns the skill tree of a dataset.
func (s *DatasetArtifactService) GetSkillTree(ctx context.Context, tenantID, datasetID, kwd string) ([]SkillTreeItem, int64, error) {
	filter := map[string]interface{}{"compile_kwd": []string{CompileKwdSkillAll}}
	if kwd != "" {
		filter["kwd"] = []string{kwd}
	}
	chunks, total, err := s.searchCompiled(ctx, tenantID, datasetID, filter,
		[]string{"kwd", "title_kwd", "page_type_kwd", "compile_kwd", "entity_type_kwd", "type_kwd", "outlinks_int", "inlinks_int", "source_doc_ids"}, 0, 10000, nil)
	if err != nil {
		return nil, 0, err
	}
	items := make([]SkillTreeItem, 0, len(chunks))
	for _, c := range chunks {
		outlinks, inlinks := intValue(c["outlinks_int"]), intValue(c["inlinks_int"])
		items = append(items, SkillTreeItem{
			Kwd:          common.FirstEngineString(c["kwd"]),
			Title:        common.FirstEngineString(c["title_kwd"]),
			PageType:     types.WikiPageCategory(c),
			Outlinks:     outlinks,
			Inlinks:      inlinks,
			SourceDocIDs: toStringSlice(c["source_doc_ids"]),
		})
	}
	return items, total, nil
}

// SkillPageDetail is the full skill page payload.
type SkillPageDetail struct {
	Kwd          string   `json:"kwd"`
	Title        string   `json:"title"`
	ContentMd    string   `json:"content_md"`
	Outlinks     []string `json:"outlinks"`
	Inlinks      []string `json:"inlinks"`
	SourceDocIDs []string `json:"source_doc_ids"`
}

// GetSkillPage returns a single skill page by keyword.
func (s *DatasetArtifactService) GetSkillPage(ctx context.Context, tenantID, datasetID, kwd string) (*SkillPageDetail, error) {
	chunks, _, err := s.searchCompiled(ctx, tenantID, datasetID,
		map[string]interface{}{"compile_kwd": []string{CompileKwdSkillAll}, "kwd": []string{kwd}},
		[]string{"kwd", "title_kwd", "content_with_weight", "outlinks_kwd", "inlinks_kwd", "source_doc_ids"}, 0, 1, nil)
	if err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return nil, nil
	}
	c := chunks[0]
	return &SkillPageDetail{
		Kwd:          common.FirstEngineString(c["kwd"]),
		Title:        common.FirstEngineString(c["title_kwd"]),
		ContentMd:    common.FirstEngineString(c["content_with_weight"]),
		Outlinks:     toStringSlice(c["outlinks_kwd"]),
		Inlinks:      toStringSlice(c["inlinks_kwd"]),
		SourceDocIDs: toStringSlice(c["source_doc_ids"]),
	}, nil
}

// SkillSourceDocGroups returns the complete source lists used to check access
// to skills. An empty kwd selects all skill rows in the dataset.
func (s *DatasetArtifactService) SkillSourceDocGroups(ctx context.Context, tenantID, datasetID, kwd string) ([][]string, error) {
	groups := make([][]string, 0)
	err := engine.VisitChunkGroups(ctx, s.compiledSearchEngine(), skillSourceGroupRequest(tenantID, datasetID, kwd), 0, func(group types.ChunkGroup) error {
		groups = append(groups, toStringSlice(group.Fields["source_doc_ids"]))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return groups, nil
}

func skillSourceGroupRequest(tenantID, datasetID, kwd string) types.ChunkGroupRequest {
	// Deliberately no available_int scope: the skill reads these groups guard
	// (GetSkillTree, GetSkillPage, HasSkill) all go through searchCompiled, which
	// applies no availability filter. These groups must therefore cover the same
	// rows; narrowing them to available_int=1 would let a skill row that is still
	// displayed escape the permission check.
	filter := map[string]interface{}{"compile_kwd": []string{CompileKwdSkillAll}}
	if kwd != "" {
		filter["kwd"] = []string{kwd}
	}
	return types.ChunkGroupRequest{
		IndexName: WikiIndexName(tenantID),
		DatasetID: datasetID,
		Fields:    []string{"source_doc_ids"},
		Filter:    filter,
	}
}

// DeleteSkills deletes skills of a dataset, optionally scoped by keyword.
func (s *DatasetArtifactService) DeleteSkills(ctx context.Context, tenantID, datasetID, kwd string) (int, error) {
	docEngine := engine.Get()
	if docEngine == nil {
		return 0, fmt.Errorf("document engine is not initialized")
	}
	filter := map[string]interface{}{"compile_kwd": []string{CompileKwdSkillAll}}
	if kwd != "" {
		filter["kwd"] = []string{kwd}
	}
	chunks, _, err := s.searchCompiled(ctx, tenantID, datasetID, filter, []string{"id"}, 0, 10000, nil)
	if err != nil {
		return 0, err
	}
	if len(chunks) == 0 {
		return 0, nil
	}
	ids := make([]string, 0, len(chunks))
	for _, c := range chunks {
		if id, ok := c["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	cond := map[string]interface{}{"id": ids, "kb_id": datasetID}
	if _, err := docEngine.DeleteChunks(ctx, cond, WikiIndexName(tenantID), datasetID); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// wikiEntityPayload decodes the canvas payload a wiki_entity row stores in
// content_with_weight (Python `_wiki_entity_payload`); the payload is
// authoritative for name/aliases/description/type.
func wikiEntityPayload(row map[string]interface{}) map[string]interface{} {
	raw := common.FirstEngineString(row["content_with_weight"])
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var payload map[string]interface{}
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return nil
	}
	return payload
}

// payloadString reads a payload field, accepting the legacy Go key too.
func payloadString(payload map[string]interface{}, key string) string {
	if payload == nil {
		return ""
	}
	if v, ok := payload[key].(string); ok {
		return strings.TrimSpace(v)
	}
	// Legacy Go rows named the same values title / page_type / summary.
	legacy := map[string]string{"name": "title", "type": "page_type", "description": "summary"}[key]
	if legacy != "" {
		if v, ok := payload[legacy].(string); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// payloadStrings returns a string-list payload field.
func payloadStrings(payload map[string]interface{}, key string) []string {
	if payload == nil {
		return []string{}
	}
	return toStringSlice(payload[key])
}

// bareWikiSlug strips only the first path segment from a full wiki slug
// ("entity/location/长社" -> "location/长社"). Nested type/name segments are
// preserved so distinct typed entities remain distinguishable in graph links.
func bareWikiSlug(slug string) string {
	s := strings.TrimSpace(slug)
	if idx := strings.IndexByte(s, '/'); idx >= 0 && idx < len(s)-1 {
		return s[idx+1:]
	}
	return s
}

// toStringSlice normalizes an ES field value (string or list) to []string.
func toStringSlice(v interface{}) []string {
	switch t := v.(type) {
	case string:
		if t == "" {
			return []string{}
		}
		var decoded interface{}
		if json.Unmarshal([]byte(t), &decoded) == nil {
			return toStringSlice(decoded)
		}
		return []string{t}
	case []interface{}:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return t
	}
	return []string{}
}

// claimRowTypes lists the entity_type_kwd values that carry a claim.
// “claim“ is what every compiler writes now (page_index folded its
// “fact“/“conclusion“ types into it); the older two spellings stay listed
// so rows compiled before the rename keep showing up until a recompile.
var claimRowTypes = []string{"claim", "fact", "conclusion"}

// ListDocumentStructureClaims pages one document's claim/evidence rows
// (entity_type_kwd="claim").
//
// `chunkIDs` narrows the page to claims sourced from those chunks — the tree
// UI passes a leaf cluster's members when the user expands it; without it the
// endpoint pages the whole document. `templateID` scopes by
// compilation_template_ids without additionally narrowing by compile_kwd: rows
// of one template always share one stamped compile_kwd, so the template id
// alone scopes identically.
func (s *DatasetArtifactService) ListDocumentStructureClaims(ctx context.Context, tenantID, datasetID, documentID, templateID string, chunkIDs []string, offset, limit int) ([]map[string]interface{}, int64, error) {
	if limit < 1 {
		limit = 1
	}
	if offset < 0 {
		offset = 0
	}
	filter := map[string]interface{}{
		"doc_id":          []string{documentID},
		"entity_type_kwd": claimRowTypes,
	}
	if templateID != "" {
		filter["compilation_template_ids"] = []string{templateID}
	}
	if len(chunkIDs) > 0 {
		deduped := appendUniqueSorted(chunkIDs)
		if len(deduped) > 0 {
			filter["source_chunk_ids"] = deduped
		}
	}

	rows, total, err := GraphRowSearch(ctx, tenantID, datasetID,
		[]string{"content_with_weight", "source_chunk_ids"}, filter, nil, offset, limit, nil)
	if err != nil {
		return nil, 0, err
	}

	claims := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		if claim := projectClaimRow(row); claim != nil {
			claims = append(claims, claim)
		}
	}
	return claims, total, nil
}

// projectClaimRow projects a raw claim row to the API shape, keeping its
// verbatim evidence. Unlike graph entities, the quote and its location ARE the
// payload — that is what a compiled claim exists to carry (Python
// structure_graph_common.project_claim).
func projectClaimRow(row map[string]interface{}) map[string]interface{} {
	payload := GraphLoadPayload(row)
	if payload == nil {
		return nil
	}
	name := strings.TrimSpace(GraphStr(payload["name"]))
	if name == "" {
		return nil
	}

	chunkIDs := appendUniqueSorted(StringSliceValue(row["source_chunk_ids"], payload["source_chunk_ids"]))
	claim := map[string]interface{}{
		"name":             name,
		"description":      strings.TrimSpace(GraphStr(payload["description"])),
		"source_chunk_ids": chunkIDs,
	}
	if claim["description"] == "" {
		claim["description"] = name
	}
	if typ := strings.TrimSpace(GraphStr(payload["type"])); typ != "" {
		claim["type"] = typ
	}
	if evidence := KeptEvidence(payload["evidence"]); len(evidence) > 0 {
		claim["evidence"] = evidence
	}
	return claim
}

// StringSliceValue coerces the row column first, falling back to the payload's
// own source_chunk_ids (Python: row.source_chunk_ids or payload.source_chunk_ids).
func StringSliceValue(values ...interface{}) []string {
	for _, v := range values {
		switch x := v.(type) {
		case []string:
			return x
		case []interface{}:
			out := make([]string, 0, len(x))
			for _, item := range x {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
			if len(out) > 0 {
				return out
			}
		case string:
			if strings.TrimSpace(x) != "" {
				return []string{x}
			}
		}
	}
	return nil
}

// KeptEvidence drops evidence entries without a verbatim quote.
func KeptEvidence(v interface{}) []map[string]interface{} {
	items, ok := v.([]interface{})
	if !ok {
		return nil
	}
	kept := make([]map[string]interface{}, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if strings.TrimSpace(GraphStr(m["quote"])) == "" {
			continue
		}
		if verified, ok := m["verified"].(bool); ok && !verified {
			continue
		}
		kept = append(kept, m)
	}
	return kept
}

// appendUniqueSorted deduplicates and sorts chunk ids (Python:
// sorted({...}) over the requested chunk_ids; stable output for tests).
func appendUniqueSorted(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

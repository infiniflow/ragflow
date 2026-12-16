//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	dataset "ragflow/internal/service/dataset"
	"ragflow/internal/service/datasetartifact"

	"github.com/gin-gonic/gin"
)

// DatasetArtifactHandler exposes the knowledge-compilation artifact REST APIs
// backed by DatasetArtifactService.
type DatasetArtifactHandler struct {
	svc        *datasetartifact.DatasetArtifactService
	datasetSvc *dataset.DatasetService
}

// NewDatasetArtifactHandler creates a DatasetArtifactHandler.
func NewDatasetArtifactHandler(svc *datasetartifact.DatasetArtifactService, datasetSvc *dataset.DatasetService) *DatasetArtifactHandler {
	return &DatasetArtifactHandler{svc: svc, datasetSvc: datasetSvc}
}

// datasetOwner resolves the dataset and returns its tenant id. It also enforces
// dataset access permission for the requesting user. When the request is
// unauthenticated, the dataset is missing, or the user is not allowed to access
// it, an error response is written and (nil, "", "") is returned so callers can
// abort without sending a second response.
func (h *DatasetArtifactHandler) datasetOwner(c *gin.Context, datasetID string) (*entity.User, string, string) {
	user, code, msg := GetUser(c)
	if code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return nil, "", ""
	}
	kb, err := h.datasetSvc.GetKnowledgebaseByID(c.Request.Context(), datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			common.RespondError(c, common.CodeNotFound, "dataset not found")
		} else {
			common.Error("failed to resolve dataset", err)
			common.RespondError(c, common.CodeServerError, "failed to resolve dataset")
		}
		return nil, "", ""
	}
	if kb == nil {
		common.RespondError(c, common.CodeNotFound, "dataset not found")
		return nil, "", ""
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(c.Request.Context(), permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		respondPermissionError(c, err, false)
		return nil, "", ""
	}
	return user, kb.TenantID, msg
}

func flattenSourceGroups(groups [][]string) []string {
	ids := make([]string, 0)
	for _, group := range groups {
		ids = append(ids, group...)
	}
	return ids
}

func sourceIDsFromMap(value interface{}) []string {
	switch v := value.(type) {
	case []string:
		return v
	case []interface{}:
		ids := make([]string, 0, len(v))
		for _, item := range v {
			if id, ok := item.(string); ok {
				ids = append(ids, id)
			}
		}
		return ids
	case string:
		if v != "" {
			return []string{v}
		}
	}
	return nil
}

func (h *DatasetArtifactHandler) filterStructureSources(c *gin.Context, datasetID string, graph *datasetartifact.DatasetStructureGraphResponse) error {
	if graph == nil {
		return nil
	}
	graph.TotalEntities, graph.TotalRelations = 0, 0
	graph.ReturnedEntities, graph.ReturnedRelations = 0, 0
	templates := graph.Templates[:0]
	for ti := range graph.Templates {
		template := &graph.Templates[ti]
		groups := make([][]string, len(template.Entities))
		for i := range template.Entities {
			groups[i] = sourceIDsFromMap(template.Entities[i]["source_doc_ids"])
		}
		visible, err := readableArtifactSources(c, datasetID, groups)
		if err != nil {
			return err
		}
		visibleNames := make(map[string]struct{}, len(template.Entities))
		entities := template.Entities[:0]
		for i, node := range template.Entities {
			if i >= len(visible) || !visible[i] {
				continue
			}
			for _, key := range []string{"name", "id", "slug"} {
				if name, ok := node[key].(string); ok && name != "" {
					visibleNames[name] = struct{}{}
				}
			}
			delete(node, "source_doc_ids")
			entities = append(entities, node)
		}
		template.Entities = entities
		relationGroups := make([][]string, len(template.Relations))
		for i := range template.Relations {
			relationGroups[i] = sourceIDsFromMap(template.Relations[i]["source_doc_ids"])
		}
		relationVisible, err := readableArtifactSources(c, datasetID, relationGroups)
		if err != nil {
			return err
		}
		relations := template.Relations[:0]
		for i, relation := range template.Relations {
			if i >= len(relationVisible) || !relationVisible[i] {
				continue
			}
			from, _ := relation["from"].(string)
			to, _ := relation["to"].(string)
			if _, ok := visibleNames[from]; !ok {
				continue
			}
			if _, ok := visibleNames[to]; !ok {
				continue
			}
			delete(relation, "source_doc_ids")
			relations = append(relations, relation)
		}
		template.Relations = relations
		if len(entities) == 0 && len(relations) == 0 {
			continue
		}
		templates = append(templates, *template)
		graph.ReturnedEntities += len(entities)
		graph.ReturnedRelations += len(relations)
	}
	graph.Templates = templates
	graph.TotalEntities = graph.ReturnedEntities
	graph.TotalRelations = graph.ReturnedRelations
	return nil
}

func (h *DatasetArtifactHandler) filterDocumentStructureSources(c *gin.Context, datasetID string, graph *datasetartifact.DocumentStructureGraphResponse) error {
	if graph == nil {
		return nil
	}
	filtered := &datasetartifact.DatasetStructureGraphResponse{Templates: graph.Templates}
	if err := h.filterStructureSources(c, datasetID, filtered); err != nil {
		return err
	}
	graph.Templates = filtered.Templates
	graph.TotalEntities = filtered.ReturnedEntities
	graph.ReturnedEntities = filtered.ReturnedEntities
	return nil
}

// AnyArtifact handles HEAD /artifacts — any wiki artifact present?
func (h *DatasetArtifactHandler) AnyArtifact(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	found, err := h.svc.HasWikiWithSourceAccess(c.Request.Context(), tenantID, c.Param("dataset_id"),
		func(groups [][]string) ([]bool, error) {
			return readableArtifactSources(c, c.Param("dataset_id"), groups)
		})
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if found {
		c.Status(http.StatusOK)
	} else {
		c.Status(http.StatusNotFound)
	}
}

// GetCompilationPresence handles GET /compilation/presence — which artifacts
// views have readable compiled data for this caller.
func (h *DatasetArtifactHandler) GetCompilationPresence(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	presence, err := h.svc.CompilationPresence(c.Request.Context(), tenantID, datasetID,
		func(groups [][]string) ([]bool, error) {
			return readableArtifactSources(c, datasetID, groups)
		})
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, presence, "success")
}

// ListArtifacts handles GET /artifacts — list wiki pages.
func (h *DatasetArtifactHandler) ListArtifacts(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	pageType := c.Query("page_type")
	topic := c.Query("topic")
	keywords := strings.TrimSpace(c.Query("keywords"))
	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	items, total, err := h.svc.ListWikiPagesWithSourceAccess(c.Request.Context(), tenantID, datasetID, pageType, topic, keywords, page, pageSize,
		func(groups [][]string) ([]bool, error) { return readableArtifactSources(c, datasetID, groups) })
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	// Python's list_wiki_pages returns {total, items}; align the Go port so the
	// shared frontend (which reads data.items) stays compatible.
	common.RespondSuccess(c, gin.H{"total": total, "items": items}, "success")
}

// UpdateArtifact handles PUT /artifacts/<page_type>/<slug> — edit a wiki page.
// The slug may contain nested path segments, such as location/长社.
func (h *DatasetArtifactHandler) UpdateArtifact(c *gin.Context) {
	common.StartOperationLog(c, "update_dataset_artifact")
	defer common.FinishOperationLog(c)

	user, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	before, err := h.svc.GetWikiPage(c.Request.Context(), tenantID, datasetID, c.Param("page_type"), strings.TrimPrefix(c.Param("slug"), "/"))
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if before == nil {
		common.RespondError(c, common.CodeNotFound, "page not found")
		return
	}
	if !h.checkArtifactWrite(c, datasetID, before.SourceDocIDs) {
		return
	}
	pageType := c.Param("page_type")
	slug := strings.TrimPrefix(c.Param("slug"), "/")
	var req struct {
		ContentMd string   `json:"content_md"`
		Title     string   `json:"title"`
		Comments  string   `json:"comments"`
		Outlinks  []string `json:"outlinks"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	oldContent := before.ContentMd

	detail, err := h.svc.UpdateWikiPage(c.Request.Context(), tenantID, datasetID, pageType, slug, req.ContentMd, req.Title, req.Outlinks)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if detail == nil {
		common.RespondError(c, common.CodeNotFound, "page not found")
		return
	}

	// Only a body change is a version. The body has already been written, so a
	// history failure is reported rather than rolled back; the edition decides
	// whether there is any history at all.
	if req.ContentMd != "" && req.ContentMd != oldContent {
		title := req.Title
		if title == "" {
			title = detail.Title
		}
		if verr := recordWikiPageEditVersionEE(c.Request.Context(), wikiPageEditVersionInput{
			DatasetID: datasetID,
			PageType:  pageType,
			Slug:      slug,
			Title:     title,
			Comments:  req.Comments,
			AuthorID:  user.ID,
			OldBody:   oldContent,
			NewBody:   req.ContentMd,
			Page:      detail,
		}); verr != nil {
			common.RespondError(c, common.CodeServerError, verr.Error())
			return
		}
	}

	common.RespondSuccess(c, detail, "success")
}

// GetArtifact handles GET /artifacts/<page_type>/<slug> — single wiki page.
// The slug may contain nested path segments, such as location/长社.
func (h *DatasetArtifactHandler) GetArtifact(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	pageType := c.Param("page_type")
	slug := strings.TrimPrefix(c.Param("slug"), "/")
	detail, err := h.svc.GetWikiPage(c.Request.Context(), tenantID, datasetID, pageType, slug)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if detail == nil {
		common.RespondError(c, common.CodeNotFound, "page not found")
		return
	}
	visible, err := readableArtifactSources(c, datasetID, [][]string{detail.SourceDocIDs})
	if err != nil {
		common.RespondError(c, common.CodeServerError, "failed to validate artifact source permissions")
		return
	}
	if len(visible) == 0 || !visible[0] {
		respondPermissionError(c, permission.ErrPermissionDenied, true)
		return
	}
	detail.CanEdit = h.artifactWriteAllowed(c, datasetID, detail.SourceDocIDs)
	common.RespondSuccess(c, detail, "success")
}

// ListArtifactTopics handles GET /artifacts/topics — list wiki topics.
func (h *DatasetArtifactHandler) ListArtifactTopics(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	items, err := h.svc.SearchWikiTopicsWithSourceAccess(c.Request.Context(), tenantID, datasetID, strings.TrimSpace(c.Query("keywords")),
		func(groups [][]string) ([]bool, error) { return readableArtifactSources(c, datasetID, groups) })
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	total := int64(len(items))
	// Python's list_wiki_topics returns {total, items}; align the Go port so the
	// shared frontend (which reads data.items) stays compatible.
	common.RespondSuccess(c, gin.H{"total": total, "items": items}, "success")
}

// GetArtifactAlteration handles GET /artifacts/alteration — wiki alteration summary.
func (h *DatasetArtifactHandler) GetArtifactAlteration(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	alt, err := h.svc.GetWikiAlteration(c.Request.Context(), tenantID, datasetID)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	all := append([]string{}, alt.RemovedDocIDs...)
	all = append(all, alt.NewlyUploadedDocIDs...)
	all = append(all, alt.InvolvedDocIDs...)
	all = append(all, alt.EligibleDocIDs...)
	groups := make([][]string, len(all))
	for i, id := range all {
		groups[i] = []string{id}
	}
	visible, err := readableArtifactSources(c, datasetID, groups)
	if err != nil {
		common.RespondError(c, common.CodeServerError, "failed to validate artifact source permissions")
		return
	}
	readable := make(map[string]struct{})
	for i, id := range all {
		if i < len(visible) && visible[i] {
			readable[id] = struct{}{}
		}
	}
	filterIDs := func(ids []string) []string {
		filtered := make([]string, 0, len(ids))
		for _, id := range ids {
			if _, ok := readable[id]; ok {
				filtered = append(filtered, id)
			}
		}
		return filtered
	}
	alt.RemovedDocIDs = filterIDs(alt.RemovedDocIDs)
	alt.NewlyUploadedDocIDs = filterIDs(alt.NewlyUploadedDocIDs)
	alt.InvolvedDocIDs = filterIDs(alt.InvolvedDocIDs)
	alt.EligibleDocIDs = filterIDs(alt.EligibleDocIDs)
	alt.Removed = len(alt.RemovedDocIDs)
	alt.NewlyUploaded = len(alt.NewlyUploadedDocIDs)
	common.RespondSuccess(c, alt, "success")
}

// GetArtifactGraph handles GET /artifacts/graph — wiki entity/relation graph.
// keywords seeds the graph with BM25 matches; top_n/topN controls the entity cap.
func (h *DatasetArtifactHandler) GetArtifactGraph(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	keywords := strings.TrimSpace(c.Query("keywords"))
	topNValue := c.Query("top_n")
	if topNValue == "" {
		topNValue = c.Query("topN")
	}
	var topN *int
	if topNValue != "" {
		// A non-empty but non-integer top_n must surface as an argument error
		// (matches the validation pattern used elsewhere in this package):
		// silently coercing to the default makes a malformed request
		// indistinguishable from an omitted one and lets callers rely on a
		// budget the route never actually applied.
		value, parseErr := strconv.Atoi(topNValue)
		if parseErr != nil {
			common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("top_n must be an integer (got %q)", topNValue))
			return
		}
		topN = &value
	}
	graph, err := h.svc.GetWikiGraph(c.Request.Context(), tenantID, datasetID, keywords, topN)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	entityGroups := make([][]string, len(graph.Entities))
	for i := range graph.Entities {
		entityGroups[i] = graph.Entities[i].SourceDocIDs
	}
	entityVisible, err := readableArtifactSources(c, datasetID, entityGroups)
	if err != nil {
		common.RespondError(c, common.CodeServerError, "failed to validate artifact source permissions")
		return
	}
	visibleSlugs := make(map[string]struct{}, len(graph.Entities))
	entities := graph.Entities[:0]
	for i, item := range graph.Entities {
		if i >= len(entityVisible) || !entityVisible[i] {
			continue
		}
		visibleSlugs[item.Slug] = struct{}{}
		item.SourceDocIDs = nil
		entities = append(entities, item)
	}
	graph.Entities = entities
	relationGroups := make([][]string, len(graph.Relations))
	for i := range graph.Relations {
		relationGroups[i] = graph.Relations[i].SourceDocIDs
	}
	relationVisible, err := readableArtifactSources(c, datasetID, relationGroups)
	if err != nil {
		common.RespondError(c, common.CodeServerError, "failed to validate artifact source permissions")
		return
	}
	relations := graph.Relations[:0]
	for i, item := range graph.Relations {
		if i >= len(relationVisible) || !relationVisible[i] {
			continue
		}
		if _, ok := visibleSlugs[item.From]; !ok {
			continue
		}
		if _, ok := visibleSlugs[item.To]; !ok {
			continue
		}
		relations = append(relations, datasetartifact.WikiGraphRelation{From: item.From, To: item.To})
	}
	graph.Relations = relations
	graph.TotalEntities = len(graph.Entities)
	graph.TotalRelations = len(graph.Relations)
	graph.ReturnedEntities = len(graph.Entities)
	graph.ReturnedRelations = len(graph.Relations)
	common.RespondSuccess(c, graph, "success")
}

// ListStructures handles GET /artifacts/structure?kind=<kind>&keywords=<query> —
// the dataset-scope structure graph for a resolved kind (mirrors Python
// get_dataset_structure). A non-empty keywords value returns the matching
// entity subgraph.
// kind is REQUIRED: missing or invalid → 400 ARGUMENT_ERROR.
func (h *DatasetArtifactHandler) ListStructures(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	kind := c.Query("kind")
	if kind == "" {
		common.RespondError(c, common.CodeArgumentError, "kind is required")
		return
	}
	in := datasetartifact.DatasetStructureGraphInput{
		TenantID:  tenantID,
		DatasetID: datasetID,
		Kind:      kind,
		Keywords:  strings.TrimSpace(c.Query("keywords")),
	}
	resp, err := h.svc.GetDatasetStructure(c.Request.Context(), in)
	if err != nil {
		if errors.Is(err, datasetartifact.ErrInvalidStructureKind) {
			common.RespondError(c, common.CodeArgumentError, err.Error())
		} else {
			common.RespondError(c, common.CodeServerError, err.Error())
		}
		return
	}
	if err := h.filterStructureSources(c, datasetID, resp); err != nil {
		common.RespondError(c, common.CodeServerError, "failed to validate artifact source permissions")
		return
	}
	common.RespondSuccess(c, resp, "success")
}

// AnySkill handles HEAD /skills — any skill artifact present?
func (h *DatasetArtifactHandler) AnySkill(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	var accessErr error
	has, err := h.svc.HasSkillWithSourceAccess(c.Request.Context(), tenantID, datasetID, func(groups [][]string) ([]bool, error) {
		var visible []bool
		visible, accessErr = readableArtifactSources(c, datasetID, groups)
		return visible, accessErr
	})
	if err != nil {
		if accessErr != nil {
			common.RespondError(c, common.CodeServerError, "failed to validate artifact source permissions")
		} else {
			common.RespondError(c, common.CodeDataError, err.Error())
		}
		return
	}
	if has {
		c.Status(http.StatusOK)
	} else {
		c.Status(http.StatusNotFound)
	}
}

// ListNavigation handles GET /navigation — list navigation clusters. The
// optional keywords query searches navigation rows across the dataset.
func (h *DatasetArtifactHandler) ListNavigation(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	keywords := strings.TrimSpace(c.Query("keywords"))
	items, total, err := h.svc.ListNavClusters(c.Request.Context(), tenantID, c.Param("dataset_id"), keywords)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	// Response key is "items" (not "nav") — the frontend DatasetNavList reads
	// data.items and Python list_nav_clusters/_nav_search return {"total","items"}.
	common.RespondSuccess(c, gin.H{"total": total, "items": items}, "success")
}

// ListNavigationChildren handles GET /navigation/<name>/children — list
// children of a navigation cluster, optionally filtered by keywords.
func (h *DatasetArtifactHandler) ListNavigationChildren(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	keywords := strings.TrimSpace(c.Query("keywords"))
	items, total, err := h.svc.ListNavChildren(c.Request.Context(), tenantID, c.Param("dataset_id"), c.Param("name"), keywords)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	// Same contract as the top-level nav list: Python list_nav_children returns
	// {"total","items"} and the frontend reads data.items for child expansion.
	common.RespondSuccess(c, gin.H{"total": total, "items": items}, "success")
}

// GetSkillTree handles GET /skills — skill tree.
func (h *DatasetArtifactHandler) GetSkillTree(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	kwd := c.Query("kwd")
	items, total, err := h.svc.GetSkillTree(c.Request.Context(), tenantID, c.Param("dataset_id"), kwd)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	groups := make([][]string, len(items))
	for i := range items {
		groups[i] = items[i].SourceDocIDs
	}
	visible, err := readableArtifactSources(c, c.Param("dataset_id"), groups)
	if err != nil {
		common.RespondError(c, common.CodeServerError, "failed to validate artifact source permissions")
		return
	}
	filtered := items[:0]
	for i, item := range items {
		if i < len(visible) && visible[i] {
			filtered = append(filtered, item)
		}
	}
	items = filtered
	total = int64(len(items))
	common.RespondSuccess(c, gin.H{"total": total, "tree": items}, "success")
}

// DeleteSkills handles DELETE /skills — delete all skills.
func (h *DatasetArtifactHandler) DeleteSkills(c *gin.Context) {
	common.StartOperationLog(c, "delete_dataset_skills")
	defer common.FinishOperationLog(c)

	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	groups, err := h.svc.SkillSourceDocGroups(c.Request.Context(), tenantID, datasetID, "")
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if len(groups) == 0 {
		if !checkDatasetArtifactWrite(c, datasetID) {
			return
		}
	} else if !h.checkArtifactWrite(c, datasetID, flattenSourceGroups(groups)) {
		return
	}
	n, err := h.svc.DeleteSkills(c.Request.Context(), tenantID, datasetID, "")
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"deleted": n}, "success")
}

// GetSkillPage handles GET /skills/<skill_kwd> — single skill page.
func (h *DatasetArtifactHandler) GetSkillPage(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	detail, err := h.svc.GetSkillPage(c.Request.Context(), tenantID, c.Param("dataset_id"), c.Param("skill_kwd"))
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if detail == nil {
		common.RespondError(c, common.CodeNotFound, "skill not found")
		return
	}
	visible, err := readableArtifactSources(c, c.Param("dataset_id"), [][]string{detail.SourceDocIDs})
	if err != nil {
		common.RespondError(c, common.CodeServerError, "failed to validate artifact source permissions")
		return
	}
	if len(visible) == 0 || !visible[0] {
		respondPermissionError(c, permission.ErrPermissionDenied, true)
		return
	}
	common.RespondSuccess(c, detail, "success")
}

// DeleteSkill handles DELETE /skills/<skill_kwd> — delete a single skill.
func (h *DatasetArtifactHandler) DeleteSkill(c *gin.Context) {
	common.StartOperationLog(c, "delete_dataset_skill")
	defer common.FinishOperationLog(c)

	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	groups, err := h.svc.SkillSourceDocGroups(c.Request.Context(), tenantID, datasetID, c.Param("skill_kwd"))
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if len(groups) == 0 {
		if !checkDatasetArtifactWrite(c, datasetID) {
			return
		}
	} else if !h.checkArtifactWrite(c, datasetID, flattenSourceGroups(groups)) {
		return
	}
	n, err := h.svc.DeleteSkills(c.Request.Context(), tenantID, datasetID, c.Param("skill_kwd"))
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"deleted": n}, "success")
}

// GetDocumentGraph handles GET /documents/<document_id>/structure/graph — document structure graph.
func (h *DatasetArtifactHandler) GetDocumentGraph(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	documentID := c.Param("document_id")
	if err := service.CheckDocumentAccess(c.Request.Context(), documentID, datasetID, permission.OperationRead); err != nil {
		respondPermissionError(c, err, true)
		return
	}
	resp, err := h.svc.GetDocumentGraph(c.Request.Context(), datasetartifact.DocumentStructureGraphInput{
		TenantID:   tenantID,
		DatasetID:  datasetID,
		DocumentID: documentID,
		Keywords:   c.Query("keywords"),
	})
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if resp == nil {
		resp = &datasetartifact.DocumentStructureGraphResponse{Templates: []datasetartifact.DocumentStructureGraphTemplate{}}
	}
	if err := h.filterDocumentStructureSources(c, datasetID, resp); err != nil {
		common.RespondError(c, common.CodeServerError, "failed to validate artifact source permissions")
		return
	}
	common.RespondSuccess(c, resp, "success")
}

// GetOntologyArtifacts handles GET /datasets/<dataset_id>/ontology/artifacts —
// one page of the rows a compile produced in a scope.
//
// This is the ABox browser's only read. `kind` decides which half of the ABox
// answers (instances vs assertions); `class` / `property` narrow it and are
// absent for "everything". Both halves are engine-paged, and a page carries the
// total, so the panel can say "12–30 of 240" instead of showing a window that
// looks like the whole set.
func (h *DatasetArtifactHandler) GetOntologyArtifacts(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	offset, _ := strconv.Atoi(c.Query("offset"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	templateID := c.Query("template_id")
	documentID := c.Query("document_id")

	if c.Query("kind") == "relation" {
		property := c.Query("property")
		resp, err := h.svc.GetOntologyPropertyRelations(c.Request.Context(), datasetartifact.OntologyPropertyRelationsInput{
			TenantID:  tenantID,
			DatasetID: c.Param("dataset_id"),
			Property:  property,
			// No property named: the reader asked for the whole page, not for an
			// unnamed one.
			All:        property == "",
			SourceType: c.Query("source_type"),
			TargetType: c.Query("target_type"),
			TemplateID: templateID,
			DocumentID: documentID,
			Offset:     offset,
			Limit:      limit,
		})
		if err != nil {
			common.RespondError(c, common.CodeDataError, err.Error())
			return
		}
		if resp == nil {
			resp = &datasetartifact.OntologyRelationPage{Relations: []datasetartifact.StructureGraphRelation{}}
		}
		common.RespondSuccess(c, resp, "success")
		return
	}

	class := c.Query("class")
	resp, err := h.svc.GetOntologyClassEntities(c.Request.Context(), datasetartifact.OntologyClassEntitiesInput{
		TenantID:   tenantID,
		DatasetID:  c.Param("dataset_id"),
		Class:      class,
		All:        class == "",
		TemplateID: templateID,
		DocumentID: documentID,
		Offset:     offset,
		Limit:      limit,
	})
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if resp == nil {
		resp = &datasetartifact.OntologyEntityPage{Entities: []datasetartifact.StructureGraphNode{}}
	}
	common.RespondSuccess(c, resp, "success")
}

// ExportOntologyInstances handles GET /datasets/<dataset_id>/ontology/instances.jsonl
// — one model's compiled rows as JSON Lines.
//
// It streams instead of assembling the file: the output is bounded by the corpus,
// not by anything a process should hold, and the reader is a download that can be
// aborted mid-file. The Content-Disposition names the model and dataset so a
// saved file says what it came from.
func (h *DatasetArtifactHandler) ExportOntologyInstances(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	templateID := c.Query("template_id")
	if templateID == "" {
		common.RespondError(c, common.CodeArgumentError, "template_id is required")
		return
	}
	c.Header("Content-Type", "application/x-ndjson; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s-instances.jsonl"`, templateID, datasetID))
	c.Status(http.StatusOK)

	_, err := h.svc.StreamModelInstances(c.Request.Context(), tenantID, datasetID, templateID, func(line []byte) error {
		if _, writeErr := c.Writer.Write(line); writeErr != nil {
			return writeErr
		}
		c.Writer.Flush()
		return nil
	})
	if err != nil {
		// The status line is already out, so the error has to travel as a line
		// the reader can see. A truncated file with no explanation is the worst
		// outcome of a streaming download.
		_, _ = c.Writer.WriteString(`{"error":` + strconv.Quote(err.Error()) + "}\n")
		c.Writer.Flush()
	}
}

// GetOntologyGraph handles GET /datasets/<dataset_id>/ontology/graph — the
// ABox canvas read.
//
// It is a separate endpoint from /ontology/artifacts because the two answer
// different questions with different cost models: artifacts pages rows and can
// reach the last one, while a canvas has to decide up front how much it draws.
// Here the budget is the parameter (limit / hop) and the response says how much
// was left out, so the UI can point at the list instead of implying it drew the
// whole ABox.
func (h *DatasetArtifactHandler) GetOntologyGraph(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	hop, _ := strconv.Atoi(c.Query("hop"))

	resp, err := h.svc.GetOntologyGraph(c.Request.Context(), datasetartifact.OntologyGraphInput{
		TenantID:   tenantID,
		DatasetID:  c.Param("dataset_id"),
		Class:      c.Query("class"),
		DocumentID: c.Query("document_id"),
		TemplateID: c.Query("template_id"),
		// node switches the canvas from "instances of a class" to "neighbours of
		// one instance"; the canvas sends the row id it drew, and the service
		// falls back to treating the value as a name when no row matches.
		Node:      c.Query("node"),
		Direction: c.Query("direction"),
		Hop:       hop,
		Limit:     limit,
	})
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	common.RespondSuccess(c, resp, "success")
}

// GetDocumentClaims handles GET /documents/<document_id>/structure/claims —
// page one document's claim/evidence rows (entity_type_kwd="claim"). The tree
// UI fetches them per leaf cluster on demand: chunk_ids carries the cluster's
// members, template_id scopes the compilation template, limit is capped at 100
// (mirrors Python chunk_api.get_document_structure_claims).
func (h *DatasetArtifactHandler) GetDocumentClaims(c *gin.Context) {
	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	datasetID := c.Param("dataset_id")
	documentID := c.Param("document_id")
	if err := service.CheckDocumentAccess(c.Request.Context(), documentID, datasetID, permission.OperationRead); err != nil {
		respondPermissionError(c, err, true)
		return
	}

	templateID := strings.TrimSpace(c.Query("template_id"))
	var chunkIDs []string
	for _, id := range strings.Split(c.Query("chunk_ids"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			chunkIDs = append(chunkIDs, id)
		}
	}
	offset := 0
	if v, err := strconv.Atoi(c.Query("offset")); err == nil && v > 0 {
		offset = v
	}
	limit := 20
	if v, err := strconv.Atoi(c.Query("limit")); err == nil {
		limit = v
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}

	claims, total, err := h.svc.ListDocumentStructureClaims(c.Request.Context(), tenantID, datasetID, documentID, templateID, chunkIDs, offset, limit)
	if err != nil {
		common.RespondError(c, common.CodeExceptionError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"claims": claims, "total": total, "offset": offset, "limit": limit}, "success")
}

// DeleteDocumentGraph handles DELETE /documents/<document_id>/structure/graph — delete document structure graph.
func (h *DatasetArtifactHandler) DeleteDocumentGraph(c *gin.Context) {
	common.StartOperationLog(c, "delete_dataset_document_graph")
	defer common.FinishOperationLog(c)

	_, code, msg := GetUser(c)
	if code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return
	}
	datasetID := c.Param("dataset_id")
	documentID := c.Param("document_id")
	kb, err := h.datasetSvc.GetKnowledgebaseByID(c.Request.Context(), datasetID)
	if err != nil || kb == nil {
		if err != nil && !dao.IsNotFoundErr(err) {
			common.RespondError(c, common.CodeServerError, "failed to resolve dataset")
		} else {
			common.RespondError(c, common.CodeNotFound, "dataset not found")
		}
		return
	}
	if err := checkDocumentGraphWrite(c, documentID); err != nil {
		respondPermissionError(c, err, true)
		return
	}
	n, err := h.svc.DeleteDocumentGraph(c.Request.Context(), kb.TenantID, datasetID, documentID)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"deleted": n}, "success")
}

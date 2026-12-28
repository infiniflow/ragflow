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

package handler

import (
	"errors"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/permission"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

// CompilationTemplateGroupHandler serves the knowledge-compilation template
// group REST APIs. It mirrors the Python compilation_template_group_api blueprint.
type CompilationTemplateGroupHandler struct {
	compilationTemplateGroupService *service.CompilationTemplateGroupService
}

// NewCompilationTemplateGroupHandler creates a CompilationTemplateGroupHandler.
func NewCompilationTemplateGroupHandler(svc *service.CompilationTemplateGroupService) *CompilationTemplateGroupHandler {
	return &CompilationTemplateGroupHandler{compilationTemplateGroupService: svc}
}

// List returns compilation template groups selected by the requested user with
// their nested templates and pagination.
//
//	@Summary List compilation template groups
//	@Tags compilation template group
//	@Security ApiKeyAuth
//	@Param keywords query string false "name keyword filter"
//	@Param scope query string false "scope filter (file|dataset)"
//	@Param access_user_id query string false "user ID used to determine the group query scope (defaults to the current user)"
//	@Param page query int false "page number" default(1)
//	@Param page_size query int false "items per page" default(30)
//	@Param orderby query string false "order field" default(create_time)
//	@Param sort query string false "ordered terms, column:direction separated by commas, such as name:asc,create_time:desc. Takes precedence over orderby and desc"
//	@Param desc query bool false "descending" default(true)
//	@Success 200 {object} map[string]interface{}
//	@Router /v1/compilation-template-groups [get]
func (h *CompilationTemplateGroupHandler) List(c *gin.Context) {
	if !requireRoleAction(c, "agent", permission.ActionRead) {
		return
	}
	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	keywords := c.Query("keywords")
	scope := c.Query("scope")
	ctx := c.Request.Context()
	accessUserID := c.Query("access_user_id")
	orderby := c.DefaultQuery("orderby", "create_time")
	desc := !strings.EqualFold(c.DefaultQuery("desc", "true"), "false")
	terms := orderTermsFromQuery(c, orderby, desc)

	groups, err := h.compilationTemplateGroupService.ListSaved(ctx, accessUserID, keywords, scope, terms)
	if err != nil {
		common.RespondError(c, common.CodeExceptionError, err.Error())
		return
	}
	total := len(groups)
	if page > 0 && pageSize > 0 {
		start := (page - 1) * pageSize
		if start >= total {
			groups = []*service.GroupListItem{}
		} else {
			end := start + pageSize
			if end > total {
				end = total
			}
			groups = groups[start:end]
		}
	}
	common.RespondSuccess(c, gin.H{"groups": groups, "total": total}, "success")
}

// Get returns a single compilation template group.
//
//	@Summary Get compilation template group
//	@Tags compilation template group
//	@Security ApiKeyAuth
//	@Param group_id path string true "group id"
//	@Success 200 {object} map[string]interface{}
//	@Router /v1/compilation-template-groups/{group_id} [get]
func (h *CompilationTemplateGroupHandler) Get(c *gin.Context) {
	if !requireRoleAction(c, "agent", permission.ActionRead) {
		return
	}
	id := c.Param("group_id")
	group, err := h.compilationTemplateGroupService.GetSaved(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, permission.ErrPermissionDenied) {
			common.RespondError(c, common.CodeForbidden, "Permission denied")
			return
		}
		common.RespondError(c, common.CodeExceptionError, err.Error())
		return
	}
	if group == nil {
		common.RespondError(c, common.CodeNotFound, "Cannot find compilation template group "+id+".")
		return
	}
	common.RespondSuccess(c, group, "success")
}

// Save creates a new compilation template group with its child templates.
//
//	@Summary Save compilation template group
//	@Tags compilation template group
//	@Security ApiKeyAuth
//	@Param request body service.GroupRequest true "group payload"
//	@Success 200 {object} map[string]interface{}
//	@Router /v1/compilation-template-groups [post]
func (h *CompilationTemplateGroupHandler) Save(c *gin.Context) {
	common.StartOperationLog(c, "create_compilation_template_group")
	defer common.FinishOperationLog(c)
	if !requireRoleAction(c, "agent", permission.ActionWrite) {
		return
	}
	user, errorCode, err := billingQuotaUser(c)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}
	if !billingEnforceApps(c, activeRequestTenantID(c, user.ID)) {
		return
	}

	var req service.GroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	if err := service.ValidateGroupRequest(&req); err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	group, err := h.compilationTemplateGroupService.CreateGroup(c.Request.Context(), &req)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	common.SetOperationResource(c, "compilation_template_group_id", group.ID)
	common.RespondSuccess(c, group, "success")
}

// Update applies a partial update to a compilation template group.
//
//	@Summary Update compilation template group
//	@Tags compilation template group
//	@Security ApiKeyAuth
//	@Param group_id path string true "group id"
//	@Param request body service.GroupRequest true "group payload"
//	@Success 200 {object} map[string]interface{}
//	@Router /v1/compilation-template-groups/{group_id} [put]
func (h *CompilationTemplateGroupHandler) Update(c *gin.Context) {
	common.StartOperationLog(c, "update_compilation_template_group")
	defer common.FinishOperationLog(c)
	if !requireRoleAction(c, "agent", permission.ActionWrite) {
		return
	}

	id := c.Param("group_id")
	common.SetOperationResource(c, "compilation_template_group_id", id)
	var req service.GroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	if err := service.ValidateGroupRequest(&req); err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if req.Name != "" {
		nameExists, nerr := h.compilationTemplateGroupService.NameExists(c.Request.Context(), req.Name, id)
		if nerr != nil {
			common.RespondError(c, common.CodeExceptionError, nerr.Error())
			return
		}
		if nameExists {
			common.RespondError(c, common.CodeDataError, "Duplicated compilation template group name.")
			return
		}
	}
	group, err := h.compilationTemplateGroupService.UpdateGroup(c.Request.Context(), id, &req)
	if err != nil {
		if errors.Is(err, permission.ErrPermissionDenied) {
			common.RespondError(c, common.CodeForbidden, "Permission denied")
			return
		}
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	if group == nil {
		common.RespondError(c, common.CodeNotFound, "Cannot find compilation template group "+id+".")
		return
	}
	common.RespondSuccess(c, group, "success")
}

// ApplyOntologyFix applies one confirmed edit from the compile-quality ledger to
// an ontology template (widen a declaration, or declare an observed property)
// and saves it through the ordinary group-update path.
//
// The edit vocabulary is closed and validated server-side: the ledger proposes,
// this endpoint is what decides whether the proposal is one the template can
// take. Re-compiling the affected documents is the client's next step.
//
//	@Summary Apply one ontology template fix
//	@Tags compilation template group
//	@Security ApiKeyAuth
//	@Param template_id path string true "compilation template id"
//	@Router /compilation-templates/:template_id/ontology-fix [post]
func (h *CompilationTemplateGroupHandler) ApplyOntologyFix(c *gin.Context) {
	_, code, msg := GetUser(c)
	if code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return
	}
	templateID := c.Param("template_id")
	// The ledger applies what the reader selected as one batch, because the
	// expensive part is the re-compile that follows it, not the edit. A single
	// edit is accepted too, so one line can still be applied on its own.
	var req struct {
		Fixes []service.OntologyFixRequest `json:"fixes"`
		service.OntologyFixRequest
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	fixes := req.Fixes
	if len(fixes) == 0 {
		fixes = []service.OntologyFixRequest{req.OntologyFixRequest}
	}
	template, err := h.compilationTemplateGroupService.ApplyOntologyFixes(c.Request.Context(), templateID, fixes)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	common.RespondSuccess(c, template, "success")
}

// Delete soft-deletes a compilation template group and its children.
//
//	@Summary Delete compilation template group
//	@Tags compilation template group
//	@Security ApiKeyAuth
//	@Param group_id path string true "group id"
//	@Success 200 {object} map[string]interface{}
//	@Router /v1/compilation-template-groups/{group_id} [delete]
func (h *CompilationTemplateGroupHandler) Delete(c *gin.Context) {
	common.StartOperationLog(c, "delete_compilation_template_group")
	defer common.FinishOperationLog(c)
	if !requireRoleAction(c, "agent", permission.ActionWrite) {
		return
	}

	id := c.Param("group_id")
	common.SetOperationResource(c, "compilation_template_group_id", id)
	ok, err := h.compilationTemplateGroupService.DeleteGroup(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, permission.ErrPermissionDenied) {
			common.RespondError(c, common.CodeForbidden, "Permission denied")
			return
		}
		common.RespondError(c, common.CodeExceptionError, err.Error())
		return
	}
	if !ok {
		common.RespondError(c, common.CodeNotFound, "Cannot find compilation template group "+id+".")
		return
	}
	common.RespondSuccess(c, nil, "success")
}

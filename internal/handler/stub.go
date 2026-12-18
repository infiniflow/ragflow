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

//go:build !ee

package handler

import (
	"context"
	"errors"
	"net/http"
	"ragflow/internal/license"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	pipelinepkg "ragflow/internal/ingestion/pipeline"

	"github.com/gin-gonic/gin"
)

func filterSearchResponse(*gin.Context, *[]map[string]interface{}, *[]map[string]interface{}) bool {
	return true
}

func (*ProviderHandler) requireModelProviderFeature(*gin.Context) bool { return true }

func filterDifyRecords(context.Context, []difyRecord) error { return nil }

func filterChunkResponse(_ context.Context, data any) (any, error) { return data, nil }

func allowAPIKeyCreation(_ *gin.Context) bool { return true }

// billingQuotaUser resolves the caller that the plan quota applies to.
func billingQuotaUser(c *gin.Context) (*entity.User, common.ErrorCode, error) {
	user, code, message := GetUser(c)
	if code != common.CodeSuccess {
		return nil, code, errors.New(message)
	}
	return user, code, nil
}

// billingEnforceApps admits every new application: the community edition has
// no plan quota.
func billingEnforceApps(_ *gin.Context, _ string) bool { return true }

// billingEnforceStorage admits every upload: the community edition has no
// storage quota.
func billingEnforceStorage(_ *gin.Context, _ string, _ int64) bool { return true }

// isOAuthLoginNoRoute reports the OAuth login URL with an empty channel: the
// Python API resolves it to a Werkzeug MethodNotAllowed, and the community
// edition has no OAuth routes, so HandleNoRoute has to reproduce that body.
func isOAuthLoginNoRoute(c *gin.Context) bool {
	return c.Request.Method == http.MethodGet && c.Request.URL.Path == "/api/v1/auth/login/"
}

// issueUserAccessToken mints the access token returned after a successful
// login.
func issueUserAccessToken(_ context.Context, user *entity.User, secretKey string) (string, error) {
	if user == nil || user.AccessToken == nil {
		return "", errors.New("user access token is missing")
	}
	return common.DumpAccessToken(*user.AccessToken, "", secretKey)
}

// eeNotImplemented answers an enterprise-only endpoint in the community
// edition. The route stays registered so clients see "not implemented" rather
// than "not found".
func eeNotImplemented(c *gin.Context, feature string) {
	common.RespondError(c, common.CodeNotImplemented, feature+" not implemented")
}

func (h *SystemHandler) GetEnableAdmin(c *gin.Context) { eeNotImplemented(c, "EnableAdmin") }
func (h *SystemHandler) GetCores(c *gin.Context)       { eeNotImplemented(c, "Get cores") }
func (h *SystemHandler) SetCores(c *gin.Context)       { eeNotImplemented(c, "Set cores") }
func (h *SystemHandler) GetMemory(c *gin.Context)      { eeNotImplemented(c, "Get memory") }
func (h *SystemHandler) SetMemory(c *gin.Context)      { eeNotImplemented(c, "Set memory") }
func (h *SystemHandler) GetConcurrency(c *gin.Context) { eeNotImplemented(c, "Get concurrency") }
func (h *SystemHandler) SetConcurrency(c *gin.Context) { eeNotImplemented(c, "Set concurrency") }
func (h *SystemHandler) GetQuota(c *gin.Context)       { eeNotImplemented(c, "Get quota") }

func (h *UserHandler) IsAdmin(c *gin.Context) { eeNotImplemented(c, "IsAdmin") }
func (h *UserHandler) GetMeta(c *gin.Context) { eeNotImplemented(c, "GetMeta") }

func (h *ProviderHandler) CreateModelGroup(c *gin.Context) { eeNotImplemented(c, "CreateModelGroup") }
func (h *ProviderHandler) ListModelGroups(c *gin.Context)  { eeNotImplemented(c, "ListModelGroups") }
func (h *ProviderHandler) DeleteModelGroup(c *gin.Context) { eeNotImplemented(c, "DeleteModelGroup") }
func (h *ProviderHandler) ShowModelGroup(c *gin.Context)   { eeNotImplemented(c, "ShowModelGroup") }
func (h *ProviderHandler) AddModelToGroup(c *gin.Context)  { eeNotImplemented(c, "AddModelToGroup") }
func (h *ProviderHandler) RemoveModelFromGroup(c *gin.Context) {
	eeNotImplemented(c, "RemoveModelFromGroup")
}

func (h *StatsHandler) GetModelStats(c *gin.Context) { eeNotImplemented(c, "GetModelStats") }
func (h *StatsHandler) GetGroupStats(c *gin.Context) { eeNotImplemented(c, "GetGroupStats") }

func documentOperatorPermissions(context.Context, []*entity.DocumentListItem) (map[string]int32, error) {
	return nil, nil
}

func documentOperatorPermission(context.Context, string) (int32, error) {
	return 0, nil
}

type pipelinePreviewHandler struct{}

func (h *AgentHandler) initPipelinePreview() {}

func (h *AgentHandler) runPipelinePreview(c *gin.Context, _ *entity.User, _ *agentChatCompletionsRequest) {
	respondFeatureDisabled(c, license.ErrFeatureDisabled)
}

func (h *AgentHandler) mergePipelinePreviewResult(context.Context, string, string, any) {}

func filterLicensedPipelines(catalog *pipelinepkg.BuiltinPipelineListResponse) *pipelinepkg.BuiltinPipelineListResponse {
	return catalog
}

// parserConfigDefaultsFromRequest returns none: the community edition keeps no
// version history, so there is nothing to compare the saved settings against
// and the request body is not read at all.
func parserConfigDefaultsFromRequest(_ *gin.Context) (entity.JSONMap, error) {
	return nil, nil
}

// recordWikiPageEditVersionEE does nothing in the community edition: wiki page
// history is an enterprise feature, and the page body itself was already saved
// by the caller.
func recordWikiPageEditVersionEE(_ context.Context, _ wikiPageEditVersionInput) error {
	return nil
}

// UpdateDocumentGraph is only available in the enterprise edition.
func (h *DatasetArtifactHandler) UpdateDocumentGraph(c *gin.Context) {
	common.StartOperationLog(c, "update_dataset_document_graph")
	defer common.FinishOperationLog(c)

	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	common.RespondError(c, common.CodeForbidden, "document graph editing is only available in the enterprise edition")
}

// DeleteDocumentGraph is only available in the enterprise edition.
func (h *DatasetArtifactHandler) DeleteDocumentGraph(c *gin.Context) {
	common.StartOperationLog(c, "delete_dataset_document_graph")
	defer common.FinishOperationLog(c)

	_, tenantID, _ := h.datasetOwner(c, c.Param("dataset_id"))
	if tenantID == "" {
		return
	}
	common.RespondError(c, common.CodeForbidden, "document graph editing is only available in the enterprise edition")
}

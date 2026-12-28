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

//go:build desktop

package handler

import (
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	dslpkg "ragflow/internal/agent/dsl"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

// Desktop Studio keeps knowledge-compilation templates and ingestion
// pipelines, but not workflow canvases or the workflow runtime. These methods
// provide the small dataflow-canvas API surface the Studio pipeline list and
// pipeline editor need. They are desktop-only so the server implementation and
// its route table stay unchanged.
const desktopDataflowCanvasCategory = "dataflow_canvas"

type desktopPipelineCreateRequest struct {
	Title          *string        `json:"title"`
	Description    *string        `json:"description"`
	Avatar         *string        `json:"avatar"`
	DSL            entity.JSONMap `json:"dsl"`
	CanvasType     *string        `json:"canvas_type"`
	CanvasCategory string         `json:"canvas_category"`
	Permission     string         `json:"permission"`
	Tags           string         `json:"tags"`
}

type desktopPipelineListItem struct {
	ID                 string  `json:"id"`
	Avatar             *string `json:"avatar,omitempty"`
	UserID             string  `json:"user_id"`
	TenantID           *string `json:"tenant_id,omitempty"`
	Tags               string  `json:"tags"`
	Title              *string `json:"title,omitempty"`
	Permission         string  `json:"permission"`
	Release            bool    `json:"release"`
	Description        *string `json:"description,omitempty"`
	CanvasType         *string `json:"canvas_type,omitempty"`
	CanvasCategory     string  `json:"canvas_category"`
	CreateTime         *int64  `json:"create_time,omitempty"`
	UpdateTime         *int64  `json:"update_time,omitempty"`
	ReleaseTime        *int64  `json:"release_time,omitempty"`
	Nickname           string  `json:"nickname,omitempty"`
	OperatorPermission int32   `json:"operator_permission,omitempty"`
}

type desktopPipelineDetail struct {
	ID                 string         `json:"id"`
	Avatar             *string        `json:"avatar,omitempty"`
	UserID             string         `json:"user_id"`
	TenantID           string         `json:"tenant_id"`
	Tags               string         `json:"tags"`
	Title              *string        `json:"title,omitempty"`
	Permission         string         `json:"permission"`
	Release            bool           `json:"release"`
	Description        *string        `json:"description,omitempty"`
	CanvasType         *string        `json:"canvas_type,omitempty"`
	CanvasCategory     string         `json:"canvas_category"`
	DSL                entity.JSONMap `json:"dsl,omitempty"`
	CreateTime         *int64         `json:"create_time,omitempty"`
	CreateDate         any            `json:"create_date,omitempty"`
	UpdateTime         *int64         `json:"update_time,omitempty"`
	UpdateDate         any            `json:"update_date,omitempty"`
	LastPublishTime    *int64         `json:"last_publish_time,omitempty"`
	Nickname           string         `json:"nickname,omitempty"`
	OperatorPermission int32          `json:"operator_permission,omitempty"`
}

func desktopPipelineUser(ctx *gin.Context) (string, string) {
	userID := permission.UserIDFromContext(ctx.Request.Context())
	tenantID := permission.TenantIDFromContext(ctx.Request.Context())
	if tenantID == "" {
		tenantID = userID
	}
	return userID, tenantID
}

func desktopPipelinePermissions() int32 {
	return permission.ResourcePermissionRead |
		permission.ResourcePermissionWrite |
		permission.ResourcePermissionManage |
		permission.ResourcePermissionOwner
}

func loadDesktopPipeline(ctx *gin.Context, canvasID, userID string) (*entity.UserCanvas, error) {
	var row entity.UserCanvas
	err := dao.DB.WithContext(ctx.Request.Context()).
		Where("id = ? AND user_id = ? AND canvas_category = ?", canvasID, userID, desktopDataflowCanvasCategory).
		Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, dao.ErrUserCanvasNotFound
		}
		return nil, err
	}
	return &row, nil
}

func desktopPipelineLastPublishTime(ctx *gin.Context, canvasID string) *int64 {
	var version entity.UserCanvasVersion
	err := dao.DB.WithContext(ctx.Request.Context()).
		Where("user_canvas_id = ? AND release = ?", canvasID, true).
		Order("create_time DESC, id DESC").
		Take(&version).Error
	if err != nil {
		return nil
	}
	if version.UpdateTime != nil {
		return version.UpdateTime
	}
	return version.CreateTime
}

func desktopPipelineNickname(ctx *gin.Context) string {
	user, code, _ := GetUser(ctx)
	if code == common.CodeSuccess && user != nil {
		return user.Nickname
	}
	return ""
}

func toDesktopPipelineDetail(ctx *gin.Context, row *entity.UserCanvas) *desktopPipelineDetail {
	row.DSL = dslpkg.NormalizeForCanvas(row.DSL)
	return &desktopPipelineDetail{
		ID:                 row.ID,
		Avatar:             row.Avatar,
		UserID:             row.UserID,
		TenantID:           row.EffectiveTenantID(),
		Tags:               row.Tags,
		Title:              row.Title,
		Permission:         row.Permission,
		Release:            row.Release,
		Description:        row.Description,
		CanvasType:         row.CanvasType,
		CanvasCategory:     row.CanvasCategory,
		DSL:                row.DSL,
		CreateTime:         row.CreateTime,
		CreateDate:         row.CreateDate,
		UpdateTime:         row.UpdateTime,
		UpdateDate:         row.UpdateDate,
		LastPublishTime:    desktopPipelineLastPublishTime(ctx, row.ID),
		Nickname:           desktopPipelineNickname(ctx),
		OperatorPermission: desktopPipelinePermissions(),
	}
}

// ListAgents implements Studio's pipeline list on desktop. Only dataflow
// canvases owned by the desktop user are exposed; workflow canvases are not
// visible through this endpoint.
func (h *AgentHandler) ListAgents(c *gin.Context) {
	userID, _ := desktopPipelineUser(c)
	if userID == "" {
		common.RespondError(c, common.CodeUnauthorized, "User not found")
		return
	}
	if c.Query("type") == "filter" {
		common.RespondSuccess(c, gin.H{
			"filter": gin.H{
				"owner":           []any{},
				"canvas_category": []any{},
				"permission":      []any{},
			},
			"total": 0,
		}, "success")
		return
	}
	category := strings.TrimSpace(c.Query("canvas_category"))
	if category != "" && category != desktopDataflowCanvasCategory {
		common.RespondSuccess(c, gin.H{"canvas": []desktopPipelineListItem{}, "total": 0}, "success")
		return
	}
	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 30
	}
	query := dao.DB.WithContext(c.Request.Context()).Model(&entity.UserCanvas{}).
		Where("user_id = ? AND canvas_category = ?", userID, desktopDataflowCanvasCategory)
	if keywords := strings.TrimSpace(c.Query("keywords")); keywords != "" {
		query = query.Where("title LIKE ?", "%"+keywords+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	var rows []entity.UserCanvas
	if err := query.Order("update_time DESC, create_time DESC, id ASC").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	nickname := desktopPipelineNickname(c)
	items := make([]desktopPipelineListItem, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		items = append(items, desktopPipelineListItem{
			ID:                 row.ID,
			Avatar:             row.Avatar,
			UserID:             row.UserID,
			TenantID:           row.TenantID,
			Tags:               row.Tags,
			Title:              row.Title,
			Permission:         row.Permission,
			Release:            row.Release,
			Description:        row.Description,
			CanvasType:         row.CanvasType,
			CanvasCategory:     row.CanvasCategory,
			CreateTime:         row.CreateTime,
			UpdateTime:         row.UpdateTime,
			ReleaseTime:        desktopPipelineLastPublishTime(c, row.ID),
			Nickname:           nickname,
			OperatorPermission: desktopPipelinePermissions(),
		})
	}
	common.RespondSuccess(c, gin.H{"canvas": items, "total": total}, "success")
}

// CreateAgent creates a dataflow pipeline canvas for Studio.
func (h *AgentHandler) CreateAgent(c *gin.Context) {
	userID, tenantID := desktopPipelineUser(c)
	if userID == "" {
		common.RespondError(c, common.CodeUnauthorized, "User not found")
		return
	}
	var req desktopPipelineCreateRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.UseNumber()
	if err := decoder.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	if req.CanvasCategory != "" && req.CanvasCategory != desktopDataflowCanvasCategory {
		common.RespondError(c, common.CodeArgumentError, "desktop only supports ingestion pipelines")
		return
	}
	if req.Title == nil || strings.TrimSpace(*req.Title) == "" {
		common.RespondError(c, common.CodeArgumentError, "no title in request")
		return
	}
	title := strings.TrimSpace(*req.Title)
	if err := common.ValidateNameRunes(title, common.NameLimit255); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	if req.DSL == nil {
		common.RespondError(c, common.CodeArgumentError, "no DSL data in request")
		return
	}
	canvasDAO := dao.NewUserCanvasDAO()
	var err error
	title, err = common.UniqueName(title, common.NameLimit255, func(candidate string) (bool, error) {
		return canvasDAO.TitleExists(c.Request.Context(), dao.DB, userID, desktopDataflowCanvasCategory, candidate, "")
	})
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	req.Title = &title
	req.DSL = dslpkg.NormalizeForCanvas(req.DSL)
	if req.CanvasCategory == "" {
		req.CanvasCategory = desktopDataflowCanvasCategory
	}
	if req.Permission == "" {
		req.Permission = "me"
	}
	row := &entity.UserCanvas{
		ID:             common.GenerateUUID(),
		Avatar:         req.Avatar,
		UserID:         userID,
		TenantID:       &tenantID,
		Tags:           req.Tags,
		Title:          req.Title,
		Permission:     strings.ToLower(strings.TrimSpace(req.Permission)),
		Description:    req.Description,
		CanvasType:     req.CanvasType,
		CanvasCategory: desktopDataflowCanvasCategory,
		DSL:            req.DSL,
	}
	if err := canvasDAO.Create(c.Request.Context(), dao.DB, row); err != nil {
		if dao.IsDuplicateKeyErr(err) {
			common.RespondError(c, common.CodeDataError, title+" already exists.")
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, row, "success")
}

// GetAgent returns one dataflow pipeline canvas for the editor.
func (h *AgentHandler) GetAgent(c *gin.Context) {
	userID, _ := desktopPipelineUser(c)
	row, err := loadDesktopPipeline(c, c.Param("canvas_id"), userID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, "Make sure you have permission to access the agent.")
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, toDesktopPipelineDetail(c, row), "success")
}

// UpdateAgent saves the draft DSL/version for a pipeline editor.
func (h *AgentHandler) UpdateAgent(c *gin.Context) {
	userID, _ := desktopPipelineUser(c)
	row, err := loadDesktopPipeline(c, c.Param("canvas_id"), userID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, "Make sure you have permission to access the agent.")
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	var patch map[string]interface{}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.UseNumber()
	if err := decoder.Decode(&patch); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	if patch == nil {
		patch = map[string]interface{}{}
	}
	if value, ok := patch["canvas_category"]; ok && value != nil {
		if category, ok := value.(string); ok && category != "" && category != desktopDataflowCanvasCategory {
			common.RespondError(c, common.CodeArgumentError, "desktop only supports ingestion pipelines")
			return
		}
	}
	if value, ok := patch["title"]; ok && value != nil {
		title, ok := value.(string)
		if !ok {
			common.RespondError(c, common.CodeArgumentError, "title must be a string")
			return
		}
		title = strings.TrimSpace(title)
		if err := common.ValidateNameRunes(title, common.NameLimit255); err != nil {
			common.RespondError(c, common.CodeArgumentError, err.Error())
			return
		}
		exists, err := dao.NewUserCanvasDAO().TitleExists(c.Request.Context(), dao.DB, userID, desktopDataflowCanvasCategory, title, row.ID)
		if err != nil {
			common.RespondError(c, common.CodeServerError, err.Error())
			return
		}
		if exists {
			common.RespondError(c, common.CodeDataError, title+" already exists.")
			return
		}
		row.Title = &title
	}
	if value, ok := patch["description"]; ok && value != nil {
		description, ok := value.(string)
		if !ok {
			common.RespondError(c, common.CodeArgumentError, "description must be a string")
			return
		}
		row.Description = &description
	}
	if value, ok := patch["avatar"]; ok && value != nil {
		avatar, ok := value.(string)
		if !ok {
			common.RespondError(c, common.CodeArgumentError, "avatar must be a string")
			return
		}
		row.Avatar = &avatar
	}
	if value, ok := patch["permission"]; ok && value != nil {
		if permissionValue, ok := value.(string); ok {
			row.Permission = strings.ToLower(strings.TrimSpace(permissionValue))
		}
	}
	if value, ok := patch["canvas_type"]; ok && value != nil {
		if canvasType, ok := value.(string); ok {
			row.CanvasType = &canvasType
		}
	}
	if value, ok := patch["dsl"]; ok && value != nil {
		var dslMap map[string]interface{}
		switch typed := value.(type) {
		case map[string]interface{}:
			dslMap = typed
		case entity.JSONMap:
			dslMap = typed
		default:
			common.RespondError(c, common.CodeArgumentError, "dsl must be an object")
			return
		}
		row.DSL = dslpkg.NormalizeForCanvas(entity.JSONMap(dslMap))
	}
	release := false
	if value, ok := patch["release"]; ok && value != nil {
		switch typed := value.(type) {
		case bool:
			release = typed
		case string:
			release = typed != ""
		}
	}
	row.Release = release
	autosave := false
	if value, ok := patch["autosave"]; ok && value != nil {
		switch typed := value.(type) {
		case bool:
			autosave = typed
		case string:
			autosave = typed != "" && typed != "false"
		}
	}
	var aliasPtr *string
	if value, ok := patch["alias"]; ok && value != nil {
		alias, ok := value.(string)
		if !ok {
			common.RespondError(c, common.CodeArgumentError, "alias must be a string")
			return
		}
		alias = strings.TrimSpace(alias)
		if alias != "" {
			if err := common.ValidateAliasRunes(alias, common.NameLimit255); err != nil {
				common.RespondError(c, common.CodeArgumentError, err.Error())
				return
			}
			aliasPtr = &alias
		}
	}
	err = dao.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(row).Error; err != nil {
			return err
		}
		if autosave {
			return nil
		}
		version := &entity.UserCanvasVersion{
			ID:           common.GenerateUUID(),
			UserCanvasID: row.ID,
			Title:        row.Title,
			Description:  row.Description,
			Alias:        aliasPtr,
			Release:      release,
			DSL:          row.DSL,
		}
		return tx.Create(version).Error
	})
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"update_time": row.UpdateTime}, "success")
}

// DeleteAgent removes a dataflow pipeline and its versions.
func (h *AgentHandler) DeleteAgent(c *gin.Context) {
	userID, _ := desktopPipelineUser(c)
	canvasID := c.Param("canvas_id")
	if _, err := loadDesktopPipeline(c, canvasID, userID); err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, "Only the owner of the agent is authorized for this operation.")
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	err := dao.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_canvas_id = ?", canvasID).Delete(&entity.UserCanvasVersion{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", canvasID).Delete(&entity.UserCanvas{}).Error
	})
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, nil, "success")
}

// ListVersions returns saved DSL versions for a dataflow pipeline.
func (h *AgentHandler) ListVersions(c *gin.Context) {
	userID, _ := desktopPipelineUser(c)
	canvasID := c.Param("canvas_id")
	if _, err := loadDesktopPipeline(c, canvasID, userID); err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, "Make sure you have permission to access the agent.")
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	versions, err := dao.NewUserCanvasVersionDAO().ListByCanvasID(c.Request.Context(), dao.DB, canvasID)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	if versions == nil {
		versions = []*entity.UserCanvasVersion{}
	}
	common.RespondSuccess(c, versions, "success")
}

// GetVersion returns one saved pipeline version.
func (h *AgentHandler) GetVersion(c *gin.Context) {
	userID, _ := desktopPipelineUser(c)
	canvasID := c.Param("canvas_id")
	if _, err := loadDesktopPipeline(c, canvasID, userID); err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, "Make sure you have permission to access the agent.")
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	version, err := dao.NewUserCanvasVersionDAO().GetByID(c.Request.Context(), dao.DB, c.Param("version_id"))
	if err != nil || version == nil || version.UserCanvasID != canvasID {
		common.RespondError(c, common.CodeDataError, "version not found")
		return
	}
	version.DSL = dslpkg.NormalizeForCanvas(version.DSL)
	common.RespondSuccess(c, version, "success")
}

// PatchVersion updates a version alias/metadata.
func (h *AgentHandler) PatchVersion(c *gin.Context) {
	userID, _ := desktopPipelineUser(c)
	canvasID := c.Param("canvas_id")
	if _, err := loadDesktopPipeline(c, canvasID, userID); err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, "Make sure you have permission to access the agent.")
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	var req struct {
		Alias       *string `json:"alias"`
		Title       *string `json:"title"`
		Description *string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	versionID := c.Param("version_id")
	var existing entity.UserCanvasVersion
	if err := dao.DB.WithContext(c.Request.Context()).Where("id = ? AND user_canvas_id = ?", versionID, canvasID).Take(&existing).Error; err != nil {
		common.RespondError(c, common.CodeDataError, "version not found")
		return
	}
	updates := map[string]interface{}{}
	if req.Alias != nil {
		alias := strings.TrimSpace(*req.Alias)
		if alias != "" {
			if err := common.ValidateAliasRunes(alias, common.NameLimit255); err != nil {
				common.RespondError(c, common.CodeArgumentError, err.Error())
				return
			}
			updates["alias"] = alias
		} else {
			updates["alias"] = nil
		}
	}
	if req.Title != nil {
		updates["title"] = *req.Title
	}
	if req.Description != nil {
		updates["description"] = *req.Description
	}
	if len(updates) > 0 {
		if err := dao.DB.WithContext(c.Request.Context()).Model(&entity.UserCanvasVersion{}).Where("id = ?", versionID).Updates(updates).Error; err != nil {
			common.RespondError(c, common.CodeServerError, err.Error())
			return
		}
	}
	common.RespondSuccess(c, nil, "success")
}

// DeleteVersion removes a saved pipeline version.
func (h *AgentHandler) DeleteVersion(c *gin.Context) {
	userID, _ := desktopPipelineUser(c)
	canvasID := c.Param("canvas_id")
	if _, err := loadDesktopPipeline(c, canvasID, userID); err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, "Make sure you have permission to access the agent.")
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	result := dao.DB.WithContext(c.Request.Context()).
		Where("id = ? AND user_canvas_id = ?", c.Param("version_id"), canvasID).
		Delete(&entity.UserCanvasVersion{})
	if result.Error != nil {
		common.RespondError(c, common.CodeServerError, result.Error.Error())
		return
	}
	if result.RowsAffected == 0 {
		common.RespondError(c, common.CodeDataError, "version not found")
		return
	}
	common.RespondSuccess(c, nil, "success")
}

// ApplyVersion restores a saved pipeline version into the live draft.
func (h *AgentHandler) ApplyVersion(c *gin.Context) {
	userID, _ := desktopPipelineUser(c)
	canvasID := c.Param("canvas_id")
	row, err := loadDesktopPipeline(c, canvasID, userID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, "Make sure you have permission to access the agent.")
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	version, err := dao.NewUserCanvasVersionDAO().GetByID(c.Request.Context(), dao.DB, c.Param("version_id"))
	if err != nil || version == nil || version.UserCanvasID != canvasID {
		common.RespondError(c, common.CodeDataError, "version not found")
		return
	}
	row.DSL = dslpkg.NormalizeForCanvas(version.DSL)
	if err := dao.NewUserCanvasDAO().Update(c.Request.Context(), dao.DB, row); err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, nil, "success")
}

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

package admin

import (
	"context"
	"errors"
	"net/http"

	"ragflow/internal/common"
	"ragflow/internal/server"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// SetupEERouter returns the community admin handler.
func SetupEERouter(engine *gin.Engine) http.Handler { return engine }

func (h *Handler) resolveAdminIdentity(c *gin.Context, token string) (*service.AuthIdentity, common.ErrorCode, error) {
	return h.userService.ResolveAccessToken(c.Request.Context(), token)
}

// RegisterEERouter registers no enterprise admin routes in the community
// edition.
func RegisterEERouter(protected *gin.RouterGroup, r *Router) {}

func checkAdminPasswordChangeTarget(_, _ string) error { return nil }

func passwordChangeErrorCode(_ error) common.ErrorCode { return common.CodeServerError }

// AppendServiceList adds no enterprise service entries.
func AppendServiceList(serviceInfos []*common.BaseMessage) []*common.BaseMessage {
	return serviceInfos
}

// GetEEServicesStatus reports no enterprise services in the community edition.
func (s *Service) GetEEServicesStatus(ctx context.Context) []ServiceStatus { return nil }

// ListUsersEE reports that per-user billing and quota filters are an
// enterprise capability.
func (s *Service) ListUsersEE(ctx context.Context, pageIndex, pageSize int, name string, status, sort, orderBy, plan string, top, days int, quota *int) ([]map[string]interface{}, int64, error) {
	return nil, 0, errors.New("listing users with plan and quota filters is only available in the enterprise edition")
}

// UpdateServer records the heartbeat in the server store. The community
// edition has no license state to reconcile, but reporting CodeLicenseValid
// keeps the shared client and admin contract intact: AdminClient.SendHeartbeat
// treats any other code as a failure.
func UpdateServer(serverName string, status *common.BaseMessage) (common.ErrorCode, map[string]interface{}, string) {
	if err := GlobalServerStore.UpdateServerInfo(serverName, status); err != nil {
		return common.CodeErrorServerStatus, nil, err.Error()
	}
	return common.CodeLicenseValid, map[string]interface{}{}, ""
}

// CheckClientStatus accepts every heartbeat: the community edition has no
// license to reconcile.
func CheckClientStatus(serverName string, status *common.BaseMessage) error { return nil }

// InitLicense is a no-op: the community edition has no license.
func InitLicense(ctx context.Context) error { return nil }

// CheckServicePeriodically is a no-op: the community edition has no license
// expiry to watch.
func CheckServicePeriodically() {
	GlobalServerStore.CleanupStaleStatuses(server.GetConfig().GetHeartbeatInterval() * 10)
}

func startMetrics(context.Context) func() { return func() {} }

func deleteEvaluationsEE(context.Context, *gorm.DB, string, string, *DeleteUserResult) error {
	return nil
}

func deleteFileCommitsEE(context.Context, *gorm.DB, string, []string, []string, *DeleteUserResult) error {
	return nil
}

func deleteUserBotExecutionAccessEE(context.Context, *gorm.DB, []string, []string, []string) error {
	return nil
}

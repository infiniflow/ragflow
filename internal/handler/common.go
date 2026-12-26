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
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

// activeRequestTenantID returns the tenant the request is operating in. The
// auth middleware attaches the validated active tenant to the request; callers
// without tenant context fall back to the supplied personal tenant/user ID.
func activeRequestTenantID(c *gin.Context, fallback string) string {
	if c != nil {
		if tenantID := strings.TrimSpace(c.GetString("tenant_id")); tenantID != "" {
			return tenantID
		}
		if c.Request != nil {
			if tenantID := strings.TrimSpace(permission.TenantIDFromContext(c.Request.Context())); tenantID != "" {
				return tenantID
			}
		}
	}
	return strings.TrimSpace(fallback)
}

func permissionErrorResult(err error, hideResource bool) (common.ErrorCode, string) {
	normalize := permissionresponse.Normalize
	if hideResource {
		normalize = permissionresponse.NormalizeHidden
	}
	code, normalizedErr := normalize(err)
	return code, normalizedErr.Error()
}

func respondPermissionError(c *gin.Context, err error, hideResource bool) {
	code, message := permissionErrorResult(err, hideResource)
	common.RespondError(c, code, message)
}

func permissionErrorDetails(err error, hideResource bool) (common.ErrorCode, string, bool) {
	var coded *common.CodedError
	if errors.As(err, &coded) && coded.Code == common.CodeForbidden {
		return coded.Code, coded.Message, true
	}
	if !permissionresponse.IsPermissionError(err) {
		return 0, "", false
	}
	code, message := permissionErrorResult(err, hideResource)
	return code, message, true
}

func respondPermissionErrorIf(c *gin.Context, err error, hideResource bool) bool {
	code, message, ok := permissionErrorDetails(err, hideResource)
	if ok {
		common.RespondError(c, code, message)
	}
	return ok
}

// respondCodedError writes a synchronous validation error with its application
// code (e.g. 102 for bad input, 404 for a missing target). Permission errors
// keep their usual handler; anything else is a server error.
func respondCodedError(c *gin.Context, err error) {
	if respondPermissionErrorIf(c, err, false) {
		return
	}
	var coded service.ErrorCoder
	if errors.As(err, &coded) {
		common.RespondError(c, coded.Code(), err.Error())
		return
	}
	common.RespondError(c, common.CodeServerError, err.Error())
}

func respondHTTPPermissionError(c *gin.Context, err error, hideResource bool) {
	code, message := permissionErrorResult(err, hideResource)
	common.Respond(c, int(code), code, nil, message)
}

// sortTermsFromQuery reads the `sort` parameter, a comma separated list of
// `column:direction` terms such as `name:asc,create_time:desc`. A handler that
// rejects an unrecognised `orderby` or `desc` reads this first and skips that
// check when terms came back, because a request whose `sort` decides the order
// is not held to the spelling of a field it does not use.
func sortTermsFromQuery(c *gin.Context) []dao.OrderTerm {
	return dao.ParseOrderTerms(c.Query("sort"))
}

// orderTerms prefers the parsed `sort` terms and falls back to the older
// `orderby` and `desc` pair, which still works on its own. A term naming a
// column the entity does not order by is dropped rather than rejected, so a
// caller that already sends an unknown name keeps the result it has today.
func orderTerms(sortTerms []dao.OrderTerm, orderby string, desc bool) []dao.OrderTerm {
	if len(sortTerms) > 0 {
		return sortTerms
	}
	return []dao.OrderTerm{{Column: orderby, Desc: desc}}
}

func orderTermsFromQuery(c *gin.Context, orderby string, desc bool) []dao.OrderTerm {
	return orderTerms(sortTermsFromQuery(c), orderby, desc)
}

func GetUser(c *gin.Context) (*entity.User, common.ErrorCode, string) {
	userAny, exist := c.Get("user")
	if !exist {
		return nil, common.CodeUnauthorized, "User not found"
	}

	user, ok := userAny.(*entity.User)
	if !ok {
		return nil, common.CodeUnauthorized, "User not found"
	}
	return user, common.CodeSuccess, ""
}

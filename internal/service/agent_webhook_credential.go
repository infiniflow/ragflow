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

//go:build !desktop

package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

var ErrInvalidAgentWebhookCredential = errors.New("invalid agent webhook credential")

// AgentWebhookCredentialService issues and resolves bearer capabilities for
// external Agent webhook callers.
type AgentWebhookCredentialService struct {
	db          *gorm.DB
	credentials *dao.AgentWebhookCredentialDAO
}

func NewAgentWebhookCredentialService(db *gorm.DB) *AgentWebhookCredentialService {
	return &AgentWebhookCredentialService{db: db, credentials: dao.NewAgentWebhookCredentialDAO()}
}

// Issue creates or rotates the credential for the authenticated user and the
// canvas tenant. The raw token is returned once; only its SHA-256 hash is saved.
func (s *AgentWebhookCredentialService) Issue(ctx context.Context, canvas *entity.UserCanvas) (string, error) {
	if s == nil || s.db == nil || canvas == nil {
		return "", gorm.ErrInvalidDB
	}
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	tenantID := canvas.EffectiveTenantID()
	if userID == "" || tenantID == "" || strings.TrimSpace(canvas.ID) == "" {
		return "", permission.ErrUnauthenticated
	}
	if contextTenantID := permission.TenantIDFromContext(ctx); contextTenantID != "" && contextTenantID != tenantID {
		return "", permission.ErrIdentityMismatch
	}
	checker := permission.NewDatabaseChecker(s.db)
	if err := checker.CheckTenant(ctx, tenantID, permission.TenantMember); err != nil {
		return "", err
	}
	if err := checker.CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindCanvas,
		ID:   canvas.ID,
	}, permission.OperationRun); err != nil {
		return "", err
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	tokenHash := hashAgentWebhookCredential(token)
	now := time.Now().Local()
	createTime, createDate := now.UnixMilli(), now.Truncate(time.Second)
	updateTime, updateDate := createTime, createDate
	credential := &entity.AgentWebhookCredential{
		ID:        common.GenerateToken(),
		CanvasID:  canvas.ID,
		UserID:    userID,
		TenantID:  tenantID,
		TokenHash: tokenHash,
		BaseModel: entity.BaseModel{CreateTime: &createTime, CreateDate: &createDate, UpdateTime: &updateTime, UpdateDate: &updateDate},
	}
	if err := s.credentials.Save(ctx, s.db, credential); err != nil {
		return "", err
	}
	return token, nil
}

// Resolve validates a raw webhook capability, confirms its canvas tenant has
// not changed, and rechecks the bound user's membership and run permission.
func (s *AgentWebhookCredentialService) Resolve(ctx context.Context, canvasID, token string) (*entity.AgentWebhookCredential, error) {
	if s == nil || s.db == nil || strings.TrimSpace(canvasID) == "" {
		return nil, ErrInvalidAgentWebhookCredential
	}
	if len(token) != 43 {
		return nil, ErrInvalidAgentWebhookCredential
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != token {
		return nil, ErrInvalidAgentWebhookCredential
	}
	credential, err := s.credentials.GetActive(ctx, s.db, canvasID, hashAgentWebhookCredential(token))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrInvalidAgentWebhookCredential
		}
		return nil, fmt.Errorf("load agent webhook credential: %w", err)
	}

	canvas, err := dao.NewUserCanvasDAO().GetByID(ctx, s.db, canvasID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			return nil, ErrInvalidAgentWebhookCredential
		}
		return nil, fmt.Errorf("load webhook canvas: %w", err)
	}
	if canvas.EffectiveTenantID() != credential.TenantID {
		return nil, ErrInvalidAgentWebhookCredential
	}
	if userID := permission.UserIDFromContext(ctx); userID != "" && userID != credential.UserID {
		return nil, ErrInvalidAgentWebhookCredential
	}
	if tenantID := permission.TenantIDFromContext(ctx); tenantID != "" && tenantID != credential.TenantID {
		return nil, ErrInvalidAgentWebhookCredential
	}
	ctx = permission.WithIdentity(ctx, credential.UserID, credential.TenantID)
	checker := permission.NewDatabaseChecker(s.db)
	if err := checker.CheckTenant(ctx, credential.TenantID, permission.TenantMember); err != nil {
		if errors.Is(err, permission.ErrMembershipNotFound) || errors.Is(err, permission.ErrPermissionDenied) || errors.Is(err, permission.ErrIdentityMismatch) {
			return nil, ErrInvalidAgentWebhookCredential
		}
		return nil, fmt.Errorf("check webhook tenant membership: %w", err)
	}
	if err := checker.CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindCanvas,
		ID:   canvasID,
	}, permission.OperationRun); err != nil {
		if errors.Is(err, permission.ErrMembershipNotFound) || errors.Is(err, permission.ErrPermissionDenied) || errors.Is(err, permission.ErrResourceNotFound) || errors.Is(err, permission.ErrIdentityMismatch) {
			return nil, ErrInvalidAgentWebhookCredential
		}
		return nil, fmt.Errorf("check webhook run permission: %w", err)
	}
	return credential, nil
}

// Revoke removes the authenticated user's ability to trigger this canvas with
// their webhook credential. The operation is idempotent.
func (s *AgentWebhookCredentialService) Revoke(ctx context.Context, canvasID string) error {
	if s == nil || s.db == nil {
		return gorm.ErrInvalidDB
	}
	if strings.TrimSpace(canvasID) == "" {
		return permission.ErrInvalidPermission
	}
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if userID == "" {
		return permission.ErrUnauthenticated
	}
	if err := permission.NewDatabaseChecker(s.db).CheckFeature(ctx, "agent", permission.ActionRead); err != nil {
		return err
	}
	now := time.Now().Local()
	updateTime, updateDate := now.UnixMilli(), now.Truncate(time.Second)
	return s.credentials.Revoke(ctx, s.db, &entity.AgentWebhookCredential{
		CanvasID: canvasID, UserID: userID, RevokedAt: &now,
		BaseModel: entity.BaseModel{UpdateTime: &updateTime, UpdateDate: &updateDate},
	})
}

func hashAgentWebhookCredential(token string) string {
	return common.SHA256Hex(token)
}

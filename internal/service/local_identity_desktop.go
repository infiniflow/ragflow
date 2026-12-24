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

package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/server"
)

const desktopLocalUserID = "desktopowner00000000000000000001"

// desktopLocalIdentityMu serializes first-run workspace creation. The UI
// issues several authenticated requests in parallel at startup; without this
// lock each request sees an empty user table and races on the SQLite write
// lock, producing SQLITE_BUSY/constraint failures on /users/me/models etc.
var desktopLocalIdentityMu sync.Mutex

// EnsureDesktopLocalIdentity returns the single local owner of a desktop
// workspace. Desktop has no login page, so the process owns one fixed local
// tenant and every request runs as that owner.
func EnsureDesktopLocalIdentity(ctx context.Context) (*AuthIdentity, error) {
	if dao.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	desktopLocalIdentityMu.Lock()
	defer desktopLocalIdentityMu.Unlock()

	user, err := findDesktopLocalUser(ctx)
	if err == nil && user != nil {
		if tenantID, tenantErr := desktopLocalTenantID(ctx, user.ID); tenantErr == nil {
			return &AuthIdentity{User: user, TenantID: tenantID}, nil
		} else {
			err = tenantErr
		}
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	if createErr := dao.RetryWrite(ctx, func() error {
		return createDesktopLocalWorkspace(ctx)
	}); createErr != nil {
		// Another writer may have created the workspace concurrently (for
		// example an external helper or a previous process); if the rows are
		// now readable, use them instead of failing the first request.
		if existing, findErr := findDesktopLocalUser(ctx); findErr == nil && existing != nil {
			if tenantID, tenantErr := desktopLocalTenantID(ctx, existing.ID); tenantErr == nil {
				return &AuthIdentity{User: existing, TenantID: tenantID}, nil
			}
		}
		return nil, createErr
	}
	user, err = findDesktopLocalUser(ctx)
	if err != nil {
		return nil, fmt.Errorf("load local desktop user: %w", err)
	}
	tenantID, err := desktopLocalTenantID(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("load local desktop tenant: %w", err)
	}
	return &AuthIdentity{User: user, TenantID: tenantID}, nil
}

func findDesktopLocalUser(ctx context.Context) (*entity.User, error) {
	var user entity.User
	err := dao.DB.WithContext(ctx).Where("id = ?", desktopLocalUserID).First(&user).Error
	return &user, err
}

func desktopLocalTenantID(ctx context.Context, userID string) (string, error) {
	var membership entity.UserTenant
	err := dao.DB.WithContext(ctx).
		Where("user_id = ? AND role = ? AND status = ?", userID, "owner", "1").
		First(&membership).Error
	if err != nil {
		return "", err
	}
	return membership.TenantID, nil
}

func createDesktopLocalWorkspace(ctx context.Context) error {
	status := "1"
	nickname := "Local User"
	email := "local@ragflow.desktop"
	loginChannel := "local"
	language := defaultUserLanguage()
	colorSchema := "Bright"
	timezone := "UTC+8\tAsia/Shanghai"
	isSuperuser := false
	emptyPassword := ""
	accessToken := common.GenerateToken()
	now := time.Now().Truncate(time.Second)

	cfg := server.GetConfig()
	llmID := cfg.GetDefaultChatModel().Name
	embdID := cfg.GetDefaultEmbeddingModel().Name
	asrID := cfg.GetDefaultASRModel().Name
	img2txtID := cfg.GetDefaultVisionModel().Name
	rerankID := cfg.GetDefaultRerankModel().Name
	ttsID := cfg.GetDefaultTTSModel().Name
	ocrID := cfg.GetDefaultOCRModel().Name

	user := &entity.User{
		ID:              desktopLocalUserID,
		AccessToken:     &accessToken,
		Email:           email,
		Nickname:        nickname,
		Password:        &emptyPassword,
		Status:          &status,
		Language:        &language,
		ColorSchema:     &colorSchema,
		Timezone:        &timezone,
		IsActive:        "1",
		IsAuthenticated: "1",
		IsAnonymous:     "0",
		LastLoginTime:   &now,
		LoginChannel:    &loginChannel,
		IsSuperuser:     &isSuperuser,
	}
	tenant := &entity.Tenant{
		ID:        desktopLocalUserID,
		Name:      &nickname,
		ParserIDs: "naive:General,qa:Q&A,manual:Manual,table:Table,paper:Research Paper,book:Book,laws:Laws,presentation:Presentation,picture:Picture,one:One,audio:Audio,email:Email,tag:Tag",
		Status:    &status,
	}
	membership := &entity.UserTenant{
		ID:        common.GenerateToken(),
		UserID:    desktopLocalUserID,
		TenantID:  desktopLocalUserID,
		Role:      "owner",
		InvitedBy: desktopLocalUserID,
		Status:    &status,
		LLMID:     llmID,
		EmbdID:    embdID,
		ASRID:     asrID,
		Img2TxtID: img2txtID,
		RerankID:  rerankID,
		TTSID:     &ttsID,
		OCRID:     &ocrID,
	}
	rootFileID := common.GenerateToken()
	emptyLocation := ""
	rootFile := &entity.File{
		ID:        rootFileID,
		ParentID:  rootFileID,
		UserID:    desktopLocalUserID,
		TenantID:  desktopLocalUserID,
		CreatedBy: desktopLocalUserID,
		Name:      "/",
		Type:      "folder",
		Location:  &emptyLocation,
		Size:      0,
	}

	err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&entity.User{}).Where("id = ?", desktopLocalUserID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return nil
		}
		if err := tx.Create(user).Error; err != nil {
			return fmt.Errorf("create local desktop user: %w", err)
		}
		if err := dao.NewTenantDAO().CreateInTx(ctx, tx, tenant); err != nil {
			return fmt.Errorf("create local desktop tenant: %w", err)
		}
		if err := tx.Create(membership).Error; err != nil {
			return fmt.Errorf("create local desktop membership: %w", err)
		}
		if err := tx.Create(rootFile).Error; err != nil {
			return fmt.Errorf("create local desktop root folder: %w", err)
		}
		return nil
	})
	if err != nil {
		// Another request may have won the race while we were creating the
		// workspace; treat that as success when the user now exists.
		if existing, findErr := findDesktopLocalUser(ctx); findErr == nil && existing != nil {
			return nil
		}
		return err
	}
	return nil
}

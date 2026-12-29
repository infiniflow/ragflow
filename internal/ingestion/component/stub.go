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

package component

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

// This build registers no extraction mode, so construction attaches nothing
// and Invoke's extra phase stays inert.
func attachExtractorHook(*ExtractorComponent, map[string]any, bool) error { return nil }

func PrepareDocumentPreview(ctx context.Context, _ *gorm.DB, _ entity.Document) (context.Context, func(context.Context)) {
	return ctx, nil
}

func bindDocumentPreview(ctx context.Context, _ string, _ *string) context.Context {
	return ctx
}

func publishPreviewFile(map[string]any, fileInputs)       {}
func previewFileInputs(map[string]any) (fileInputs, bool) { return fileInputs{}, false }

func embeddingEnabledForRun(kbID string) bool { return kbID != "" }

func validateSpreadsheetExtensionSetup(schema.ParserSetup) error { return nil }

func spreadsheetHeaderEnhancementEnabled(utility.FileType, map[string]schema.ParserSetup) bool {
	return false
}

func maybeEnhanceSpreadsheetHeaders(
	_ context.Context,
	_ *gorm.DB,
	dispatched parser.ParseResult,
	_ map[string]any,
	_ map[string]schema.ParserSetup,
	_ progress.Window,
) (parser.ParseResult, error) {
	return dispatched, nil
}

func lookupTenantModelForDispatchEdition(ctx context.Context, db *gorm.DB, tenantID, modelID string) (*entity.TenantModel, *entity.TenantModelProvider, error) {
	modelDAO := dao.NewTenantModelDAO()
	providerDAO := dao.NewTenantModelProviderDAO()
	owner, err := dao.NewUserTenantDAO().GetOwnerByTenantID(ctx, db, tenantID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve tenant owner for model lookup: %w", err)
	}
	providers := db.Session(&gorm.Session{}).Model(&entity.TenantModelProvider{}).
		Select("id").Where("tenant_id = ? AND user_id = ?", tenantID, owner.UserID)
	scopedDB := db.Session(&gorm.Session{}).Where("provider_id IN (?)", providers)
	model, err := modelDAO.GetByID(ctx, scopedDB, modelID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, errors.New("model not found or inaccessible")
		}
		return nil, nil, err
	}
	provider, err := providerDAO.GetByID(ctx, db, model.ProviderID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, errors.New("model not found or inaccessible")
		}
		return nil, nil, err
	}
	if provider.TenantID != tenantID {
		return nil, nil, errors.New("model not found or inaccessible")
	}
	return model, provider, nil
}

func authorizeTenantModelProviderDispatch(ctx context.Context, _ *gorm.DB, tenantID string, provider *entity.TenantModelProvider) (context.Context, error) {
	if strings.TrimSpace(tenantID) == "" || provider == nil || provider.TenantID != tenantID {
		return nil, errors.New("model not found or inaccessible")
	}
	return ctx, nil
}

func authorizeTenantModelDispatch(_ context.Context, _ *gorm.DB, tenantID string, model *entity.TenantModel, provider *entity.TenantModelProvider, instance *entity.TenantModelInstance) error {
	if strings.TrimSpace(tenantID) == "" || model == nil || provider == nil || instance == nil || provider.TenantID != tenantID ||
		model.ProviderID != provider.ID || model.InstanceID != instance.ID || instance.ProviderID != provider.ID {
		return errors.New("model not found or inaccessible")
	}
	return nil
}

func authorizeDispatchModelGroup(context.Context, *gorm.DB, string, string, entity.ModelType) error {
	return nil
}

func roleDefaultModelReference(context.Context, *gorm.DB, string, *entity.UserTenant, entity.ModelType) (string, error) {
	return "", nil
}

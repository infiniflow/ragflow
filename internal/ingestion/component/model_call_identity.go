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

package component

import (
	"context"

	"ragflow/internal/common"
	"ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/globals"
)

type parserModelIdentityKey struct{}

type parserModelIdentity struct {
	tenantID string
	modelID  string
}

func withParserModelIdentity(ctx context.Context, tenantID, modelID string) context.Context {
	tenantID = globals.GlobalOrInput(ctx, nil, "tenant_id", tenantID)
	return context.WithValue(ctx, parserModelIdentityKey{}, parserModelIdentity{
		tenantID: tenantID,
		modelID:  modelID,
	})
}

func newParserChatModel(ctx context.Context, driver models.ModelDriver, modelName string, apiConfig *models.APIConfig) *models.ChatModel {
	identity, _ := ctx.Value(parserModelIdentityKey{}).(parserModelIdentity)
	providerName := ""
	if driver != nil {
		providerName = driver.Name()
	}
	info := &models.ModelInfo{
		ID:           identity.modelID,
		Name:         modelName,
		ProviderName: providerName,
		UsageTemplate: &common.ModelUsage{
			TenantID: identity.tenantID,
		},
	}
	return models.NewChatModelWithInfo(driver, &modelName, apiConfig, info, identity.modelID)
}

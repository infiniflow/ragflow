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
	"errors"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

var errChatChannelNoAPIKey = errors.New("Please create API Key first.")

// FirstChatChannelAPIKey checks for a tenant key when configuring a channel.
func FirstChatChannelAPIKey(ctx context.Context, tenantID string) (string, error) {
	keys, err := dao.NewAPITokenDAO().GetByTenantID(ctx, dao.DB, tenantID)
	if err != nil {
		return "", err
	}
	if len(keys) == 0 {
		return "", errChatChannelNoAPIKey
	}
	return keys[0].Token, nil
}

// chatChannelExecutionKey selects the first key whose REST identity can use the
// channel and run its saved target. The REST API still checks both permissions.
func chatChannelExecutionKey(ctx context.Context, channel *entity.ChatChannel) (string, error) {
	keys, err := dao.NewAPITokenDAO().GetByTenantID(ctx, dao.DB, channel.TenantID)
	if err != nil {
		return "", err
	}
	if len(keys) == 0 {
		return "", errChatChannelNoAPIKey
	}
	users := NewUserService()
	checker := permission.NewDatabaseChecker(dao.DB)
	channelRef := permission.ResourceRef{Kind: permission.ResourceKindChatChannel, ID: channel.ID}
	for _, key := range keys {
		identity, _, err := users.resolveAPITokenIdentity(ctx, key)
		if err != nil || (identity.User.IsSuperuser != nil && *identity.User.IsSuperuser) {
			continue
		}
		keyCtx := permission.WithIdentity(ctx, identity.User.ID, identity.TenantID)
		err = checker.CheckResource(keyCtx, channelRef, permission.OperationUse)
		if err == nil {
			err = validateChannelBinding(keyCtx, channel.ChatID, channel.AgentID)
		}
		if err == nil && channel.ChatID != nil {
			err = checker.CheckResource(keyCtx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: *channel.ChatID}, permission.OperationRun)
		}
		if err == nil {
			return key.Token, nil
		}
		if !errors.Is(err, permission.ErrPermissionDenied) && !errors.Is(err, permission.ErrResourceNotFound) {
			return "", err
		}
	}
	return "", errors.New("no tenant API key can run the bound chat or agent")
}

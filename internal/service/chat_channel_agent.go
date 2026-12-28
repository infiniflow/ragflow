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
	"strings"

	"ragflow/internal/dao"
	"ragflow/internal/permission"
)

type channelAgentRunContextKey struct{}

func normalizedChannelTarget(id *string) *string {
	if id == nil || strings.TrimSpace(*id) == "" {
		return nil
	}
	return new(strings.TrimSpace(*id))
}

func validateChannelBinding(ctx context.Context, chatID, agentID *string) error {
	if chatID != nil && agentID != nil {
		return errors.New("chat_id and agent_id are mutually exclusive")
	}
	ref := permission.ResourceRef{Kind: permission.ResourceKindChat}
	operation := permission.OperationUse
	switch {
	case chatID != nil:
		ref.ID = *chatID
	case agentID != nil:
		ref.Kind, ref.ID, operation = permission.ResourceKindCanvas, *agentID, permission.OperationRun
	default:
		return nil
	}
	return permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, ref, operation)
}

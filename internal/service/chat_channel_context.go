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

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

// ChatChannelExecutionContext identifies a saved channel and its external conversation.
type ChatChannelExecutionContext struct {
	ChannelID string `json:"channel_id"`
	ChatID    string `json:"chat_id"`
}

type channelChatSessionContextKey struct{}

type channelAgentSessionContextKey struct{}

type channelAgentSession struct {
	sessionID string
	targetID  string
}

// PrepareChatChannelCompletion authorizes channel execution under the caller's identity.
func PrepareChatChannelCompletion(ctx context.Context, execution ChatChannelExecutionContext, targetID, question string, agent bool) (context.Context, string, error) {
	if strings.TrimSpace(execution.ChannelID) == "" || strings.TrimSpace(execution.ChatID) == "" || targetID == "" {
		return ctx, "", common.NewCodedError(common.CodeArgumentError, "channel_context requires channel_id, chat_id, and a completion target")
	}
	checker := permission.NewDatabaseChecker(dao.DB)
	if err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChatChannel, ID: execution.ChannelID}, permission.OperationUse); err != nil {
		return ctx, "", err
	}
	channel, err := dao.NewChatChannelDAO().GetByID(ctx, dao.DB, execution.ChannelID)
	if err != nil {
		return ctx, "", err
	}
	if channel.Status != 1 {
		return ctx, "", errors.New("chat channel is disabled")
	}
	target := channel.ChatID
	if agent {
		target = channel.AgentID
	}
	if target == nil || *target != targetID {
		return ctx, "", common.NewCodedError(common.CodeArgumentError, "completion target does not match the chat channel binding")
	}
	if err := validateChannelBinding(ctx, channel.ChatID, channel.AgentID); err != nil {
		return ctx, "", err
	}
	if !agent {
		if err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: targetID}, permission.OperationRun); err != nil {
			return ctx, "", err
		}
	}
	ctx = permission.NewBotExecutionContext(permission.WithPublicExecution(ctx))
	kind := permission.ResourceKindChat
	if agent {
		kind = permission.ResourceKindCanvas
	}
	ctx, err = permission.AdmitBotExecution(ctx, dao.DB, permission.ResourceRef{Kind: kind, ID: targetID})
	if err != nil {
		return ctx, "", err
	}
	if err := dao.RepairChatChannelConversation(ctx, dao.DB, targetID, channel.ID, execution.ChatID, agent); err != nil {
		return ctx, "", err
	}
	sessionID := channelSessionID(targetID, channel.ID, execution.ChatID)
	if agent {
		session, err := dao.NewAPI4ConversationDAO().GetMetadataBySessionID(ctx, dao.DB, sessionID, targetID)
		if err != nil {
			return ctx, "", err
		}
		if session != nil {
			if session.Source == nil || *session.Source != string(entity.AgentSessionSourceChatChannel) {
				return ctx, "", permission.ErrPermissionDenied
			}
		}
		ctx = context.WithValue(ctx, channelAgentSessionContextKey{}, channelAgentSession{sessionID: sessionID, targetID: targetID})
		ctx = WithAgentSessionID(ctx, sessionID)
		ctx = context.WithValue(ctx, channelAgentRunContextKey{}, true)
		return withAgentChannelName(ctx, channel.Name), sessionID, nil
	}
	session, err := NewChatSessionService().GetOrCreateForChannel(ctx, targetID, channel.ID, execution.ChatID, question, channel.Name)
	if err != nil {
		return ctx, "", err
	}
	if session.DialogID != targetID || session.Source != entity.ChatSessionSourceChatChannel {
		return ctx, "", permission.ErrPermissionDenied
	}
	return context.WithValue(ctx, channelChatSessionContextKey{}, channelChatSession{sessionID: session.ID, name: channel.Name}), session.ID, nil
}

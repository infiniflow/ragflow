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

package router

import (
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/server"

	"github.com/gin-gonic/gin"
)

func requireFeature(enabled func() bool, feature string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !enabled() {
			common.RespondError(c, common.CodeForbidden, fmt.Sprintf("%s is disabled by deployment configuration", feature))
			c.Abort()
			return
		}
		c.Next()
	}
}

func registerUnauthenticatedFeatureRoutes(apiNoAuth *gin.RouterGroup, r *Router) {
	apiNoAuth.POST("/auth/login", r.userHandler.LoginByEmail)
	apiNoAuth.POST("/users", r.userHandler.Register)
	connectorOAuth := apiNoAuth.Group("/connectors", requireFeature(server.EnableDataSourceSync, "Data source sync"))
	{
		connectorOAuth.GET("/gmail/oauth/web/callback", r.connectorHandler.GmailWebOAuthCallback)
		connectorOAuth.GET("/google-drive/oauth/web/callback", r.connectorHandler.GoogleDriveWebOAuthCallback)
		connectorOAuth.GET("/box/oauth/web/callback", r.connectorHandler.BoxWebOAuthCallback)
	}
}

func registerPublicAgentRoutes(group *gin.RouterGroup, r *Router) {
	RegisterPublicAgentWebhookRoutes(group, r.agentHandler)
}

func registerBetaWorkflowRoutes(apiBetaAuth *gin.RouterGroup, r *Router) {
	chatBotGroup := apiBetaAuth.Group("/chatbots")
	chatBotGroup.POST("/:dialog_id/completions", r.botHandler.ChatbotCompletion)
	chatBotGroup.GET("/:dialog_id/info", r.botHandler.ChatbotInfo)

	agentBotGroup := apiBetaAuth.Group("/agentbots")
	agentBotGroup.POST("/:agent_id/completions", r.botHandler.AgentbotCompletion)
	agentBotGroup.GET("/:agent_id/inputs", r.botHandler.AgentbotInputs)
	agentBotGroup.GET("/:agent_id/logs/:message_id", r.botHandler.GetAgentbotLogs)

	apiBetaAuth.POST("/agents/:canvas_id/upload", r.agentHandler.UploadAgentFile)
	apiBetaAuth.GET("/agents/attachments/:attachment_id/download", r.agentHandler.DownloadAttachment)
}

func registerWorkflowRoutes(v1 *gin.RouterGroup, r *Router) {
	agents := v1.Group("/agents")
	RegisterAgentRoutes(agents, r.agentHandler)
	RegisterAgentCancelRoutes(v1.Group("/tasks"), r.agentHandler)
}

func registerComponentRoute(v1 *gin.RouterGroup, r *Router) {
	v1.GET("/components", r.componentsHandler.Get)
}

func registerConnectorRoutes(v1 *gin.RouterGroup, r *Router) {
	connectors := v1.Group("/connectors", requireFeature(server.EnableDataSourceSync, "Data source sync"))
	{
		connectors.GET("", r.connectorHandler.ListConnectors)
		connectors.POST("", r.connectorHandler.CreateConnector)
		connectors.GET("/sync-logs", r.connectorHandler.ListSyncLogs)
		connectors.POST("/google/oauth/web/start", r.connectorHandler.StartGoogleWebOAuth)
		connectors.POST("/google/oauth/web/result", r.connectorHandler.PollGoogleWebOAuthResult)
		connectors.POST("/box/oauth/web/start", r.connectorHandler.StartBoxWebOAuth)
		connectors.POST("/box/oauth/web/result", r.connectorHandler.PollBoxWebOAuthResult)
		connectors.GET("/:connector_id", r.connectorHandler.GetConnector)
		connectors.PATCH("/:connector_id", r.connectorHandler.UpdateConnector)
		connectors.GET("/:connector_id/logs", r.connectorHandler.ListLogs)
		connectors.DELETE("/:connector_id", r.connectorHandler.DeleteConnector)
		connectors.POST("/:connector_id/rebuild", r.connectorHandler.RebuildConnector)
		connectors.POST("/:connector_id/resume-failed-sync", r.connectorHandler.ResumeFailedSync)
		connectors.POST("/:connector_id/test", r.connectorHandler.TestConnector)
	}
}

func registerChatChannelRoutes(v1 *gin.RouterGroup, r *Router) {
	chatChannel := v1.Group("/chat-channels", requireFeature(server.EnableChatChannels, "Chat channels"))
	{
		chatChannel.POST("", r.chatChannelHandler.CreateChatChannel)
		chatChannel.GET("", r.chatChannelHandler.ListChatChannel)
		chatChannel.GET("/:channel_id", r.chatChannelHandler.GetChatChannel)
		chatChannel.PATCH("/:channel_id", r.chatChannelHandler.UpdateChatChannel)
		chatChannel.DELETE("/:channel_id", r.chatChannelHandler.DeleteChatChannel)
		chatChannel.GET("/:channel_id/runtime", r.chatChannelHandler.GetChatChannelRuntime)
	}
}

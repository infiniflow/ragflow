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
	"ragflow/internal/server"

	"github.com/gin-gonic/gin"
)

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

// Ontology retrieval, ABox browsing and model/action lifecycle routes.
func registerOntologyRoutes(v1 *gin.RouterGroup, r *Router) {
	// Compiled-rows (ABox) retrieval with an explicitly stated structure, kept
	// out of the main pipeline on purpose (ontology.md §6.6 B).
	v1.POST("/retrieval/ontology", r.ontologyABoxRetrievalHandler.Retrieve)

	// One confirmed edit from the compile-quality ledger. Served by the
	// group handler because the write path (and its validation) is the
	// group's.
	v1.POST("/compilation-templates/:template_id/ontology-fix", r.compilationTemplateGroupHandler.ApplyOntologyFix)

	// Model lifecycle routes. These answer "which version of this model
	// is in force and who put it there", which is a different question
	// from the template palette above — and the one that has to survive
	// an edit.
	v1.GET("/ontology-models", r.ontologyModelHandler.List)
	v1.GET("/ontology-models/:template_id/check", r.ontologyModelHandler.Check)
	v1.POST("/ontology-models/:template_id/review", r.ontologyModelHandler.SubmitForReview)
	v1.POST("/ontology-models/:template_id/publish", r.ontologyModelHandler.Publish)
	v1.POST("/ontology-models/:template_id/reject", r.ontologyModelHandler.Reject)
	v1.POST("/ontology-models/:template_id/retire", r.ontologyModelHandler.Retire)
	v1.GET("/ontology-models/:template_id/versions", r.ontologyModelHandler.ListVersions)
	v1.GET("/ontology-models/:template_id/versions/diff", r.ontologyModelHandler.VersionDiff)
	v1.GET("/ontology-models/:template_id/changes", r.ontologyModelHandler.Changes)
	v1.GET("/ontology-models/:template_id/datasets/:dataset_id/dismissals", r.ontologyModelHandler.ListDriftDismissals)
	v1.POST("/ontology-models/:template_id/datasets/:dataset_id/dismissals", r.ontologyModelHandler.DismissDriftFinding)
	v1.DELETE("/ontology-models/:template_id/datasets/:dataset_id/dismissals/:class_name", r.ontologyModelHandler.RestoreDriftFinding)
	v1.GET("/ontology-models/:template_id/datasets", r.ontologyModelHandler.Impact)
	// The measured half: what the corpus produced against this model.
	// GET reads the stored measurement (open a tab without scanning a
	// dataset); POST is the explicit refresh.
	v1.GET("/ontology-models/:template_id/insight", r.ontologyModelHandler.GetInsight)
	v1.POST("/ontology-models/:template_id/insight", r.ontologyModelHandler.RefreshInsight)
	// The read-only product of one version: prose, YAML and JSON schema
	// from the same snapshot, so a reviewer and a consumer cannot end up
	// holding different versions of the same contract.
	v1.GET("/ontology-models/:template_id/contract", r.ontologyModelHandler.ExportContract)
	// Assertion queue: the only cross-dataset read of a model's rows.
	// The rows themselves are browsed per dataset (the ABox panel), but
	// "what has this model produced that nobody checked" is a model-level
	// question, so the queue still fans out.
	v1.GET("/ontology-models/:template_id/assertions/review", r.ontologyModelHandler.AssertionReviewQueue)
	v1.POST("/ontology-models/:template_id/assertions/review", r.ontologyModelHandler.DecideAssertions)

	// Actions: the contract an action must state, the tool that executes
	// it, and the audit of every attempt. Reads are member-level because
	// an analyst has to be able to see why an action is not runnable;
	// every write is admin-level, since a contract decides what the
	// system may do and a binding decides which system does it.
	v1.GET("/ontology-models/:template_id/actions", r.ontologyModelHandler.ListActions)
	v1.PATCH("/ontology-models/:template_id/actions/:action_id", r.ontologyModelHandler.UpdateAction)
	v1.POST("/ontology-models/:template_id/actions/:action_name/execute", r.ontologyModelHandler.ExecuteAction)
	v1.GET("/ontology-models/:template_id/action-bindings", r.ontologyModelHandler.ListBindings)
	// One address per model: the actions of a model usually drive the same
	// upstream system and differ only in which tool they call.
	v1.GET("/ontology-models/:template_id/mcp-endpoint", r.ontologyModelHandler.GetMCPEndpoints)
	v1.PUT("/ontology-models/:template_id/mcp-endpoint", r.ontologyModelHandler.UpdateMCPEndpoints)
	// The tool names that address advertises, so a binding picks one
	// instead of typing it from memory.
	v1.GET("/ontology-models/:template_id/mcp-endpoint/tools", r.ontologyModelHandler.ListMCPEndpointTools)
	v1.PUT("/ontology-models/:template_id/action-bindings/:action_name", r.ontologyModelHandler.SaveBinding)
	v1.DELETE("/ontology-models/:template_id/action-bindings/:action_name", r.ontologyModelHandler.DeleteBinding)
	v1.GET("/ontology-models/:template_id/action-executions", r.ontologyModelHandler.ListExecutions)
	// The contract's own history: the row keeps only its newest signature.
	v1.GET("/ontology-models/:template_id/actions/:action_name/contract-edits", r.ontologyModelHandler.ListContractEdits)
	// Stamps the contract columns on rows compiled before they existed.
	// Idempotent, so it is a button rather than a script.
	v1.POST("/ontology-models/:template_id/actions/backfill", r.ontologyModelHandler.BackfillActions)
}

// Dataset ontology ABox browser routes. They live in the datasets group so
// they inherit its ToggleDataset middleware.
func registerDatasetOntologyRoutes(datasets *gin.RouterGroup, r *Router) {
	// Ontology ABox browser: one page of compiled instances
	// (kind=entity) or assertions (kind=relation). The class /
	// property narrowing travels as a query parameter so the
	// unnamed case ("everything") needs no path sentinel.
	datasets.GET("/:dataset_id/ontology/artifacts", r.datasetArtifactHandler.GetOntologyArtifacts)
	// The ABox canvas: a bounded subgraph (node budget + hop walk)
	// instead of a page, because a graph cannot "load more" the way
	// a list can.
	datasets.GET("/:dataset_id/ontology/graph", r.datasetArtifactHandler.GetOntologyGraph)
	// The rows themselves, streamed as JSON Lines. Export is not the
	// same read as the browser: it carries no page window, because a
	// file that silently stopped at row 30 would be wrong rather
	// than short.
	datasets.GET("/:dataset_id/ontology/instances.jsonl", r.datasetArtifactHandler.ExportOntologyInstances)
}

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

package router

import "github.com/gin-gonic/gin"

// Desktop has no login page, remote data-source connectors, chat channels or
// workflow/agent endpoints. Keeping these helpers empty removes the feature
// routes from the desktop build without touching the server route table.
func registerUnauthenticatedFeatureRoutes(*gin.RouterGroup, *Router) {}
func registerPublicAgentRoutes(*gin.RouterGroup, *Router)            {}
func registerBetaWorkflowRoutes(*gin.RouterGroup, *Router)           {}
func registerWorkflowRoutes(v1 *gin.RouterGroup, r *Router) {
	RegisterAgentRoutes(v1.Group("/agents"), r.agentHandler)
}
func registerComponentRoute(*gin.RouterGroup, *Router)    {}
func registerConnectorRoutes(*gin.RouterGroup, *Router)   {}
func registerChatChannelRoutes(*gin.RouterGroup, *Router) {}

// Ontology model/action and ABox retrieval APIs are server-only; desktop has
// no ontology UI and their handlers are excluded from the build.
func registerOntologyRoutes(*gin.RouterGroup, *Router)        {}
func registerDatasetOntologyRoutes(*gin.RouterGroup, *Router) {}

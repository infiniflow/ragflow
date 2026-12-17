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

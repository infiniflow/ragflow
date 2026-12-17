//go:build desktop

package router

import "github.com/gin-gonic/gin"
import "ragflow/internal/handler"

// RegisterAgentRoutes exposes only the dataflow-pipeline surface Studio needs
// on desktop. Workflow run/session/component/debug routes stay out of the
// desktop build.
func RegisterAgentRoutes(g *gin.RouterGroup, h *handler.AgentHandler) {
	if g == nil || h == nil {
		return
	}
	g.GET("", h.ListAgents)
	g.POST("", h.CreateAgent)
	g.GET("/:canvas_id", h.GetAgent)
	g.PUT("/:canvas_id", h.UpdateAgent)
	g.DELETE("/:canvas_id", h.DeleteAgent)
	g.GET("/:canvas_id/versions", h.ListVersions)
	g.GET("/:canvas_id/versions/:version_id", h.GetVersion)
	g.PATCH("/:canvas_id/versions/:version_id", h.PatchVersion)
	g.DELETE("/:canvas_id/versions/:version_id", h.DeleteVersion)
	g.POST("/:canvas_id/versions/:version_id/apply", h.ApplyVersion)
}
func RegisterPublicAgentWebhookRoutes(*gin.RouterGroup, *handler.AgentHandler) {}
func RegisterAgentCancelRoutes(*gin.RouterGroup, *handler.AgentHandler)        {}

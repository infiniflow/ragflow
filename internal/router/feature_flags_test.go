//go:build !desktop

package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/server"

	"github.com/gin-gonic/gin"
)

func TestRequireFeatureMiddlewareGatesRoutesIndependently(t *testing.T) {
	gin.SetMode(gin.TestMode)

	initWithFlags := func(t *testing.T, chatEnv, syncEnv string) {
		t.Helper()
		t.Setenv(common.EnvEnableChatChannels, chatEnv)
		t.Setenv(common.EnvEnableDataSourceSync, syncEnv)
		if err := server.Init(""); err != nil {
			t.Fatalf("server.Init: %v", err)
		}
		t.Cleanup(func() {
			t.Setenv(common.EnvEnableChatChannels, "")
			t.Setenv(common.EnvEnableDataSourceSync, "")
			_ = server.Init("")
		})
	}

	buildEngine := func(connectorCalled, oauthCalled, chatCalled *bool) *gin.Engine {
		e := gin.New()
		apiNoAuth := e.Group("/api/v1")
		connectorOAuth := apiNoAuth.Group("/connectors", requireFeature(server.EnableDataSourceSync, "Data source sync"))
		connectorOAuth.GET("/google-drive/oauth/web/callback", func(c *gin.Context) {
			*oauthCalled = true
			c.Status(http.StatusOK)
		})
		connectors := apiNoAuth.Group("/connectors", requireFeature(server.EnableDataSourceSync, "Data source sync"))
		connectors.POST("/:connector_id/rebuild", func(c *gin.Context) {
			*connectorCalled = true
			c.Status(http.StatusOK)
		})
		chatChannels := apiNoAuth.Group("/chat-channels", requireFeature(server.EnableChatChannels, "Chat channels"))
		chatChannels.POST("", func(c *gin.Context) {
			*chatCalled = true
			c.Status(http.StatusOK)
		})
		return e
	}

	t.Run("disable data source sync only", func(t *testing.T) {
		initWithFlags(t, "1", "0")
		var connectorCalled, oauthCalled, chatCalled bool
		engine := buildEngine(&connectorCalled, &oauthCalled, &chatCalled)

		// Rebuild should be rejected before handler executes
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/connectors/conn-1/rebuild", nil)
		engine.ServeHTTP(rec, req)
		if connectorCalled {
			t.Fatalf("connector handler should not have been called when data source sync is disabled")
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v (body=%s)", err, rec.Body.String())
		}
		if code, _ := body["code"].(float64); int(code) != int(common.CodeForbidden) {
			t.Fatalf("code = %v, want %d (body=%s)", body["code"], common.CodeForbidden, rec.Body.String())
		}

		// OAuth callback should also be rejected
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/api/v1/connectors/google-drive/oauth/web/callback", nil)
		engine.ServeHTTP(rec, req)
		if oauthCalled {
			t.Fatalf("oauth callback handler should not have been called when data source sync is disabled")
		}

		// Chat channels should still work
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/api/v1/chat-channels", nil)
		engine.ServeHTTP(rec, req)
		if !chatCalled || rec.Code != http.StatusOK {
			t.Fatalf("chat channel request should succeed when only data source sync is disabled: called=%v status=%d", chatCalled, rec.Code)
		}
	})

	t.Run("disable chat channels only", func(t *testing.T) {
		initWithFlags(t, "0", "1")
		var connectorCalled, oauthCalled, chatCalled bool
		engine := buildEngine(&connectorCalled, &oauthCalled, &chatCalled)

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/chat-channels", nil)
		engine.ServeHTTP(rec, req)
		if chatCalled {
			t.Fatalf("chat channel handler should not have been called when chat channels are disabled")
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if code, _ := body["code"].(float64); int(code) != int(common.CodeForbidden) {
			t.Fatalf("code = %v, want %d", body["code"], common.CodeForbidden)
		}

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/api/v1/connectors/conn-1/rebuild", nil)
		engine.ServeHTTP(rec, req)
		if !connectorCalled || rec.Code != http.StatusOK {
			t.Fatalf("connector request should succeed when only chat channels are disabled: called=%v status=%d", connectorCalled, rec.Code)
		}
	})
}

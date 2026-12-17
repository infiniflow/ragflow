//go:build !ee

package syncer

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"ragflow/internal/dao"
	syncerconnector "ragflow/internal/syncer/connector"
)

func recordTaskEvent(string, int, string, string) {}

func SetupEERouter(engine *gin.Engine) http.Handler { return engine }

func prepareSyncIdentity(ctx context.Context, _ dao.SyncTaskContext, _ syncerconnector.Connector) (context.Context, error) {
	return ctx, nil
}

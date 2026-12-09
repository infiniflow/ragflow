//go:build !ee

package syncer

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func recordTaskEvent(string, int, string, string) {}

func SetupEERouter(engine *gin.Engine) http.Handler { return engine }

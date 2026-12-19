package handler

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service/dataset"
)

func TestListDocumentsRequiresDatasetID(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	gin.SetMode(gin.TestMode)
	h := &DocumentHandler{
		documentService: &fakeDocumentService{},
		datasetService:  dataset.NewDatasetService(),
	}

	for _, tc := range []struct {
		name        string
		datasetPath string
	}{
		{name: "missing dataset_id", datasetPath: ""},
		{name: "blank dataset_id", datasetPath: " "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w := setupHandlerAccessContext("GET", "/api/v1/documents", "")
			if tc.datasetPath != "" {
				c.Params = gin.Params{{Key: "dataset_id", Value: tc.datasetPath}}
			}

			h.ListDocuments(c)

			if w.Code != http.StatusOK {
				t.Fatalf("expected HTTP 200 wrapper, got %d: %s", w.Code, w.Body.String())
			}
			var resp map[string]interface{}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("invalid json response: %v", err)
			}
			if int(resp["code"].(float64)) != int(common.CodeArgumentError) {
				t.Fatalf("code = %v, want %d (body: %s)", resp["code"], common.CodeArgumentError, w.Body.String())
			}
			if msg, _ := resp["message"].(string); !strings.Contains(msg, "dataset_id is required") {
				t.Fatalf("message = %q, want dataset_id is required", msg)
			}
		})
	}
}

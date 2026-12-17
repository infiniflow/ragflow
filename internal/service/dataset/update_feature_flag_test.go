package dataset

import (
	"errors"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/server"
	"ragflow/internal/service"
)

func TestDatasetServiceUpdateDatasetRespectsDataSourceSyncFlag(t *testing.T) {
	t.Setenv(common.EnvEnableDataSourceSync, "0")
	if err := server.Init(""); err != nil {
		t.Fatalf("server.Init: %v", err)
	}
	t.Cleanup(func() {
		t.Setenv(common.EnvEnableDataSourceSync, "")
		_ = server.Init("")
	})

	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	insertDatasetUpdateConnector(t, "connector-1", "tenant-1")
	insertDatasetUpdateConnector(t, "connector-2", "tenant-1")

	if err := db.Create(&entity.Connector2Kb{
		ID:          "link-1",
		ConnectorID: "connector-1",
		KbID:        "kb-1",
		AutoParse:   "1",
	}).Error; err != nil {
		t.Fatalf("insert existing connector2kb: %v", err)
	}

	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	t.Run("rejects adding or changing connectors when disabled", func(t *testing.T) {
		newName := "Should Not Persist"
		_, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{
			Name: &newName,
			Connectors: &[]service.DatasetConnectorRequest{
				{ID: "connector-1", AutoParse: "1"},
				{ID: "connector-2", AutoParse: "1"},
			},
		})
		if code != common.CodeForbidden || !errors.Is(err, service.ErrDataSourceSyncDisabled) {
			t.Fatalf("UpdateDataset() = (%v, %v), want (CodeForbidden, ErrDataSourceSyncDisabled)", code, err)
		}

		// Neither KB nor connector2kb should have been modified.
		var kb entity.Knowledgebase
		if err := db.Where("id = ?", "kb-1").First(&kb).Error; err != nil {
			t.Fatalf("load kb: %v", err)
		}
		if kb.Name != "Original" {
			t.Fatalf("kb name modified despite rejected connector update: got %q", kb.Name)
		}
		var linkCount int64
		if err := db.Model(&entity.Connector2Kb{}).Where("kb_id = ?", "kb-1").Count(&linkCount).Error; err != nil {
			t.Fatalf("count links: %v", err)
		}
		if linkCount != 1 {
			t.Fatalf("connector2kb link count = %d, want 1", linkCount)
		}
	})

	t.Run("rejects unlinking existing connectors when disabled", func(t *testing.T) {
		empty := []service.DatasetConnectorRequest{}
		_, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{
			Connectors: &empty,
		})
		if code != common.CodeForbidden || !errors.Is(err, service.ErrDataSourceSyncDisabled) {
			t.Fatalf("UpdateDataset(empty) = (%v, %v), want (CodeForbidden, ErrDataSourceSyncDisabled)", code, err)
		}
	})

	t.Run("allows unrelated dataset updates and preserves existing bindings when connectors omitted or unchanged", func(t *testing.T) {
		updatedName := "Renamed KB"
		_, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{
			Name: &updatedName,
			Connectors: &[]service.DatasetConnectorRequest{
				{ID: "connector-1", AutoParse: "1"},
			},
		})
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("UpdateDataset(unchanged connectors) = (%v, %v), want success", code, err)
		}

		var kb entity.Knowledgebase
		if err := db.Where("id = ?", "kb-1").First(&kb).Error; err != nil {
			t.Fatalf("load kb: %v", err)
		}
		if kb.Name != updatedName {
			t.Fatalf("kb name = %q, want %q", kb.Name, updatedName)
		}

		var linkCount int64
		if err := db.Model(&entity.Connector2Kb{}).Where("kb_id = ?", "kb-1").Count(&linkCount).Error; err != nil {
			t.Fatalf("count links: %v", err)
		}
		if linkCount != 1 {
			t.Fatalf("existing connector2kb binding was not preserved: count=%d", linkCount)
		}

		var syncLogCount int64
		if err := db.Model(&entity.SyncLogs{}).Count(&syncLogCount).Error; err != nil {
			t.Fatalf("count sync_logs: %v", err)
		}
		if syncLogCount != 0 {
			t.Fatalf("expected no sync_logs rows created, got %d", syncLogCount)
		}
	})
}

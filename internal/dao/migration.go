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

package dao

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/migration/progress"
	"regexp"
	"slices"
	"sort"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// migrateMemoryDecisionColumns renames the memory table's decision model columns.
//
// They were introduced as decision_llm_id / tenant_decision_llm_id while the
// field was treated as a chat model, which it is not: a decision model is its own
// model type, and chat, tenant and the agentic judge all name it decision_id. The
// rename keeps an operator's configuration instead of letting AutoMigrate add the
// correctly named columns empty.
//
// It runs before AutoMigrate and is idempotent: a fresh table has no old column
// to rename, and a table that already carries the new name is left alone.
func migrateMemoryDecisionColumns(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return nil
	}
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&entity.Memory{}) {
		return nil
	}
	table := entity.Memory{}.TableName()
	renames := [][2]string{
		{"decision_llm_id", "decision_id"},
		{"tenant_decision_llm_id", "tenant_decision_id"},
	}
	for _, rename := range renames {
		oldColumn, newColumn := rename[0], rename[1]
		if !migrator.HasColumn(&entity.Memory{}, oldColumn) {
			continue
		}
		if migrator.HasColumn(&entity.Memory{}, newColumn) {
			// A startup that skipped this step created the new column first. Copy
			// what the old one holds rather than dropping the operator's choice;
			// the orphan column stays, which AutoMigrate does not touch.
			copySQL := fmt.Sprintf("UPDATE %s SET %s = %s WHERE %s IS NULL", table, newColumn, oldColumn, newColumn)
			if err := db.WithContext(ctx).Exec(copySQL).Error; err != nil {
				return fmt.Errorf("copy %s into %s: %w", oldColumn, newColumn, err)
			}
			common.Warn(fmt.Sprintf("memory: both %s and %s exist, copied the old values into %s and left %s in place", oldColumn, newColumn, newColumn, oldColumn))
			continue
		}
		if err := migrator.RenameColumn(&entity.Memory{}, oldColumn, newColumn); err != nil {
			return fmt.Errorf("rename %s to %s: %w", oldColumn, newColumn, err)
		}
		common.Info(fmt.Sprintf("memory: renamed %s to %s", oldColumn, newColumn))
	}
	return nil
}

// RunMigrations runs all manual database migrations
// These are migrations that cannot be handled by AutoMigrate alone
func RunMigrations(ctx context.Context, db *gorm.DB) error {
	// Check if tenant_llm table has composite primary key and migrate to ID primary key
	if err := runMigrationStep(ctx, db, "Migrate tenant_llm primary key", migrateTenantLLMPrimaryKey); err != nil {
		return fmt.Errorf("failed to migrate tenant_llm primary key: %w", err)
	}

	// Rename columns (correct typos)
	if err := progress.RunStep(ctx, "Rename task.process_duation", func() error {
		return renameColumnIfExists(ctx, db, &entity.Task{}, "process_duation", "process_duration")
	}); err != nil {
		return fmt.Errorf("failed to rename task.process_duation: %w", err)
	}
	if err := progress.RunStep(ctx, "Rename document.process_duation", func() error {
		return renameColumnIfExists(ctx, db, &entity.Document{}, "process_duation", "process_duration")
	}); err != nil {
		return fmt.Errorf("failed to rename document.process_duation: %w", err)
	}

	// Add unique index on user.email
	if err := runMigrationStep(ctx, db, "Add unique index on user.email", migrateAddUniqueEmail); err != nil {
		return fmt.Errorf("failed to add unique index on user.email: %w", err)
	}

	// Restore the SQL default on the legacy user.role_id column
	if err := runMigrationStep(ctx, db, "Restore default on user.role_id", restoreLegacyUserRoleIDDefault); err != nil {
		return fmt.Errorf("failed to restore default on user.role_id: %w", err)
	}

	// Restore other business defaults that older Go releases removed while
	// preserving the stored column shape. SET DEFAULT is metadata-only on MySQL.
	if err := progress.RunStep(ctx, "Restore column defaults", func() error {
		return restoreLegacyColumnDefaults(ctx, db,
			append(append([]legacyColumnDefault{}, legacyColumnDefaults...), legacyColumnDefaultsEE()...))
	}); err != nil {
		return fmt.Errorf("failed to restore legacy column defaults: %w", err)
	}

	// Add unique index on ingestion_task.document_id
	if err := runMigrationStep(ctx, db, "Add unique index on ingestion_task.document_id", migrateIngestionTaskDocumentIDUnique); err != nil {
		return fmt.Errorf("failed to add unique index on ingestion_task.document_id: %w", err)
	}

	// Drop the legacy unique index on tenant_model_instance before api_key is
	// widened: MySQL rebuilds the index on the ALTER, and the widened key
	// exceeds the InnoDB length limit, so the upgrade aborts while it exists.
	if err := runMigrationStep(ctx, db, "Drop legacy tenant_model_instance API key index", dropLegacyTenantModelInstanceAPIKeyIndex); err != nil {
		return fmt.Errorf("failed to drop legacy tenant_model_instance api_key index: %w", err)
	}

	// Modify column types that AutoMigrate may not handle correctly
	if err := runMigrationStep(ctx, db, "Modify column types", modifyColumnTypes); err != nil {
		return fmt.Errorf("failed to modify column types: %w", err)
	}

	// The tenant model backfill below copies tenant_llm keys into
	// tenant_model_instance.api_key, so it must not run against a column the
	// widening above failed to bring to the bound the backfill reads through.
	// The widening reports a failed ALTER as fatal, and this check makes the
	// ordering explicit: the backfill is refused outright when the column is
	// still narrower than the bound, whichever step would have widened it.
	if err := runMigrationStep(ctx, db, "Check tenant_model_instance API key width", requireTenantModelInstanceAPIKeyWidened); err != nil {
		return fmt.Errorf("tenant_model_instance.api_key is not widened: %w", err)
	}

	if err := runMigrationStep(ctx, db, "Widen columns", migrateColumnWidths); err != nil {
		return fmt.Errorf("failed to widen columns: %w", err)
	}

	// Add case-insensitive unique constraint on knowledgebase (tenant_id, name)
	if err := runMigrationStep(ctx, db, "Add unique index on knowledgebase name", migrateKnowledgebaseNameUnique); err != nil {
		return fmt.Errorf("failed to add unique index on knowledgebase (tenant_id, name): %w", err)
	}

	// Add unique constraint on user_canvas (user_id, canvas_category, title)
	if err := runMigrationStep(ctx, db, "Add unique index on user_canvas title", migrateUserCanvasTitleUnique); err != nil {
		return fmt.Errorf("failed to add unique index on user_canvas (user_id, canvas_category, title): %w", err)
	}

	if err := runMigrationStep(ctx, db, "Migrate general chunker parser configs", migrateGeneralChunkerParserConfigs); err != nil {
		return fmt.Errorf("failed to migrate general chunker parser configs: %w", err)
	}

	if err := runMigrationStep(ctx, db, "Encrypt connector credentials", migrateConnectorCredentials); err != nil {
		return fmt.Errorf("failed to encrypt connector credentials: %w", err)
	}

	// Backfill the tenant model tables from the legacy tenant_llm table.
	if err := runMigrationStep(ctx, db, "Migrate tenant model data", migrateModelData); err != nil {
		return fmt.Errorf("failed to migrate tenant model data: %w", err)
	}

	// Drop the tables left behind by the abandoned tenant-level model group
	// feature. Failover is configured per conversation instead, so nothing
	// read or wrote them any more.
	if err := runMigrationStep(ctx, db, "Drop abandoned model group tables", dropAbandonedModelGroupTables); err != nil {
		return fmt.Errorf("failed to drop abandoned model group tables: %w", err)
	}

	return nil
}

func runMigrationStep(ctx context.Context, db *gorm.DB, name string, run func(context.Context, *gorm.DB) error) error {
	return progress.RunStep(ctx, name, func() error { return run(ctx, db) })
}

// dropAbandonedModelGroupTables removes tenant_model_group_mapping, and a
// tenant_model_group table that still carries the abandoned feature's schema.
//
// The tables were created by AutoMigrate for a tenant-scoped failover-group
// feature that was never shipped: no service read them, and the per-conversation
// failover path replaced the concept entirely. Their Go definitions are gone, so
// without this they would linger in every existing database with no way to remove
// them. AutoMigrate cannot express a drop, hence the explicit migration.
//
// The enterprise model-group feature now owns the tenant_model_group name
// (entity.TenantModelGroup, auto-migrated together with tenant_model_group_map),
// so the group table must never be dropped blindly. It is removed only when the
// feature's map table is absent: the feature always creates both tables in one
// auto-migrate pass, so their presence proves the table is live, while their
// absence proves the table is the abandoned feature's leftover and safe to drop
// before AutoMigrate recreates it with the current definition.
func dropAbandonedModelGroupTables(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	if migrator.HasTable("tenant_model_group_mapping") {
		if err := migrator.DropTable("tenant_model_group_mapping"); err != nil {
			return fmt.Errorf("drop tenant_model_group_mapping: %w", err)
		}
		common.Info("Dropped unused table", zap.String("table", "tenant_model_group_mapping"))
	}
	if migrator.HasTable("tenant_model_group") && !migrator.HasTable("tenant_model_group_map") {
		if err := migrator.DropTable("tenant_model_group"); err != nil {
			return fmt.Errorf("drop tenant_model_group: %w", err)
		}
		common.Info("Dropped unused table", zap.String("table", "tenant_model_group"))
	}
	return nil
}

// migrateColumnWidths widens columns whose values are copied from a wider
// source or carry a new, longer format. It is idempotent: it reads the
// current width and only issues DDL when the column is narrower than the
// target.
//
// On MySQL with utf8mb4, widening pipeline_title from varchar(32) to
// varchar(255) crosses the 1-byte/2-byte length-prefix boundary and requires
// ALGORITHM=COPY. tenant.name stays inside the 2-byte-prefix range (varchar(100)
// to varchar(128)) and uses ALGORITHM=INPLACE, which may still rebuild the
// table in place. Both are full-table-copy level, so run them through the
// standalone --migrate action during a maintenance window.
func migrateColumnWidths(ctx context.Context, db *gorm.DB) error {
	specs := []struct {
		model  any
		field  string
		table  string
		column string
		width  int64
	}{
		{&entity.PipelineOperationLog{}, "PipelineTitle", "pipeline_operation_log", "pipeline_title", common.PipelineTitleLimit},
		{&entity.Tenant{}, "Name", "tenant", "name", common.TenantNameLimit},
		// The tenant_*id model-reference columns hold a tenant_model id or,
		// since the model group feature, a gp-<group_id> reference that does
		// not fit the legacy varchar(32) width.
		{&entity.UserTenant{}, "TenantLLMID", "user_tenant", "tenant_llm_id", common.GroupModelRefWidth},
		{&entity.UserTenant{}, "TenantEmbdID", "user_tenant", "tenant_embd_id", common.GroupModelRefWidth},
		{&entity.UserTenant{}, "TenantASRID", "user_tenant", "tenant_asr_id", common.GroupModelRefWidth},
		{&entity.UserTenant{}, "TenantImg2TxtID", "user_tenant", "tenant_img2txt_id", common.GroupModelRefWidth},
		{&entity.UserTenant{}, "TenantRerankID", "user_tenant", "tenant_rerank_id", common.GroupModelRefWidth},
		{&entity.UserTenant{}, "TenantTTSID", "user_tenant", "tenant_tts_id", common.GroupModelRefWidth},
		{&entity.UserTenant{}, "TenantOCRID", "user_tenant", "tenant_ocr_id", common.GroupModelRefWidth},
		{&entity.UserTenant{}, "TenantDecisionID", "user_tenant", "tenant_decision_id", common.GroupModelRefWidth},
		{&entity.Chat{}, "TenantLLMID", "dialog", "tenant_llm_id", common.GroupModelRefWidth},
		{&entity.Chat{}, "TenantDecisionID", "dialog", "tenant_decision_id", common.GroupModelRefWidth},
		{&entity.Chat{}, "TenantRerankID", "dialog", "tenant_rerank_id", common.GroupModelRefWidth},
		{&entity.Knowledgebase{}, "TenantEmbdID", "knowledgebase", "tenant_embd_id", common.GroupModelRefWidth},
		{&entity.Memory{}, "TenantEmbdID", "memory", "tenant_embd_id", common.GroupModelRefWidth},
		{&entity.Memory{}, "TenantLLMID", "memory", "tenant_llm_id", common.GroupModelRefWidth},
		{&entity.SkillSearchConfig{}, "TenantRerankID", "skill_search_configs", "tenant_rerank_id", common.GroupModelRefWidth},
	}

	migrator := db.WithContext(ctx).Migrator()
	for _, spec := range specs {
		if !migrator.HasTable(spec.model) {
			continue
		}
		types, err := migrator.ColumnTypes(spec.model)
		if err != nil {
			return fmt.Errorf("read %s columns: %w", spec.table, err)
		}
		for _, ct := range types {
			if ct.Name() != spec.column {
				continue
			}
			length, ok := ct.Length()
			if !ok {
				// Dialects that cannot report a width are left to AutoMigrate.
				break
			}
			if length >= spec.width {
				break
			}
			if err := migrator.AlterColumn(spec.model, spec.field); err != nil {
				return fmt.Errorf("widen %s.%s to %d: %w", spec.table, spec.column, spec.width, err)
			}
			common.Info("Widened column",
				zap.String("table", spec.table),
				zap.String("column", spec.column),
				zap.Int64("width", spec.width))
			break
		}
	}
	return nil
}

// migrateTenantLLMPrimaryKey migrates tenant_llm from its legacy composite
// primary key (tenant_id, llm_factory, llm_name) to a surrogate auto-increment
// "id" column.
//
// MySQL allows a single PRIMARY KEY per table, so the composite key has to be
// dropped before the new key column can be promoted. The legacy uniqueness
// guarantee is preserved by a unique index on the old key columns.
func migrateTenantLLMPrimaryKey(ctx context.Context, db *gorm.DB) error {
	if !db.WithContext(ctx).Migrator().HasTable("tenant_llm") {
		return nil
	}

	// Idempotency: an auto_increment "id" means the table is already migrated.
	idIsAutoIncrement, err := isAutoIncrementColumn(ctx, db, "tenant_llm", "id")
	if err != nil {
		return err
	}
	if idIsAutoIncrement {
		return nil
	}

	common.Info("Migrating tenant_llm to use ID primary key...")

	// MySQL commits DDL implicitly, so this transaction groups the statements
	// rather than making them atomic. Every step is therefore written to be
	// re-runnable after an interrupted attempt.
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A leftover temp_id can only come from an interrupted run.
		if err := dropColumnIfExists(ctx, tx, "tenant_llm", "temp_id"); err != nil {
			return err
		}

		idExists, err := columnExists(ctx, tx, "tenant_llm", "id")
		if err != nil {
			return err
		}

		if idExists {
			alreadyKey, err := dropLegacyPrimaryKey(ctx, tx, "tenant_llm", "id")
			if err != nil {
				return err
			}
			// Re-declaring the primary key on a column that already holds it is
			// rejected as a second primary key definition.
			definition := "BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY"
			if alreadyKey {
				definition = "BIGINT NOT NULL AUTO_INCREMENT"
			}
			if err = tx.Exec("ALTER TABLE tenant_llm MODIFY COLUMN id " + definition).Error; err != nil {
				return fmt.Errorf("failed to make tenant_llm.id auto_increment: %w", err)
			}
		} else {
			if err = tx.Exec(`ALTER TABLE tenant_llm ADD COLUMN temp_id BIGINT NULL`).Error; err != nil {
				return fmt.Errorf("failed to add temp_id column: %w", err)
			}
			// Number the rows explicitly instead of relying on assignment order,
			// so the resulting primary key is stable across runs.
			if err = tx.Exec(`SET @ragflow_tenant_llm_row = 0`).Error; err != nil {
				return fmt.Errorf("failed to initialize the row counter: %w", err)
			}
			if err = tx.Exec(`UPDATE tenant_llm
				SET temp_id = (@ragflow_tenant_llm_row := @ragflow_tenant_llm_row + 1)
				ORDER BY tenant_id, llm_factory, llm_name`).Error; err != nil {
				return fmt.Errorf("failed to number tenant_llm rows: %w", err)
			}
			if _, err = dropLegacyPrimaryKey(ctx, tx, "tenant_llm", "temp_id"); err != nil {
				return err
			}
			if err = tx.Exec(`ALTER TABLE tenant_llm
				MODIFY COLUMN temp_id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY`).Error; err != nil {
				return fmt.Errorf("failed to make temp_id the primary key: %w", err)
			}
		}

		// Preserve the uniqueness contract of the legacy composite primary key.
		legacyKey := []string{"tenant_id", "llm_factory", "llm_name"}
		hasUnique, err := hasUniqueIndex(ctx, tx, "tenant_llm", legacyKey)
		if err != nil {
			return err
		}
		if !hasUnique {
			if err = addUniqueIndex(ctx, tx, "tenant_llm", "uk_tenant_llm", legacyKey); err != nil {
				return err
			}
		}

		if !idExists {
			if err = tx.Exec(`ALTER TABLE tenant_llm RENAME COLUMN temp_id TO id`).Error; err != nil {
				return fmt.Errorf("failed to rename temp_id to id: %w", err)
			}
		}

		common.Info("tenant_llm primary key migration completed")
		return nil
	})
}

// migrateAddUniqueEmail enforces uniqueness on user.email.
//
// Rows that already share an address are resolved before the index is created:
// the superuser - or the oldest account when the address has none - keeps it,
// and the remaining rows are renamed to "<email>_DUPLICATE_<id prefix>".
// Renaming is what makes the index creatable on installations that accumulated
// duplicates before the constraint existed.
func migrateAddUniqueEmail(ctx context.Context, db *gorm.DB) error {
	if !db.WithContext(ctx).Migrator().HasTable("user") {
		return nil
	}

	hasUnique, err := hasUniqueIndex(ctx, db, "user", []string{"email"})
	if err != nil {
		return err
	}
	if hasUnique {
		return nil
	}

	if err = renameDuplicateEmails(ctx, db); err != nil {
		return err
	}

	// Reaching this point means any existing index on the address is not unique,
	// and a same-named non-unique index would block the unique one.
	if err = dropIndexIfExists(ctx, db, "user", "idx_user_email"); err != nil {
		return err
	}

	common.Info("Adding unique index on user.email...")
	return addUniqueIndex(ctx, db, "user", "idx_user_email", []string{"email"})
}

func migrateIngestionTaskDocumentIDUnique(ctx context.Context, db *gorm.DB) error {
	if !db.WithContext(ctx).Migrator().HasTable("ingestion_task") {
		return nil
	}

	const indexName = "idx_ingestion_task_document_id"
	columns := []string{"document_id"}

	hasUnique, err := hasUniqueIndex(ctx, db, "ingestion_task", columns)
	if err != nil {
		return err
	}
	if hasUnique {
		return nil
	}

	if err = repairDuplicateIngestionTasks(ctx, db); err != nil {
		return err
	}

	// A non-unique index under the same name would block the unique one.
	if err = dropIndexIfExists(ctx, db, "ingestion_task", indexName); err != nil {
		return err
	}

	return addUniqueIndex(ctx, db, "ingestion_task", indexName, columns)
}

// repairDuplicateIngestionTasks keeps the task selected by GetByDocumentID and
// removes older terminal rows before the unique document index is created.
// Active duplicates and terminal rows whose bound pipeline log is still open
// require operator intervention because deleting them could orphan a worker or
// run ledger.
func repairDuplicateIngestionTasks(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var documentIDs []string
		if err := tx.Model(&entity.IngestionTask{}).
			Select("document_id").
			Group("document_id").
			Having("COUNT(*) > 1").
			Order("document_id").
			Pluck("document_id", &documentIDs).Error; err != nil {
			return fmt.Errorf("find duplicate ingestion_task.document_id values: %w", err)
		}
		if len(documentIDs) == 0 {
			return nil
		}

		hasPipelineLogID := tx.Migrator().HasColumn(&entity.IngestionTask{}, "pipeline_log_id")
		columns := "id, document_id, status, create_time"
		if hasPipelineLogID {
			columns += ", pipeline_log_id"
		}

		var staleTasks []entity.IngestionTask
		for _, documentID := range documentIDs {
			var tasks []entity.IngestionTask
			if err := tx.Model(&entity.IngestionTask{}).
				Select(columns).
				Where("document_id = ?", documentID).
				Order("COALESCE(create_time, 0) DESC").
				Order("id DESC").
				Find(&tasks).Error; err != nil {
				return fmt.Errorf("load duplicate ingestion tasks for document %s: %w", documentID, err)
			}
			if len(tasks) < 2 {
				continue
			}
			for _, task := range tasks[1:] {
				if !common.IsTerminalTaskStatus(task.Status) {
					return fmt.Errorf(
						"cannot add unique index on ingestion_task.document_id: duplicate task %s for document %s is %s; stop ingestors and resolve the duplicate task before upgrading",
						task.ID, task.DocumentID, task.Status,
					)
				}
				if hasPipelineLogID && task.PipelineLogID != nil && *task.PipelineLogID != "" {
					if err := requireSettledDuplicateTaskRun(tx, task); err != nil {
						return err
					}
				}
				staleTasks = append(staleTasks, task)
			}
		}

		for _, task := range staleTasks {
			result := tx.Where("id = ? AND status = ?", task.ID, task.Status).
				Delete(&entity.IngestionTask{})
			if result.Error != nil {
				return fmt.Errorf("delete duplicate ingestion task %s: %w", task.ID, result.Error)
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf(
					"cannot delete duplicate ingestion task %s for document %s: task changed during migration",
					task.ID, task.DocumentID,
				)
			}
		}
		common.Warn(
			"Removed duplicate terminal ingestion tasks before adding the unique document index",
			zap.Int("rows", len(staleTasks)),
		)
		return nil
	})
}

func requireSettledDuplicateTaskRun(tx *gorm.DB, task entity.IngestionTask) error {
	if !tx.Migrator().HasTable("pipeline_operation_log") {
		return fmt.Errorf(
			"cannot add unique index on ingestion_task.document_id: duplicate task %s for document %s references pipeline log %s, but pipeline_operation_log is missing",
			task.ID, task.DocumentID, *task.PipelineLogID,
		)
	}

	var operationStatus string
	err := tx.Table("pipeline_operation_log").
		Select("operation_status").
		Where("id = ? AND document_id = ?", *task.PipelineLogID, task.DocumentID).
		Take(&operationStatus).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf(
			"cannot add unique index on ingestion_task.document_id: duplicate task %s for document %s references missing pipeline log %s",
			task.ID, task.DocumentID, *task.PipelineLogID,
		)
	}
	if err != nil {
		return fmt.Errorf("load pipeline log %s for duplicate task %s: %w", *task.PipelineLogID, task.ID, err)
	}
	if isOpenPipelineOperationStatus(operationStatus) {
		return fmt.Errorf(
			"cannot add unique index on ingestion_task.document_id: duplicate task %s for document %s is bound to open pipeline log %s; settle the log before upgrading",
			task.ID, task.DocumentID, *task.PipelineLogID,
		)
	}
	if !isTerminalPipelineOperationStatus(operationStatus) {
		return fmt.Errorf(
			"cannot add unique index on ingestion_task.document_id: duplicate task %s for document %s is bound to pipeline log %s with unknown status %q",
			task.ID, task.DocumentID, *task.PipelineLogID, operationStatus,
		)
	}
	return nil
}

func isOpenPipelineOperationStatus(status string) bool {
	return slices.Contains(expandPipelineOperationStatuses(OpenPipelineOperationStatuses()), status)
}

func isTerminalPipelineOperationStatus(status string) bool {
	return slices.Contains(expandPipelineOperationStatuses([]string{
		string(entity.TaskStatusCancel),
		string(entity.TaskStatusDone),
		string(entity.TaskStatusFail),
	}), status)
}

// migrateIngestionTaskPipelineLogID adds ingestion_task.pipeline_log_id when
// the column is missing.
//
// It runs after AutoMigrate rather than being left to it. AutoMigrate reaches a
// new column only once every earlier column has converged, so any failure on
// the way (a duplicate key, a rejected ALTER) silently skips it, and every
// ingestion_task query selects all columns: a missing column then fails the
// whole API with Error 1054.
func migrateIngestionTaskPipelineLogID(ctx context.Context, db *gorm.DB) error {
	// Use the model, not the bare table name: HasColumn resolves the field
	// against the statement schema and dereferences it, which a plain string
	// does not provide (the SQLite migrator tolerates it, the MySQL one panics).
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&entity.IngestionTask{}) {
		return nil
	}
	if migrator.HasColumn(&entity.IngestionTask{}, "pipeline_log_id") {
		return nil
	}
	if err := db.WithContext(ctx).Exec(
		"ALTER TABLE ingestion_task ADD COLUMN pipeline_log_id varchar(32) NULL",
	).Error; err != nil {
		if strings.Contains(err.Error(), "Error 1060") && strings.Contains(err.Error(), "Duplicate column name") {
			return nil
		}
		return fmt.Errorf("failed to add ingestion_task.pipeline_log_id: %w", err)
	}
	common.Info("Added ingestion_task.pipeline_log_id")
	return nil
}

// migrateIngestionLogRunIdentity adds the run identity and pipeline version
// columns. It is explicit because runtime AutoMigrate cannot be trusted to
// converge an existing schema safely.
func migrateIngestionLogRunIdentity(ctx context.Context, db *gorm.DB) error {
	if err := migratePipelineOperationLogRunIdentity(ctx, db); err != nil {
		return err
	}
	return migrateIngestionTaskLogRunIdentity(ctx, db)
}

func migratePipelineOperationLogRunIdentity(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&entity.PipelineOperationLog{}) {
		return nil
	}
	if !migrator.HasColumn(&entity.PipelineOperationLog{}, "run_count") {
		if err := db.WithContext(ctx).Exec(
			"ALTER TABLE pipeline_operation_log ADD COLUMN run_count int NULL",
		).Error; err != nil && !isDuplicateColumnError(err) {
			return fmt.Errorf("add pipeline_operation_log.run_count: %w", err)
		}
	}
	if err := relaxPipelineLogRunCountNullability(ctx, db); err != nil {
		return fmt.Errorf("make pipeline_operation_log.run_count nullable: %w", err)
	}
	if err := createIngestionLogIndexIfMissing(migrator, &entity.PipelineOperationLog{}, "idx_pipeline_operation_log_document_run", "add pipeline_operation_log document/run index"); err != nil {
		return err
	}
	if !migrator.HasColumn(&entity.PipelineOperationLog{}, "pipeline_version_id") {
		if err := db.WithContext(ctx).Exec(
			"ALTER TABLE pipeline_operation_log ADD COLUMN pipeline_version_id varchar(32) NULL",
		).Error; err != nil && !isDuplicateColumnError(err) {
			return fmt.Errorf("add pipeline_operation_log.pipeline_version_id: %w", err)
		}
	}
	return nil
}

func migrateIngestionTaskLogRunIdentity(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&entity.IngestionTaskLog{}) {
		return nil
	}
	if !migrator.HasColumn(&entity.IngestionTaskLog{}, "pipeline_log_id") {
		if err := db.WithContext(ctx).Exec(
			"ALTER TABLE ingestion_task_log ADD COLUMN pipeline_log_id varchar(32) NULL",
		).Error; err != nil && !isDuplicateColumnError(err) {
			return fmt.Errorf("add ingestion_task_log.pipeline_log_id: %w", err)
		}
	}
	if !migrator.HasColumn(&entity.IngestionTaskLog{}, "event_type") {
		if err := db.WithContext(ctx).Exec(
			"ALTER TABLE ingestion_task_log ADD COLUMN event_type tinyint NOT NULL DEFAULT 4",
		).Error; err != nil && !isDuplicateColumnError(err) {
			return fmt.Errorf("add ingestion_task_log.event_type: %w", err)
		}
	}
	return createIngestionLogIndexIfMissing(migrator, &entity.IngestionTaskLog{}, "idx_ingestion_task_log_pipeline_id", "add ingestion_task_log pipeline index")
}

// relaxPipelineLogRunCountNullability keeps dataset-level logs representable.
// Their synthetic document has no numbered file run, so run_count must be NULL.
// Existing Go schemas can have run_count NOT NULL even though the model field
// is a pointer; AutoMigrate keeps that stored shape and won't repair it.
func relaxPipelineLogRunCountNullability(ctx context.Context, db *gorm.DB) error {
	columns, err := db.WithContext(ctx).Migrator().ColumnTypes(&entity.PipelineOperationLog{})
	if err != nil {
		return err
	}
	for _, column := range columns {
		if !strings.EqualFold(column.Name(), "run_count") {
			continue
		}
		if nullable, known := column.Nullable(); known && nullable {
			return nil
		}
		switch db.Dialector.Name() {
		case "mysql":
			return db.WithContext(ctx).Exec(
				"ALTER TABLE pipeline_operation_log MODIFY COLUMN run_count int NULL",
			).Error
		case "postgres":
			return db.WithContext(ctx).Exec(
				"ALTER TABLE pipeline_operation_log ALTER COLUMN run_count DROP NOT NULL",
			).Error
		case "sqlite":
			return db.WithContext(ctx).Migrator().AlterColumn(&entity.PipelineOperationLog{}, "RunCount")
		default:
			return fmt.Errorf("unsupported database dialect %q", db.Dialector.Name())
		}
	}
	return errors.New("pipeline_operation_log.run_count column was not found")
}

type ingestionLogSchemaMigrator interface {
	HasIndex(any, string) bool
	CreateIndex(any, string) error
}

func createIngestionLogIndexIfMissing(migrator ingestionLogSchemaMigrator, model any, name, operation string) error {
	if migrator.HasIndex(model, name) {
		return nil
	}
	if err := migrator.CreateIndex(model, name); err != nil && !migrator.HasIndex(model, name) {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return nil
}

// isDuplicateColumnError reports whether err means the column is already
// there: MySQL's Error 1060 on the MySQL wire, or the duplicate-object
// SQLSTATEs on the Vastbase connection. A bare "already exists" text match is
// deliberately absent — unrelated failures phrase themselves that way too.
func isDuplicateColumnError(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return (strings.Contains(text, "Error 1060") && strings.Contains(text, "Duplicate column name")) ||
		isPostgresDuplicateObjectErr(err)
}

// migrateKnowledgebaseNameUnique adds a case-insensitive unique constraint on
// (tenant_id, name) for valid knowledge bases. A VIRTUAL generated column
// (name_ci) computes LOWER(name) only for status='1' rows and is NULL otherwise,
// so soft-deleted rows never block name reuse. The unique index backstops the
// check-then-write path in CreateDataset/UpdateDataset against concurrent
// duplicate inserts, and the resulting duplicate-key error is mapped back to the
// "already exists" domain error at the service layer.
func migrateKnowledgebaseNameUnique(ctx context.Context, db *gorm.DB) error {
	if !db.WithContext(ctx).Migrator().HasTable("knowledgebase") {
		return nil
	}

	// Add the generated column if it does not exist yet.
	var colExists int64
	if err := db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'knowledgebase' AND COLUMN_NAME = 'name_ci'`).Scan(&colExists).Error; err != nil {
		return err
	}
	if colExists == 0 {
		common.Info("Adding generated column name_ci to knowledgebase...")
		if err := db.WithContext(ctx).Exec(`ALTER TABLE knowledgebase
			ADD COLUMN name_ci VARCHAR(128) GENERATED ALWAYS AS (
				CASE WHEN status = '1' THEN LOWER(name) ELSE NULL END
			) VIRTUAL`).Error; err != nil {
			errStr := err.Error()
			if strings.Contains(errStr, "Error 1060") && strings.Contains(errStr, "Duplicate column name") {
				common.Info("Column name_ci already exists, skipping", zap.String("error", errStr))
			} else {
				return fmt.Errorf("failed to add generated column name_ci: %w", err)
			}
		}
	}

	const indexName = "idx_kb_tenant_name_ci"

	// Check whether the unique index already exists.
	var idxExists int64
	if err := db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'knowledgebase' AND INDEX_NAME = ?`, indexName).Scan(&idxExists).Error; err != nil {
		return err
	}
	if idxExists > 0 {
		return nil
	}

	type duplicate struct {
		ID       string `gorm:"column:id"`
		TenantID string `gorm:"column:tenant_id"`
		Name     string `gorm:"column:name"`
		NameCI   string `gorm:"column:name_ci"`
	}
	var duplicates []duplicate
	if err := db.WithContext(ctx).Raw(`
		SELECT kb.id, kb.tenant_id, kb.name, duplicate_names.name_ci
		FROM knowledgebase AS kb
		INNER JOIN (
			SELECT tenant_id, name_ci FROM knowledgebase
			WHERE name_ci IS NOT NULL
			GROUP BY tenant_id, name_ci HAVING COUNT(*) > 1
		) AS duplicate_names ON duplicate_names.tenant_id = kb.tenant_id AND duplicate_names.name_ci = kb.name_ci
		ORDER BY kb.tenant_id, kb.name_ci, kb.id
	`).Scan(&duplicates).Error; err != nil {
		return fmt.Errorf("find duplicate knowledgebase names: %w", err)
	}
	seen := make(map[struct{ tenantID, nameCI string }]struct{}, len(duplicates))
	renamed := 0
	for _, duplicate := range duplicates {
		key := struct{ tenantID, nameCI string }{duplicate.TenantID, duplicate.NameCI}
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			continue
		}
		name, err := uniqueMigrationName(duplicate.Name, duplicate.ID, entity.DatasetNameLimit, func(candidate string) (bool, error) {
			var count int64
			err := db.WithContext(ctx).Model(&entity.Knowledgebase{}).
				Where("tenant_id = ? AND name_ci = LOWER(?) AND status = ? AND id <> ?", duplicate.TenantID, candidate, string(entity.StatusValid), duplicate.ID).
				Count(&count).Error
			return count > 0, err
		})
		if err != nil {
			return fmt.Errorf("make duplicate knowledgebase %s name unique: %w", duplicate.ID, err)
		}
		if err := db.WithContext(ctx).Model(&entity.Knowledgebase{}).
			Where("id = ?", duplicate.ID).Update("name", name).Error; err != nil {
			return fmt.Errorf("rename duplicate knowledgebase %s: %w", duplicate.ID, err)
		}
		renamed++
	}
	if renamed > 0 {
		common.Info("Renamed legacy duplicate knowledgebase names", zap.Int("count", renamed))
	}

	common.Info("Adding unique index on knowledgebase (tenant_id, name_ci)...")
	if err := db.WithContext(ctx).Exec("ALTER TABLE knowledgebase ADD UNIQUE INDEX " + indexName + " (tenant_id, name_ci)").Error; err != nil {
		errStr := err.Error()
		if strings.Contains(errStr, "Error 1061") && strings.Contains(errStr, "Duplicate key name") {
			common.Info("Index already exists, skipping", zap.String("error", errStr))
			return nil
		}
		return fmt.Errorf("failed to add unique index on knowledgebase (tenant_id, name_ci): %w", err)
	}

	return nil
}

func migrateUserCanvasTitleUnique(ctx context.Context, db *gorm.DB) error {
	if !db.WithContext(ctx).Migrator().HasTable("user_canvas") {
		return nil
	}

	const indexName = "idx_user_canvas_user_category_title"

	var idxExists int64
	if err := db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_canvas' AND INDEX_NAME = ?`, indexName).Scan(&idxExists).Error; err != nil {
		return err
	}
	if idxExists > 0 {
		return nil
	}

	type duplicate struct {
		ID             string `gorm:"column:id"`
		UserID         string `gorm:"column:user_id"`
		CanvasCategory string `gorm:"column:canvas_category"`
		Title          string `gorm:"column:title"`
		Normalized     string `gorm:"column:normalized_title"`
	}
	var duplicates []duplicate
	if err := db.WithContext(ctx).Raw(`
		SELECT canvas.id, canvas.user_id, canvas.canvas_category, canvas.title, duplicate_titles.normalized_title
		FROM user_canvas AS canvas
		INNER JOIN (
			SELECT user_id, canvas_category, LOWER(title) AS normalized_title FROM user_canvas
			WHERE title IS NOT NULL
			GROUP BY user_id, canvas_category, LOWER(title) HAVING COUNT(*) > 1
		) AS duplicate_titles
			ON duplicate_titles.user_id = canvas.user_id
			AND duplicate_titles.canvas_category = canvas.canvas_category
			AND duplicate_titles.normalized_title = LOWER(canvas.title)
		ORDER BY canvas.user_id, canvas.canvas_category, LOWER(canvas.title), canvas.id
	`).Scan(&duplicates).Error; err != nil {
		return fmt.Errorf("find duplicate canvas titles: %w", err)
	}
	seen := make(map[struct{ userID, category, title string }]struct{}, len(duplicates))
	renamed := 0
	for _, duplicate := range duplicates {
		key := struct{ userID, category, title string }{duplicate.UserID, duplicate.CanvasCategory, duplicate.Normalized}
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			continue
		}
		title, err := uniqueMigrationName(duplicate.Title, duplicate.ID, common.NameLimit255, func(candidate string) (bool, error) {
			var count int64
			err := db.WithContext(ctx).Model(&entity.UserCanvas{}).
				Where("user_id = ? AND canvas_category = ? AND LOWER(title) = LOWER(?) AND id <> ?", duplicate.UserID, duplicate.CanvasCategory, candidate, duplicate.ID).
				Count(&count).Error
			return count > 0, err
		})
		if err != nil {
			return fmt.Errorf("make duplicate canvas %s title unique: %w", duplicate.ID, err)
		}
		if err := db.WithContext(ctx).Model(&entity.UserCanvas{}).
			Where("id = ?", duplicate.ID).Update("title", title).Error; err != nil {
			return fmt.Errorf("rename duplicate canvas %s: %w", duplicate.ID, err)
		}
		renamed++
	}
	if renamed > 0 {
		common.Info("Renamed legacy duplicate canvas titles", zap.Int("count", renamed))
	}

	common.Info("Adding unique index on user_canvas (user_id, canvas_category, title)...")
	if err := db.WithContext(ctx).Exec("ALTER TABLE user_canvas ADD UNIQUE INDEX " + indexName + " (user_id, canvas_category, title)").Error; err != nil {
		errStr := err.Error()
		if strings.Contains(errStr, "Error 1061") && strings.Contains(errStr, "Duplicate key name") {
			common.Info("Index already exists, skipping", zap.String("error", errStr))
			return nil
		}
		return fmt.Errorf("failed to add unique index on user_canvas (user_id, canvas_category, title): %w", err)
	}

	return nil
}

func uniqueMigrationName(name, id string, maxLength int, exists func(string) (bool, error)) (string, error) {
	for attempt := 0; attempt < 1000; attempt++ {
		suffix := fmt.Sprintf(" (%s)", id)
		if attempt > 0 {
			suffix = fmt.Sprintf(" (%s-%d)", id, attempt)
		}
		runes := []rune(name)
		maxBaseLength := maxLength - len([]rune(suffix))
		if maxBaseLength < 0 {
			return "", fmt.Errorf("cannot fit id suffix into %d-character name", maxLength)
		}
		if len(runes) > maxBaseLength {
			runes = runes[:maxBaseLength]
		}
		candidate := string(runes) + suffix
		taken, err := exists(candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("failed to generate unique name for record %s", id)
}

// DecodeMigrationParserConfig accepts a JSON object or one string-wrapped
// object. Preserve numbers in unrelated settings when rewriting the row.
func DecodeMigrationParserConfig(raw *string) (entity.JSONMap, bool) {
	if raw == nil {
		return nil, false
	}
	trimmed := strings.TrimSpace(*raw)
	if strings.HasPrefix(trimmed, `"`) {
		if err := json.Unmarshal([]byte(trimmed), &trimmed); err != nil {
			return nil, false
		}
	}
	if !json.Valid([]byte(trimmed)) {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	var config entity.JSONMap
	if err := decoder.Decode(&config); err != nil {
		return nil, false
	}
	return config, true
}

// modifyColumnTypes aligns columns whose stored type must match the shared
// schema. The target types are also declared on the Go entities, so
// AutoMigrate converges on the same definition and the two paths cannot
// fight over the column.
func modifyColumnTypes(ctx context.Context, db *gorm.DB) error {
	// The specs carry MySQL type names (int, longtext, datetime) compared
	// against COLUMN_TYPE to keep the shared schema aligned. On Vastbase the
	// columns are created by AutoMigrate's postgres
	// mapping, whose reported type names (integer, bigint, timestamp) never
	// compare equal to the specs, so every startup would re-issue the MODIFY
	// and AutoMigrate would flip the column back — an ALTER loop measured on
	// a live instance (spec int NOT NULL vs stored bigint YES). The columns
	// are already correct there; there is nothing to align.
	if isVastbaseMetaDB(db) {
		return nil
	}

	specs := []columnSpec{
		// dialog.top_k is deliberately absent. The entity field is int64, and the
		// MySQL driver maps an int64 to bigint by width (getSchemaIntAndUnitType
		// switches on field.Size, so a `type:int` tag cannot override it).
		// AutoMigrate therefore rewrote the column back to bigint immediately
		// after this pass ran, and the two owners traded the column on every
		// startup. AutoMigrate is the single owner now.
		// tenant_llm.api_key is a nullable text column.
		{
			table: "tenant_llm", column: "api_key",
			columnType: "text", nullable: true,
			definition: "text",
		},
		tenantModelInstanceAPIKeyColumnSpec,
		// api_token.dialog_id is a nullable varchar(32) column.
		{
			table: "api_token", column: "dialog_id",
			columnType: "varchar(32)", nullable: true,
			definition: "varchar(32)",
		},
		// canvas_template.title/description are nullable LONGTEXT columns for JSON data.
		{
			table: "canvas_template", column: "title",
			columnType: "longtext", nullable: true,
			definition: "longtext NULL",
		},
		{
			table: "canvas_template", column: "description",
			columnType: "longtext", nullable: true,
			definition: "longtext NULL",
		},
		// system_settings.value is a non-nullable text column.
		{
			table: "system_settings", column: "value",
			columnType: "text", nullable: false,
			definition: "text NOT NULL",
		},
		// knowledgebase task timestamps are nullable datetime columns.
		{
			table: "knowledgebase", column: "raptor_task_finish_at",
			columnType: "datetime", nullable: true,
			definition: "datetime",
		},
		{
			table: "knowledgebase", column: "mindmap_task_finish_at",
			columnType: "datetime", nullable: true,
			definition: "datetime",
		},
	}
	specs = append(specs, tenantModelIDColumnSpecs()...)

	if err := migrateKnowledgebaseColumnsInstant(ctx, db); err != nil {
		return err
	}
	return applyColumnSpecs(ctx, db, specs)
}

// tenantModelIDLength is the width of a tenant_model row id. The model-reference
// columns hold either one of these or a GroupModelRefWidth-long gp-<group_id>
// reference, so both shapes are valid values in the same column.
const tenantModelIDLength = 32

// tenantModelInstanceAPIKeyColumnSpec widens tenant_model_instance.api_key
// ahead of the base-step backfill. migrateModelData — and with it
// migrateTenantModelInstances, which copies tenant_llm keys into the column
// with a raw INSERT — runs before AutoMigrate, so on an upgrade whose table
// still holds the legacy varchar(512) a provider key longer than 512
// characters (for example, IONOS keys exceeding 1,700 characters) fails the
// INSERT in strict mode and with it the whole startup, before AutoMigrate
// could converge the entity's declaration; non-strict sessions truncate the
// key silently. The target stays a bounded varchar(4096) rather than TEXT,
// so the column keeps a declared maximum; the legacy unique index that
// would break the widening is dropped first (dropLegacyTenantModelInstanceAPIKeyIndex).
// The spec is guarded like every other: it issues no DDL when the table or
// column is missing or already carries the target shape.
var tenantModelInstanceAPIKeyColumnSpec = columnSpec{
	table:      "tenant_model_instance",
	column:     "api_key",
	columnType: "varchar(4096)",
	nullable:   false,
	definition: "varchar(4096) NOT NULL",
	// The backfill below reads the column through this bound, so a failed
	// widening must stop the migration instead of being logged and ignored:
	// the narrow column left in place is what makes the backfill fail (strict
	// mode) or truncate the credential (non-strict mode).
	strict: true,
}

// requireTenantModelInstanceAPIKeyWidened refuses to let the tenant model
// backfill run against a tenant_model_instance.api_key column that is still
// narrower than the bound the backfill reads through. The backfill copies
// tenant_llm keys into the column with a raw INSERT, so a column left at the
// legacy varchar(512) either aborts the whole startup (MySQL strict mode,
// Error 1406) or stores a truncated credential (non-strict session).
//
// The check is a verification, not a second widening: modifyColumnTypes has
// already brought the column to the target shape, and this only confirms it.
// It is deliberately separate from that step so the ordering requirement — the
// widening happens before the backfill, and the backfill does not run without
// it — is enforced by the migration flow rather than by the order two
// independent helpers happen to be called in.
//
// A missing table or column is not an error: a fresh or pre-split install has
// no such table yet, and AutoMigrate creates it with the entity's declaration
// afterwards. The backfill creates the table itself when it runs
// (ensureTenantModelTables), so the column it writes is the entity's.
func requireTenantModelInstanceAPIKeyWidened(ctx context.Context, db *gorm.DB) error {
	if !db.WithContext(ctx).Migrator().HasTable(tenantModelInstanceAPIKeyColumnSpec.table) {
		return nil
	}
	currentType, _, exists, err := columnDefinition(ctx, db,
		tenantModelInstanceAPIKeyColumnSpec.table, tenantModelInstanceAPIKeyColumnSpec.column)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if normalizeColumnType(currentType) == normalizeColumnType(tenantModelInstanceAPIKeyColumnSpec.columnType) {
		return nil
	}
	return fmt.Errorf("column %s.%s is %s, want %s",
		tenantModelInstanceAPIKeyColumnSpec.table,
		tenantModelInstanceAPIKeyColumnSpec.column,
		currentType,
		tenantModelInstanceAPIKeyColumnSpec.columnType)
}

// dropLegacyTenantModelInstanceAPIKeyIndex removes the composite unique index
// idx_api_key_provider_id (provider_id, api_key) that the releases between
// #13922 and #15460 declared through the entity's uniqueIndex tags and that
// later releases dropped again. Databases created in that window still carry
// it, and it must go before api_key is widened anywhere in the upgrade:
// MODIFY COLUMN past the legacy varchar(512) makes MySQL rebuild the index,
// and the widened key (4096 chars of utf8mb4 on api_key plus provider_id)
// exceeds the 3072-byte InnoDB key length limit, so the ALTER — and with it
// the whole startup — fails while the index is in place. Uniqueness of
// api_key was never part of the contract the current schema keeps: keys are
// freely shared between instances. Guarded by HasTable like every other
// step; dropIndexIfExists is a no-op once the index is gone.
func dropLegacyTenantModelInstanceAPIKeyIndex(ctx context.Context, db *gorm.DB) error {
	if !db.WithContext(ctx).Migrator().HasTable("tenant_model_instance") {
		return nil
	}
	return dropIndexIfExists(ctx, db, "tenant_model_instance", "idx_api_key_provider_id")
}

// tenantModelIDColumnSpecs projects tenantModelIDFields into column specs for
// the tenant model id columns. These columns were once declared *int64, so a
// database built by one of those releases holds them as bigint and the daily
// cast back to varchar is what lets AutoMigrate succeed at all. Sharing
// tenantModelIDFields keeps this list and the backfill reading one inventory.
//
// The width is GroupModelRefWidth, the same one migrateColumnWidths enforces:
// the columns hold a tenant_model id (32 chars) or a gp-<group_id> reference
// (35). Declaring the legacy 32 here would narrow every group reference on boot
// and let the widening migration restore it, so the two would fight over the
// same columns on every startup.
//
// Widening a legacy varchar(32) column to varchar(35) changes its type and so
// runs the orphan sweep. Both reference shapes must survive that sweep: the
// 32-character ids already stored and the gp- references the wider column
// exists for.
func tenantModelIDColumnSpecs() []columnSpec {
	tables := tenantModelIDFieldTables()

	total := 0
	for _, table := range tables {
		total += len(tenantModelIDFields[table])
	}

	keepLengths := []int{tenantModelIDLength, int(common.GroupModelRefWidth)}
	definition := fmt.Sprintf("varchar(%d)", common.GroupModelRefWidth)
	specs := make([]columnSpec, 0, total)
	for _, table := range tables {
		for _, field := range tenantModelIDFields[table] {
			specs = append(specs, columnSpec{
				table:      table,
				column:     field.tenantIDColumn,
				columnType: definition, nullable: true,
				definition:  definition,
				keepLengths: keepLengths,
			})
		}
	}
	return specs
}

// tenantModelIDFieldTables lists the tables carrying tenant model id columns in
// a stable order, so both the spec builder and anything reporting on them agree.
func tenantModelIDFieldTables() []string {
	tables := make([]string, 0, len(tenantModelIDFields))
	for table := range tenantModelIDFields {
		tables = append(tables, table)
	}
	sort.Strings(tables)
	return tables
}

// renameColumnIfExists renames a column if it exists and the new column doesn't exist
func renameColumnIfExists(ctx context.Context, db *gorm.DB, model interface{ TableName() string }, oldName, newName string) error {
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(model) {
		return nil
	}

	tableName := model.TableName()
	oldExists, err := columnExists(ctx, db, tableName, oldName)
	if err != nil {
		return err
	}
	if !oldExists {
		return nil
	}

	newExists, err := columnExists(ctx, db, tableName, newName)
	if err != nil {
		return err
	}
	if newExists {
		// Both exist, drop the old one
		common.Warn("Both old and new columns exist, dropping old one",
			zap.String("table", tableName),
			zap.String("oldColumn", oldName),
			zap.String("newColumn", newName))
		return migrator.DropColumn(model, oldName)
	}

	common.Info("Renaming column",
		zap.String("table", tableName),
		zap.String("oldColumn", oldName),
		zap.String("newColumn", newName))
	return migrator.RenameColumn(model, oldName, newName)
}

// addColumnIfNotExists adds a column if it doesn't exist
func addColumnIfNotExists(ctx context.Context, db *gorm.DB, tableName, columnName, columnDef string) error {
	if !db.WithContext(ctx).Migrator().HasTable(tableName) {
		return nil
	}

	exists, err := columnExists(ctx, db, tableName, columnName)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	common.Info("Adding column",
		zap.String("table", tableName),
		zap.String("column", columnName))
	sql := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", tableName, columnName, columnDef)
	return db.WithContext(ctx).Exec(sql).Error
}

// columnExists reports whether the current database already has the column.
// TABLE_SCHEMA is pinned to DATABASE() so that a MySQL server hosting more than
// one RAGFlow database never matches another schema's tables.
//
// It replaces gorm's Migrator.HasColumn, which panics when the table is passed
// as a string: HasColumn only fills Statement.Table for strings and then
// dereferences the unparsed Statement.Schema.
func columnExists(ctx context.Context, db *gorm.DB, table, column string) (bool, error) {
	var count int64
	if db.Dialector.Name() == "sqlite" {
		// SQLite exposes the same information through a table-valued pragma;
		// INFORMATION_SCHEMA does not exist there.
		if err := db.WithContext(ctx).Raw(
			"SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?", table, column,
		).Scan(&count).Error; err != nil {
			return false, err
		}
		return count > 0, nil
	}
	if err := db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?
	`, table, column).Scan(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// columnDefinition returns the stored COLUMN_TYPE and whether the column accepts
// NULL. ok is false when the column does not exist.
func columnDefinition(ctx context.Context, db *gorm.DB, table, column string) (columnType string, nullable, ok bool, err error) {
	var row struct {
		ColumnType string
		IsNullable string
	}
	if err = db.WithContext(ctx).Raw(`
		SELECT COLUMN_TYPE AS column_type, IS_NULLABLE AS is_nullable
		FROM INFORMATION_SCHEMA.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?
	`, table, column).Scan(&row).Error; err != nil {
		return "", false, false, err
	}
	return row.ColumnType, strings.EqualFold(row.IsNullable, "YES"), row.ColumnType != "", nil
}

// restoreLegacyUserRoleIDDefault restores DEFAULT 1 on the legacy, still NOT
// NULL user.role_id column. Python created it with that default; Go releases
// that declared the field without a default made GORM drop the stored default,
// so inserts that omit the column failed with MySQL Error 1364. Fresh installs
// have no role_id column and need no repair. SET DEFAULT is metadata-only on
// MySQL and does not copy the table.
func restoreLegacyUserRoleIDDefault(ctx context.Context, db *gorm.DB) error {
	if db.Dialector.Name() == "sqlite" {
		return nil
	}
	var row struct {
		ColumnType    string
		ColumnDefault *string
	}
	if err := db.WithContext(ctx).Raw(`
		SELECT COLUMN_TYPE AS column_type, COLUMN_DEFAULT AS column_default
		FROM INFORMATION_SCHEMA.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?
	`, "user", "role_id").Scan(&row).Error; err != nil {
		return err
	}
	if row.ColumnType == "" {
		return nil
	}
	if row.ColumnDefault != nil && strings.TrimSpace(*row.ColumnDefault) != "" {
		return nil
	}
	return db.WithContext(ctx).Exec("ALTER TABLE user ALTER COLUMN role_id SET DEFAULT 1").Error
}

// legacyColumnDefault describes a NOT NULL column whose SQL default must be
// restored because the Go model declares one and older releases removed it.
// literal is the exact SQL literal used by SET DEFAULT.
type legacyColumnDefault struct {
	table   string
	column  string
	literal string
}

// legacyColumnDefaults holds the shared schema's business defaults. The EE
// billing defaults are supplied by legacyColumnDefaultsEE in database_ee.go.
// Every entry is a compatibility repair for stored columns whose default was
// removed by an earlier Go migration; fresh installs already have the default.
var legacyColumnDefaults = []legacyColumnDefault{
	{"tenant", "credit", "512"},
	{"file", "source_type", "''"},
	{"user_canvas", "tags", "''"},
	{"user_canvas", "release", "0"},
	{"user_canvas_version", "release", "0"},
	{"compilation_template", "is_builtin", "0"},
	{"user", "color_schema", "'Bright'"},
}

// restoreLegacyColumnDefaults restores missing SQL defaults in place. On MySQL,
// ALTER COLUMN ... SET DEFAULT is a metadata-only operation and does not copy
// the table. Columns that are missing (fresh installs or edition-specific
// tables) and columns that already have a default are left untouched.
func restoreLegacyColumnDefaults(ctx context.Context, db *gorm.DB, specs []legacyColumnDefault) error {
	if db.Dialector.Name() != "mysql" {
		return nil
	}
	for _, spec := range specs {
		var row struct {
			ColumnType    string
			ColumnDefault *string
		}
		if err := db.WithContext(ctx).Raw(`
			SELECT COLUMN_TYPE AS column_type, COLUMN_DEFAULT AS column_default
			FROM INFORMATION_SCHEMA.COLUMNS
			WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?
		`, spec.table, spec.column).Scan(&row).Error; err != nil {
			return fmt.Errorf("inspect %s.%s: %w", spec.table, spec.column, err)
		}
		if row.ColumnType == "" || row.ColumnDefault != nil {
			continue
		}
		statement := fmt.Sprintf("ALTER TABLE `%s` ALTER COLUMN `%s` SET DEFAULT %s",
			spec.table, spec.column, spec.literal)
		if err := db.WithContext(ctx).Exec(statement).Error; err != nil {
			return fmt.Errorf("restore default on %s.%s: %w", spec.table, spec.column, err)
		}
	}
	return nil
}

// isAutoIncrementColumn reports whether the column is declared AUTO_INCREMENT.
func isAutoIncrementColumn(ctx context.Context, db *gorm.DB, table, column string) (bool, error) {
	var count int64
	if err := db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?
		  AND EXTRA LIKE '%auto_increment%'
	`, table, column).Scan(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// primaryKeyColumns lists the current PRIMARY KEY columns in key order.
func primaryKeyColumns(ctx context.Context, db *gorm.DB, table string) ([]string, error) {
	var columns []string
	if err := db.WithContext(ctx).Raw(`
		SELECT COLUMN_NAME FROM INFORMATION_SCHEMA.KEY_COLUMN_USAGE
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND CONSTRAINT_NAME = 'PRIMARY'
		ORDER BY ORDINAL_POSITION
	`, table).Scan(&columns).Error; err != nil {
		return nil, err
	}
	return columns, nil
}

// dropLegacyPrimaryKey removes the table's PRIMARY KEY unless it is already the
// single-column key being migrated to. MySQL rejects a second PRIMARY KEY
// definition, so the legacy key must be dropped first. It reports whether
// keepColumn is the primary key once it returns.
func dropLegacyPrimaryKey(ctx context.Context, db *gorm.DB, table, keepColumn string) (bool, error) {
	columns, err := primaryKeyColumns(ctx, db, table)
	if err != nil {
		return false, err
	}
	if len(columns) == 1 && columns[0] == keepColumn {
		return true, nil
	}
	if len(columns) == 0 {
		return false, nil
	}
	common.Info("Dropping legacy primary key", zap.String("table", table), zap.Strings("columns", columns))
	if err = db.WithContext(ctx).Exec("ALTER TABLE " + table + " DROP PRIMARY KEY").Error; err != nil {
		return false, fmt.Errorf("failed to drop the legacy primary key on %s: %w", table, err)
	}
	return false, nil
}

// hasUniqueIndex reports whether a unique index spans exactly the given columns.
// Matching on the column set rather than on the index name keeps the migrations
// idempotent when an equivalent index already exists under another name.
func hasUniqueIndex(ctx context.Context, db *gorm.DB, table string, columns []string) (bool, error) {
	// The column names come from this file's call sites, never from input.
	quoted := "'" + strings.Join(columns, "', '") + "'"
	var count int64
	// An index only qualifies when its whole column set is the requested one: a
	// broader unique index such as (email, tenant_id) does not make email unique
	// on its own. Prefix indexes are excluded because they only constrain a
	// leading substring.
	if err := db.WithContext(ctx).Raw(fmt.Sprintf(`
		SELECT COUNT(*) FROM (
			SELECT INDEX_NAME FROM INFORMATION_SCHEMA.STATISTICS
			WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
			  AND NON_UNIQUE = 0 AND INDEX_NAME <> 'PRIMARY'
			  AND SUB_PART IS NULL
			GROUP BY INDEX_NAME
			HAVING COUNT(*) = %d
			   AND COUNT(CASE WHEN COLUMN_NAME IN (%s) THEN 1 END) = %d
		) AS equivalent
	`, len(columns), quoted, len(columns)), table).Scan(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// addUniqueIndex creates a unique index over the given columns.
func addUniqueIndex(ctx context.Context, db *gorm.DB, table, indexName string, columns []string) error {
	sql := fmt.Sprintf("ALTER TABLE %s ADD UNIQUE INDEX %s (%s)", table, indexName, strings.Join(columns, ", "))
	if err := db.WithContext(ctx).Exec(sql).Error; err != nil {
		if isDuplicateIndexErr(err) {
			common.Info("Index already exists, skipping", zap.String("index", indexName))
			return nil
		}
		return fmt.Errorf("failed to add unique index %s on %s: %w", indexName, table, err)
	}
	return nil
}

// dropIndexIfExists removes a named index when it is present.
func dropIndexIfExists(ctx context.Context, db *gorm.DB, table, indexName string) error {
	var count int64
	if err := db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?
	`, table, indexName).Scan(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	if err := db.WithContext(ctx).Exec(fmt.Sprintf("ALTER TABLE %s DROP INDEX %s", table, indexName)).Error; err != nil {
		return fmt.Errorf("failed to drop index %s on %s: %w", indexName, table, err)
	}
	return nil
}

// dropColumnIfExists removes a column when it is present.
func dropColumnIfExists(ctx context.Context, db *gorm.DB, table, column string) error {
	exists, err := columnExists(ctx, db, table, column)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	common.Info("Dropping column", zap.String("table", table), zap.String("column", column))
	if err = db.WithContext(ctx).Exec(fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", table, column)).Error; err != nil {
		return fmt.Errorf("failed to drop column %s on %s: %w", column, table, err)
	}
	return nil
}

// isDuplicateIndexErr reports whether the error is MySQL error 1061 (duplicate
// key name), which means the index already exists.
func isDuplicateIndexErr(err error) bool {
	return strings.Contains(err.Error(), "Error 1061") || strings.Contains(err.Error(), "Duplicate key name")
}

// renameDuplicateEmails renames every user row that shares an address with
// another row, leaving the address on the superuser - or on the oldest row when
// the address has no superuser. The unique index is only creatable once no
// duplicates remain.
func renameDuplicateEmails(ctx context.Context, db *gorm.DB) error {
	var duplicates []string
	if err := db.WithContext(ctx).Raw(`
		SELECT email FROM user GROUP BY email HAVING COUNT(*) > 1
	`).Scan(&duplicates).Error; err != nil {
		return err
	}
	if len(duplicates) == 0 {
		return nil
	}

	common.Warn("Renaming duplicate user emails before adding the unique index", zap.Int("addresses", len(duplicates)))
	for _, email := range duplicates {
		var ids []string
		if err := db.WithContext(ctx).Raw(`
			SELECT id FROM user WHERE email = ?
			ORDER BY is_superuser DESC, create_time ASC
		`, email).Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) < 2 {
			continue
		}
		for _, id := range ids[1:] {
			if err := db.WithContext(ctx).Exec(
				`UPDATE user SET email = ? WHERE id = ?`,
				duplicateEmailAddress(email, id), id,
			).Error; err != nil {
				return fmt.Errorf("failed to rename duplicate email %q: %w", email, err)
			}
		}
	}
	return nil
}

// duplicateEmailAddress builds the placeholder address for a shadowed duplicate
// row, clamped to the column width so the rename cannot fail on length.
func duplicateEmailAddress(email, id string) string {
	const (
		maxEmailLength = 255
		duplicateTag   = "_DUPLICATE_"
		idPrefixLength = 8
	)
	if len(id) > idPrefixLength {
		id = id[:idPrefixLength]
	}
	suffix := duplicateTag + id
	runes := []rune(email)
	if keep := maxEmailLength - len(suffix); len(runes) > keep {
		runes = runes[:keep]
	}
	return string(runes) + suffix
}

// integerDisplayWidth matches the deprecated integer display width emitted by
// MySQL 5.7 ("int(11)"), which MySQL 8 accepts but no longer reports.
var integerDisplayWidth = regexp.MustCompile(`^(tinyint|smallint|mediumint|int|bigint)\(\d+\)$`)

// normalizeColumnType strips integer display widths so a stored type compares
// equal to its canonical name.
func normalizeColumnType(columnType string) string {
	lowered := strings.ToLower(strings.TrimSpace(columnType))
	if match := integerDisplayWidth.FindStringSubmatch(lowered); match != nil {
		return match[1]
	}
	return lowered
}

// columnSpec is the definition a column is expected to have.
type columnSpec struct {
	table      string
	column     string
	columnType string // compared against INFORMATION_SCHEMA.COLUMNS.COLUMN_TYPE
	nullable   bool
	definition string // used verbatim when an ALTER is required
	// keepLengths lists the value lengths that survive the type change this
	// spec performs. A conversion from a numeric column leaves its old values
	// behind (an int column keeps "3"), which every reader then treats as an
	// unresolved model reference rather than as the unset value it has become,
	// so a value whose length is missing from this list is reset to NULL. An
	// empty list means the change cannot invalidate values and skips the sweep.
	keepLengths []int
	// strict makes a failed ALTER fatal instead of a warning. It is set for the
	// specs whose widening a later step depends on: the backfill that copies
	// tenant_llm keys into tenant_model_instance.api_key runs after this and
	// reads the column through the bound it establishes. A swallowed ALTER
	// error would leave the narrow column in place and let the backfill write
	// a key the column cannot hold — MySQL strict mode aborts the whole
	// backfill, a non-strict session truncates the credential silently.
	strict bool
}

// applyColumnSpec aligns a single column with its expected definition.
func applyColumnSpec(ctx context.Context, db *gorm.DB, spec columnSpec) error {
	return applyColumnSpecs(ctx, db, []columnSpec{spec})
}

type pendingColumnSpec struct {
	spec        columnSpec
	currentType string
	nullable    bool
}

// applyColumnSpecs aligns all specs on the same table with one ALTER, even when
// they are not adjacent in the input. Each separate ALTER rebuilds the table on
// MySQL, so the knowledgebase datetime specs and the tenant model-id specs on
// that same table must share a single statement. Tables are visited in order of
// first appearance so startup DDL stays deterministic. Specs that are already
// converged are left out of the statement, and a failed non-strict batch falls
// back to the original per-column attempts so one bad column cannot suppress
// the others.
func applyColumnSpecs(ctx context.Context, db *gorm.DB, specs []columnSpec) error {
	var tables []string
	byTable := make(map[string][]columnSpec)
	for _, spec := range specs {
		if _, seen := byTable[spec.table]; !seen {
			tables = append(tables, spec.table)
		}
		byTable[spec.table] = append(byTable[spec.table], spec)
	}
	for _, table := range tables {
		if err := applyColumnSpecGroup(ctx, db, byTable[table]); err != nil {
			return err
		}
	}
	return nil
}

func applyColumnSpecGroup(ctx context.Context, db *gorm.DB, group []columnSpec) error {
	if len(group) == 0 {
		return nil
	}
	table := group[0].table
	if !db.WithContext(ctx).Migrator().HasTable(table) {
		return nil
	}

	pending := make([]pendingColumnSpec, 0, len(group))
	for _, spec := range group {
		currentType, nullable, exists, err := columnDefinition(ctx, db, table, spec.column)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		// Older Go migrations widened these credentials. Narrowing them is not
		// needed by readers and can truncate a key before the model backfill.
		if table == "tenant_llm" && spec.column == "api_key" && nullable &&
			normalizeColumnType(currentType) == "longtext" {
			continue
		}
		if normalizeColumnType(currentType) == normalizeColumnType(spec.columnType) && nullable == spec.nullable {
			continue
		}
		common.Info("Modifying column type",
			zap.String("table", table),
			zap.String("column", spec.column),
			zap.String("from", currentType),
			zap.String("to", spec.columnType))
		pending = append(pending, pendingColumnSpec{spec: spec, currentType: currentType, nullable: nullable})
	}
	if len(pending) == 0 {
		return nil
	}

	clauses := make([]string, 0, len(pending))
	for _, item := range pending {
		clauses = append(clauses, fmt.Sprintf("MODIFY COLUMN %s %s", item.spec.column, item.spec.definition))
	}
	if err := db.WithContext(ctx).Exec("ALTER TABLE " + table + " " + strings.Join(clauses, ", ")).Error; err == nil {
		for _, item := range pending {
			discardOrphanedColumnValues(ctx, db, item.spec)
		}
		return nil
	}

	for _, item := range pending {
		if err := applyColumnSpecSingle(ctx, db, item.spec, item.currentType, item.nullable); err != nil {
			return err
		}
	}
	return nil
}

// applyColumnSpecSingle performs the original one-column ALTER. It is only used
// as the fallback after a batched ALTER fails.
func applyColumnSpecSingle(ctx context.Context, db *gorm.DB, spec columnSpec, currentType string, nullable bool) error {
	if spec.table == "tenant_llm" && spec.column == "api_key" && nullable &&
		normalizeColumnType(currentType) == "longtext" {
		return nil
	}
	if normalizeColumnType(currentType) == normalizeColumnType(spec.columnType) && nullable == spec.nullable {
		return nil
	}
	if err := db.WithContext(ctx).Exec(
		fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s %s", spec.table, spec.column, spec.definition),
	).Error; err != nil {
		common.Warn("Failed to modify column",
			zap.String("table", spec.table),
			zap.String("column", spec.column),
			zap.Error(err))
		if spec.strict {
			return fmt.Errorf("widen %s.%s to %s: %w", spec.table, spec.column, spec.columnType, err)
		}
		return nil
	}
	discardOrphanedColumnValues(ctx, db, spec)
	return nil
}

// discardOrphanedColumnValues clears values that the type change in spec leaves
// behind. This exists because a successful MODIFY says nothing about whether
// the surviving values are still meaningful: an int column converted to a
// hex-id column keeps "3", which every reader treats as an unresolved model
// reference rather than as the unset value it has become.
//
// Only lengths that cannot be a live reference are discarded, which is why the
// spec carries a set: widening varchar(32) to varchar(35) must keep the
// 32-character ids already stored while still clearing an int column's
// leftovers.
//
// LENGTH() is NULL on NULL rows and NULL NOT IN (...) is not true, so rows
// already unset are never counted or rewritten.
func discardOrphanedColumnValues(ctx context.Context, db *gorm.DB, spec columnSpec) {
	if len(spec.keepLengths) == 0 {
		return
	}

	accepted := make([]string, 0, len(spec.keepLengths))
	for _, length := range spec.keepLengths {
		accepted = append(accepted, fmt.Sprint(length))
	}
	keepList := strings.Join(accepted, ", ")

	stale := fmt.Sprintf("SELECT COUNT(1) FROM %s WHERE LENGTH(%s) NOT IN (%s)", spec.table, spec.column, keepList)
	var count int64
	if err := db.WithContext(ctx).Raw(stale).Scan(&count).Error; err != nil {
		common.Warn("Failed to count orphaned values",
			zap.String("table", spec.table),
			zap.String("column", spec.column),
			zap.Error(err))
		return
	}
	if count == 0 {
		return
	}

	common.Info("Discarding orphaned values from converted column",
		zap.String("table", spec.table),
		zap.String("column", spec.column),
		zap.Int64("count", count))
	result := db.WithContext(ctx).Exec(
		fmt.Sprintf("UPDATE %s SET %s = NULL WHERE LENGTH(%s) NOT IN (%s)", spec.table, spec.column, spec.column, keepList),
	)
	if result.Error != nil {
		common.Warn("Failed to discard orphaned values",
			zap.String("table", spec.table),
			zap.String("column", spec.column),
			zap.Error(result.Error))
	}
}

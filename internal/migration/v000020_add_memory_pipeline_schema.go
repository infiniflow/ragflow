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

package migration

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

func init() {
	register("Add the memory pipeline columns and consolidation table", addMemoryPipelineSchema)
}

// The row shapes below are this step's own definition of each table. A shipped
// step must not change when an entity does: the schema a database migrates to
// would otherwise depend on which binary ran the step. Only the columns this
// step adds are declared, plus the primary key GORM needs to know the table.

type memoryPipelineColumns struct {
	ID               string  `gorm:"column:id;primaryKey;size:32"`
	DecisionID       *string `gorm:"column:decision_id;size:256"`
	TenantDecisionID *string `gorm:"column:tenant_decision_id;size:35;index"`
	RerankID         *string `gorm:"column:rerank_id;size:128"`
	TenantRerankID   *string `gorm:"column:tenant_rerank_id;size:35;index"`
}

func (memoryPipelineColumns) TableName() string { return "memory" }

type memoryTaskKindColumn struct {
	TaskID string `gorm:"column:task_id;primaryKey;size:32"`
	Kind   string `gorm:"column:kind;size:16;not null;default:'extract';index"`
}

func (memoryTaskKindColumn) TableName() string { return "memory_task" }

type knowledgebaseMemoryColumns struct {
	ID                      string     `gorm:"column:id;primaryKey;size:32"`
	MemoryFactsTaskID       *string    `gorm:"column:memory_facts_task_id;size:32;index"`
	MemoryFactsTaskFinishAt *time.Time `gorm:"column:memory_facts_task_finish_at"`
	MemoryNotesTaskID       *string    `gorm:"column:memory_notes_task_id;size:32;index"`
	MemoryNotesTaskFinishAt *time.Time `gorm:"column:memory_notes_task_finish_at"`
}

func (knowledgebaseMemoryColumns) TableName() string { return "knowledgebase" }

type memoryConsolidationTable struct {
	MemoryID       string     `gorm:"column:memory_id;primaryKey;size:32"`
	Status         string     `gorm:"column:status;size:16;not null;default:'idle';index"`
	OwnerTaskID    string     `gorm:"column:owner_task_id;size:32;not null;default:''"`
	ConsolidatedAt *time.Time `gorm:"column:consolidated_at;default:null"`
	AttemptCount   int        `gorm:"column:attempt_count;not null;default:0"`
	LastError      string     `gorm:"column:last_error;type:text;not null"`
	CreateTime     *int64     `gorm:"column:create_time;index"`
	CreateDate     *time.Time `gorm:"column:create_date;index"`
	UpdateTime     *int64     `gorm:"column:update_time;index"`
	UpdateDate     *time.Time `gorm:"column:update_date;index"`
}

func (memoryConsolidationTable) TableName() string { return "memory_consolidation" }

// addMemoryPipelineSchema upgrades databases initialized before the memory
// knowledge-compilation pipeline added its columns and consolidation table.
// Those columns were introduced with the memory pipeline itself, but the
// versioned migration that shipped with it only backfilled memory_type and
// forgot to add the new schema. Existing databases therefore never received
// them; fresh databases get the same shape from the baseline AutoMigrate. Every
// operation here checks first so a partially applied migration can be retried.
func addMemoryPipelineSchema(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	migrator := db.Migrator()

	columnSpecs := []struct {
		model   any
		columns []string
	}{
		{&memoryPipelineColumns{}, []string{"DecisionID", "TenantDecisionID", "RerankID", "TenantRerankID"}},
		{&memoryTaskKindColumn{}, []string{"Kind"}},
		{&knowledgebaseMemoryColumns{}, []string{"MemoryFactsTaskID", "MemoryFactsTaskFinishAt", "MemoryNotesTaskID", "MemoryNotesTaskFinishAt"}},
	}
	for _, spec := range columnSpecs {
		if !migrator.HasTable(spec.model) {
			// A database that never had the table gets it from the baseline
			// AutoMigrate; nothing to add here.
			continue
		}
		for _, column := range spec.columns {
			if migrator.HasColumn(spec.model, column) {
				continue
			}
			if err := migrator.AddColumn(spec.model, column); err != nil {
				return fmt.Errorf("add %T.%s: %w", spec.model, column, err)
			}
		}
	}

	consolidation := &memoryConsolidationTable{}
	if !migrator.HasTable(consolidation) {
		if err := migrator.CreateTable(consolidation); err != nil {
			return fmt.Errorf("create %s: %w", consolidation.TableName(), err)
		}
	}

	for _, indexSpec := range []struct {
		model any
		names []string
	}{
		{&memoryPipelineColumns{}, []string{"idx_memory_tenant_decision_id", "idx_memory_tenant_rerank_id"}},
		{&memoryTaskKindColumn{}, []string{"idx_memory_task_kind"}},
		{&knowledgebaseMemoryColumns{}, []string{"idx_knowledgebase_memory_facts_task_id", "idx_knowledgebase_memory_notes_task_id"}},
	} {
		if !migrator.HasTable(indexSpec.model) {
			continue
		}
		for _, index := range indexSpec.names {
			if migrator.HasIndex(indexSpec.model, index) {
				continue
			}
			if err := migrator.CreateIndex(indexSpec.model, index); err != nil {
				return fmt.Errorf("create %T index %s: %w", indexSpec.model, index, err)
			}
		}
	}
	return nil
}

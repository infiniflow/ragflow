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

	"ragflow/internal/dao"
)

func init() {
	register("Add the ontology tables and index dataset model references", addOntologySchema)
}

// The row shapes below are this step's own definition of each table. A shipped
// step must not change when an entity does: the schema a database migrates to
// would otherwise depend on which binary ran the step.

type MigrationSchemaBaseModel struct {
	CreateTime *int64     `gorm:"column:create_time;index"`
	CreateDate *time.Time `gorm:"column:create_date;index"`
	UpdateTime *int64     `gorm:"column:update_time;index"`
	UpdateDate *time.Time `gorm:"column:update_date;index"`
}

type compilationTemplateVersionTable struct {
	ID          string  `gorm:"column:id;primaryKey;size:32"`
	TemplateID  string  `gorm:"column:template_id;size:32;not null;uniqueIndex:idx_template_version"`
	TenantID    string  `gorm:"column:tenant_id;size:32;index"`
	Version     int     `gorm:"column:version;not null;uniqueIndex:idx_template_version"`
	Name        string  `gorm:"column:name;size:128;not null"`
	Kind        string  `gorm:"column:kind;size:64;not null;index"`
	Config      string  `gorm:"column:config;type:text;not null"`
	Note        *string `gorm:"column:note;type:text"`
	PublishedBy *string `gorm:"column:published_by;size:64"`
	PublishedAt *int64  `gorm:"column:published_at"`
	MigrationSchemaBaseModel
}

func (compilationTemplateVersionTable) TableName() string {
	return "compilation_template_version"
}

type datasetModelRefTable struct {
	ID        string `gorm:"column:id;primaryKey;size:32"`
	TenantID  string `gorm:"column:tenant_id;size:32;not null;index:idx_dataset_model_ref_target,priority:1"`
	RefType   string `gorm:"column:ref_type;size:16;not null;index:idx_dataset_model_ref_target,priority:2;uniqueIndex:uni_dataset_model_ref,priority:2"`
	ModelRef  string `gorm:"column:model_ref;size:32;not null;index:idx_dataset_model_ref_target,priority:3;uniqueIndex:uni_dataset_model_ref,priority:3"`
	DatasetID string `gorm:"column:dataset_id;size:32;not null;uniqueIndex:uni_dataset_model_ref,priority:1"`
	MigrationSchemaBaseModel
}

func (datasetModelRefTable) TableName() string {
	return "dataset_model_ref"
}

type ontologyActionBindingTable struct {
	ID         string  `gorm:"column:id;primaryKey;size:32"`
	TenantID   string  `gorm:"column:tenant_id;size:32;not null;index:idx_action_binding_scope"`
	TemplateID string  `gorm:"column:template_id;size:32;not null;index:idx_action_binding_scope"`
	ActionName string  `gorm:"column:action_name;size:255;not null;index:idx_action_binding_scope"`
	DatasetID  string  `gorm:"column:dataset_id;size:32;not null;default:''"`
	MCPServer  string  `gorm:"column:mcp_server;size:255;not null"`
	MCPTool    string  `gorm:"column:mcp_tool;size:255;not null"`
	ArgMapping *string `gorm:"column:arg_mapping;type:json"`
	ReadOnly   bool    `gorm:"column:read_only;not null;default:0"`
	Enabled    bool    `gorm:"column:enabled;not null;default:1"`
	QACallable bool    `gorm:"column:qa_callable;not null;default:0"`
	Note       string  `gorm:"column:note;size:512;not null;default:''"`
	CreatedBy  string  `gorm:"column:created_by;size:32;not null;default:''"`
	MigrationSchemaBaseModel
}

func (ontologyActionBindingTable) TableName() string {
	return "ontology_action_binding"
}

type ontologyActionExecutionTable struct {
	ID              string  `gorm:"column:id;primaryKey;size:32"`
	TenantID        string  `gorm:"column:tenant_id;size:32;not null;index:idx_action_exec_scope"`
	TemplateID      string  `gorm:"column:template_id;size:32;not null;default:'';index:idx_action_exec_scope"`
	ActionName      string  `gorm:"column:action_name;size:255;not null;default:'';index:idx_action_exec_scope"`
	BindingID       string  `gorm:"column:binding_id;size:32;not null;default:''"`
	Mode            string  `gorm:"column:mode;size:16;not null;default:''"`
	MCPTool         string  `gorm:"column:mcp_tool;size:255;not null;default:''"`
	Verdict         string  `gorm:"column:verdict;size:16;not null;default:''"`
	VerdictReasons  string  `gorm:"column:verdict_reasons;type:json"`
	Status          string  `gorm:"column:status;size:16;not null;default:''"`
	RequestArg      *string `gorm:"column:request_arg;type:json"`
	InputDigest     string  `gorm:"column:input_digest;size:32;not null;default:''"`
	ResponseExcerpt string  `gorm:"column:response_excerpt;type:text"`
	Error           string  `gorm:"column:error;type:text"`
	DurationMS      int     `gorm:"column:duration_ms;not null;default:0"`
	OperatorID      string  `gorm:"column:operator_id;size:32;not null;default:''"`
	ConfirmedBy     string  `gorm:"column:confirmed_by;size:32;not null;default:''"`
	MigrationSchemaBaseModel
}

func (ontologyActionExecutionTable) TableName() string {
	return "ontology_action_execution"
}

type ontologyActionContractEditTable struct {
	ID         string `gorm:"column:id;primaryKey;size:32"`
	TenantID   string `gorm:"column:tenant_id;size:32;not null;index:idx_action_contract_edit_scope"`
	TemplateID string `gorm:"column:template_id;size:32;not null;default:'';index:idx_action_contract_edit_scope"`
	ActionName string `gorm:"column:action_name;size:255;not null;default:'';index:idx_action_contract_edit_scope"`
	ActionID   string `gorm:"column:action_id;size:64;not null;default:''"`
	DatasetID  string `gorm:"column:dataset_id;size:32;not null;default:''"`
	OperatorID string `gorm:"column:operator_id;size:32;not null;default:''"`
	Reason     string `gorm:"column:reason;type:text"`
	Before     string `gorm:"column:before;type:json"`
	After      string `gorm:"column:after;type:json"`
	MigrationSchemaBaseModel
}

func (ontologyActionContractEditTable) TableName() string {
	return "ontology_action_contract_edit"
}

type ontologyInsightTable struct {
	ID         string `gorm:"column:id;primaryKey;size:32"`
	TenantID   string `gorm:"column:tenant_id;size:32;not null;uniqueIndex:idx_ontology_insight_scope,priority:1"`
	TemplateID string `gorm:"column:template_id;size:32;not null;uniqueIndex:idx_ontology_insight_scope,priority:2"`
	DatasetID  string `gorm:"column:dataset_id;size:32;not null;uniqueIndex:idx_ontology_insight_scope,priority:3"`
	Version    int    `gorm:"column:version;not null"`
	AsOf       int64  `gorm:"column:as_of;not null"`
	Payload    string `gorm:"column:payload;type:text;not null"`
	MigrationSchemaBaseModel
}

func (ontologyInsightTable) TableName() string {
	return "ontology_insight"
}

type ontologyDriftDismissalTable struct {
	ID          string `gorm:"column:id;primaryKey;size:32"`
	TenantID    string `gorm:"column:tenant_id;size:32;not null;uniqueIndex:idx_ontology_drift_dismissal_scope,priority:1"`
	TemplateID  string `gorm:"column:template_id;size:32;not null;uniqueIndex:idx_ontology_drift_dismissal_scope,priority:2"`
	DatasetID   string `gorm:"column:dataset_id;size:32;not null;uniqueIndex:idx_ontology_drift_dismissal_scope,priority:3"`
	ClassName   string `gorm:"column:class_name;size:255;not null;uniqueIndex:idx_ontology_drift_dismissal_scope,priority:4"`
	Reason      string `gorm:"column:reason;type:text;not null"`
	DismissedBy string `gorm:"column:dismissed_by;size:32"`
	MigrationSchemaBaseModel
}

func (ontologyDriftDismissalTable) TableName() string {
	return "ontology_drift_dismissal"
}

// addOntologySchema creates the tables the ontology model library, action
// execution and insight measurement read, then fills dataset_model_ref from
// every dataset's stored parser_config. Those tables were introduced with the
// ontology feature but the versioned migration that shipped with it only
// handled an unrelated backfill, so existing databases never received them;
// fresh databases get the same shape from the baseline AutoMigrate.
func addOntologySchema(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	migrator := db.Migrator()
	tables := []any{
		&compilationTemplateVersionTable{},
		&datasetModelRefTable{},
		&ontologyActionBindingTable{},
		&ontologyActionExecutionTable{},
		&ontologyActionContractEditTable{},
		&ontologyInsightTable{},
		&ontologyDriftDismissalTable{},
	}
	for _, table := range tables {
		if !migrator.HasTable(table) {
			if err := migrator.CreateTable(table); err != nil {
				return fmt.Errorf("create %T: %w", table, err)
			}
		}
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(table); err != nil {
			return fmt.Errorf("parse %T: %w", table, err)
		}
		for _, field := range stmt.Schema.Fields {
			if field.DBName == "" || field.IgnoreMigration {
				continue
			}
			if migrator.HasColumn(table, field.Name) {
				continue
			}
			if err := migrator.AddColumn(table, field.Name); err != nil {
				return fmt.Errorf("add %T.%s: %w", table, field.Name, err)
			}
		}
		for _, index := range stmt.Schema.ParseIndexes() {
			if migrator.HasIndex(table, index.Name) {
				continue
			}
			if err := migrator.CreateIndex(table, index.Name); err != nil {
				return fmt.Errorf("create %T index %s: %w", table, index.Name, err)
			}
		}
	}

	if migrator.HasTable("knowledgebase") && migrator.HasTable(&datasetModelRefTable{}) {
		if _, err := dao.BackfillDatasetModelRefs(ctx, db); err != nil {
			return fmt.Errorf("backfill dataset model references: %w", err)
		}
	}
	return nil
}

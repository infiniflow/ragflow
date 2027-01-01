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

package admin

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A plan freezes child IDs before any parent is removed. Each table has one
// OR-combined predicate, so overlapping ownership relationships count once.
type userDeletionPlan struct {
	tables  map[string]bool
	rows    []*userDeletionRows
	byTable map[string]*userDeletionRows
	db      *gorm.DB
	err     error
}

type userDeletionRows struct {
	table      string
	conditions []string
	args       []any
}

func (p *userDeletionPlan) add(table, condition string, args ...any) {
	if !p.tables[table] {
		return
	}
	row := p.byTable[table]
	if row == nil {
		row = &userDeletionRows{table: table}
		p.byTable[table] = row
		p.rows = append(p.rows, row)
	}
	row.conditions = append(row.conditions, "("+condition+")")
	row.args = append(row.args, args...)
}

func (p *userDeletionPlan) ids(table, column, condition string, args ...any) []string {
	if p.err != nil || !p.tables[table] {
		return nil
	}
	var ids []string
	p.err = p.db.Table(table).Where(condition, args...).Pluck(column, &ids).Error
	return ids
}

func (p *userDeletionPlan) addIDs(table, column string, ids []string) {
	if len(ids) > 0 {
		p.add(table, column+" IN ?", ids)
	}
}

func (p *userDeletionPlan) query(db *gorm.DB, row *userDeletionRows) *gorm.DB {
	return db.Table(row.table).Where(strings.Join(row.conditions, " OR "), row.args...)
}

func identityTable(table string) bool {
	return table == "user" || table == "tenant" || table == "user_tenant"
}

func (p *userDeletionPlan) delete(db *gorm.DB, keepAccount bool, result *DeleteUserResult) error {
	for _, row := range p.rows {
		if keepAccount && identityTable(row.table) {
			continue
		}
		deleted := p.query(db, row).Delete(&map[string]any{})
		if deleted.Error != nil {
			return fmt.Errorf("delete %s: %w", row.table, deleted.Error)
		}
		count := int(deleted.RowsAffected)
		if count > 0 {
			result.DeletedDetails = append(result.DeletedDetails, fmt.Sprintf("- Deleted %d %s records.", count, row.table))
		}
		switch row.table {
		case "user":
			result.UserCount = count
		case "tenant":
			result.TenantCount = count
		case "user_tenant":
			result.UserTenantCount = count
		case "tenant_langfuse":
			result.LangfuseCount = count
		}
	}
	return nil
}

func userDeletionTables(db *gorm.DB) (map[string]bool, error) {
	names, err := db.Migrator().GetTables()
	if err != nil {
		return nil, err
	}
	tables := make(map[string]bool, len(names))
	for _, name := range names {
		tables[name] = true
	}
	return tables, nil
}

func (data *userDeletionData) databasePlan(ctx context.Context, db *gorm.DB, userID string, tables map[string]bool, lock bool) (*userDeletionPlan, error) {
	db = db.WithContext(ctx)
	p := &userDeletionPlan{db: db, tables: tables, byTable: make(map[string]*userDeletionRows)}
	// A missing primary resource table is a schema error, rather than an empty scan.
	for _, table := range []string{"user", "tenant", "user_tenant", "knowledgebase", "document", "file", "search"} {
		if !p.tables[table] {
			return nil, fmt.Errorf("missing resource table %s", table)
		}
	}
	owner := data.ownedTenantID
	scope, args := "user_id = ?", []any{userID}
	if owner != "" {
		scope += " OR tenant_id = ?"
		args = append(args, owner)
	}
	chats := p.ids("dialog", "id", scope, args...)
	canvases := p.ids("user_canvas", "id", scope, args...)
	searches := p.ids("search", "id", "created_by = ? OR (tenant_id = ? AND tenant_id <> '')", userID, owner)
	connectors := p.ids("connector", "id", scope, args...)
	providers := p.ids("tenant_model_provider", "id", scope, args...)
	templates := p.ids("compilation_template", "id", scope, args...)
	sessions := p.ids("conversation", "id", "user_id = ? OR dialog_id IN ?", userID, chats)
	apiSessions := p.ids("api_4_conversation", "id", "user_id = ? OR dialog_id IN ?", userID, append(append([]string{}, chats...), canvases...))
	if lock && len(sessions) > 0 {
		var locked []string
		if err := db.Table("conversation").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", sessions).Order("id").Pluck("id", &locked).Error; err != nil {
			return nil, err
		}
		sessions = locked
	}
	turns := p.ids("chat_turn", "id", "session_id IN ? OR user_id = ? OR (tenant_id = ? AND tenant_id <> '')", sessions, userID, owner)
	if lock && len(turns) > 0 {
		var locked []string
		if err := db.Table("chat_turn").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", turns).Order("id").Pluck("id", &locked).Error; err != nil {
			return nil, err
		}
		turns = locked
	}
	tasks := p.ids("ingestion_task", "id", "user_id = ? OR document_id IN ? OR dataset_id IN ?", userID, data.documentIDs, data.datasetIDs)
	logs := p.ids("pipeline_operation_log", "id", "document_id IN ? OR kb_id IN ? OR (tenant_id = ? AND tenant_id <> '')", data.documentIDs, data.datasetIDs, owner)
	memories := memoryIDs(data.memories)
	memoryTasks := p.ids("memory_task", "task_id", "memory_id IN ?", memories)
	p.addIDs("chat_turn_operation", "turn_id", turns)
	p.addIDs("chat_turn", "id", turns)
	for _, table := range []string{"conversation_message", "conversation_reference"} {
		p.addIDs(table, "conversation_id", sessions)
	}
	for _, table := range []string{"api_4_conversation_message", "api_4_conversation_reference"} {
		p.addIDs(table, "conversation_id", apiSessions)
	}
	p.addIDs("conversation", "id", sessions)
	p.addIDs("api_4_conversation", "id", apiSessions)
	p.addIDs("chat_channel", "chat_id", chats)
	p.add("chat_channel", scope, args...)
	p.addIDs("agent_webhook_credential", "canvas_id", canvases)
	p.add("agent_webhook_credential", scope, args...)
	p.addIDs("user_canvas_version", "user_canvas_id", canvases)
	p.addIDs("ingestion_task_log", "task_id", tasks)
	p.addIDs("ingestion_task_log", "pipeline_log_id", logs)
	p.addIDs("ingestion_task", "id", tasks)
	p.addIDs("memory_consolidation", "memory_id", memories)
	p.addIDs("memory_task", "memory_id", memories)
	p.addIDs("task", "id", memoryTasks)
	p.addIDs("task", "doc_id", data.documentIDs)
	p.addIDs("file2document", "document_id", data.documentIDs)
	p.addIDs("file2document", "file_id", data.fileIDs)
	for _, table := range []string{"connector2kb", "sync_logs"} {
		p.addIDs(table, "connector_id", connectors)
		p.addIDs(table, "kb_id", data.datasetIDs)
	}
	p.addIDs("compilation_template_version", "template_id", templates)
	p.addIDs("dataset_model_ref", "dataset_id", data.datasetIDs)
	p.addIDs("dataset_metadata_field", "kb_id", data.datasetIDs)
	for _, table := range []string{"knowledge_compile_docs", "knowledge_compile_write_locks", "knowledge_compile_docs_backlog", "knowledge_compile_docs_inflight", "wiki_document_dirty", "ontology_action_binding", "ontology_action_contract_edit", "ontology_drift_dismissal", "ontology_insight"} {
		p.addIDs(table, "dataset_id", data.datasetIDs)
	}
	p.addIDs("knowledge_compile_docs_backlog", "doc_id", data.documentIDs)
	p.addIDs("knowledge_compile_docs_inflight", "doc_id", data.documentIDs)
	p.addIDs("codex_thread_map", "session_id", sessions)
	p.addIDs("wiki_document_dirty", "document_id", data.documentIDs)
	p.addIDs("pipeline_operation_log", "id", logs)
	p.addIDs("tenant_model", "provider_id", providers)
	p.addIDs("tenant_model_instance", "provider_id", providers)
	p.addIDs("api_token", "dialog_id", append(append([]string{}, chats...), canvases...))
	p.add("api_token", scope, args...)
	p.add("invitation_code", scope, args...)
	// Extension tables can reference any of the resource IDs above.
	addEditionDeletionRows(p, data, userID, chats, canvases, searches, connectors)
	p.addIDs("dialog", "id", chats)
	p.addIDs("user_canvas", "id", canvases)
	p.addIDs("search", "id", searches)
	p.addIDs("connector", "id", connectors)
	p.addIDs("document", "id", data.documentIDs)
	p.addIDs("file", "id", data.fileIDs)
	p.addIDs("knowledgebase", "id", data.datasetIDs)
	p.addIDs("memory", "id", memories)
	p.addIDs("tenant_model_provider", "id", providers)
	p.addIDs("compilation_template", "id", templates)
	for _, table := range []string{"compilation_template_group", "mcp_server", "skill_spaces"} {
		p.add(table, scope, args...)
	}
	if owner != "" {
		for _, table := range []string{"skill_search_configs", "tenant_langfuse", "ontology_action_binding", "ontology_action_contract_edit", "ontology_action_execution", "ontology_drift_dismissal", "ontology_insight", "dataset_model_ref", "dataset_metadata_field", "knowledge_compile_docs", "wiki_document_dirty", "compilation_template_version", "codex_thread_map", "tenant_llm"} {
			p.add(table, "tenant_id = ?", owner)
		}
		p.add("user_tenant", "tenant_id = ?", owner)
		p.add("tenant", "id = ?", owner)
	}
	p.add("user_tenant", "user_id = ?", userID)
	p.add("user", "id = ?", userID)
	return p, p.err
}

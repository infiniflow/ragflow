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
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/migration/progress"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"ragflow/internal/server"
	"ragflow/internal/server/config"

	"go.uber.org/zap"

	// The desktop build's metadata store. The driver is pure Go, so it needs no
	// cgo and builds for every platform the desktop binary targets.
	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"

	// The vastbase metadata connection speaks lib/pq (DriverName "postgres"),
	// matching the document engine's client; the import registers the
	// database/sql driver regardless of which engines the binary links in,
	// and autoMigrateSafely classifies its error type.
	"github.com/lib/pq"
	gormLogger "gorm.io/gorm/logger"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
)

var DB *gorm.DB

// migrationAwareDialector hands out a namedIndexMigrator instead of the stock
// one.
//
// Both wrappers embed the concrete driver types, not gorm's interfaces. Embedding
// gorm.Dialector or gorm.Migrator promotes only the methods those interfaces
// declare, and gorm reaches capabilities such as ErrorTranslator,
// SavePointerDialectorInterface and BuildIndexOptionsInterface by type
// assertion on db.Dialector and db.Migrator() instead of through the
// interfaces. The storage driver exposes twenty migrator methods beyond
// gorm.Migrator, so forwarding them by hand loses one on every upgrade --
// usually surfacing as a runtime panic mid-migration.
type migrationAwareDialector struct {
	*mysql.Dialector
	column     *schema.Field
	columnType string
	indexPlan  *mysqlMigrationIndexPlan
}

// The capabilities gorm discovers by type assertion on db.Dialector.
var (
	_ gorm.Dialector                     = migrationAwareDialector{}
	_ gorm.ErrorTranslator               = migrationAwareDialector{}
	_ gorm.SavePointerDialectorInterface = migrationAwareDialector{}
)

func newMigrationAwareDialector(dsn string) gorm.Dialector {
	base := mysql.Open(dsn)
	if dialector, ok := base.(*mysql.Dialector); ok {
		return migrationAwareDialector{Dialector: dialector}
	}
	return base
}

func (d migrationAwareDialector) Migrator(db *gorm.DB) gorm.Migrator {
	migrator, ok := d.Dialector.Migrator(db).(mysql.Migrator)
	if !ok {
		// An unsupported driver shape degrades to the stock behaviour rather
		// than panicking: a foreign migrator means we get the redundant drops
		// back, which is what shipped before this wrapper existed.
		return d.Dialector.Migrator(db)
	}
	// Keep this dialector's scoped type mapping when the driver builds DDL.
	migrator.Migrator.Config.Dialector = d
	return namedIndexMigrator{Migrator: migrator, column: d.column, indexPlan: d.indexPlan}
}

func (d migrationAwareDialector) DataTypeOf(field *schema.Field) string {
	if d.column != nil && field.DBName == d.column.DBName {
		return d.columnType
	}
	if field.Schema == nil {
		return d.Dialector.DataTypeOf(field)
	}
	fieldCopy := *field
	kind, _ := mysqlColumnPolicy(field.Schema.Table, field.DBName)
	if kind == "" || !mysqlStoredColumnTypes[kind].MatchString(d.Dialector.DataTypeOf(field)) {
		return d.Dialector.DataTypeOf(field)
	}
	switch kind {
	case "integer":
		fieldCopy.Size = 32
	case "login", "string":
		fieldCopy.Size = 255
	}
	dataType := d.Dialector.DataTypeOf(&fieldCopy)
	if kind == "integer" && !field.NotNull {
		dataType += " NOT NULL"
	}
	return dataType
}

// namedIndexMigrator preserves stored datetime precision and leaves uniqueness
// to the named indexes declared with uniqueIndex tags and manual migrations.
type namedIndexMigrator struct {
	mysql.Migrator
	column    *schema.Field
	indexPlan *mysqlMigrationIndexPlan
}

// HasIndex suppresses index creation only for the currently planned table.
func (m namedIndexMigrator) HasIndex(value any, name string) bool {
	if m.indexPlan != nil {
		var skip bool
		_ = m.RunWithValue(value, func(stmt *gorm.Statement) error {
			skip = stmt.Table == m.indexPlan.table && m.indexPlan.skip[name]
			return nil
		})
		if skip {
			return true
		}
	}
	return m.Migrator.HasIndex(value, name)
}

var _ migrator.BuildIndexOptionsInterface = namedIndexMigrator{}

var mysqlDatetimeType = regexp.MustCompile(`(?i)^datetime(?:\([0-6]\))?$`)

// MigrateColumn preserves accepted stored definitions without changing cached
// fields or the declarations used for new tables and columns.
func (m namedIndexMigrator) MigrateColumn(dst interface{}, field *schema.Field, columnType gorm.ColumnType) error {
	storedType, ok := columnType.ColumnType()
	if field.IgnoreMigration || !ok {
		return m.Migrator.MigrateColumn(dst, field, columnType)
	}
	fieldCopy := *field
	preserve := mysqlDatetimeType.MatchString(storedType) &&
		mysqlDatetimeType.MatchString(strings.TrimSuffix(m.Migrator.Migrator.DataTypeOf(&fieldCopy), " NULL"))
	if err := m.RunWithValue(dst, func(stmt *gorm.Statement) error {
		kind, defaultValue := mysqlColumnPolicy(stmt.Table, field.DBName)
		if kind == "" {
			return nil
		}
		types := mysqlStoredColumnTypes[kind]
		nullable, known := columnType.Nullable()
		value, hasDefault := columnType.DefaultValue()
		if !types.MatchString(storedType) || !types.MatchString(m.Dialector.DataTypeOf(field)) {
			return nil
		}
		if !known {
			return fmt.Errorf("cannot inspect nullability of %s.%s", stmt.Table, field.DBName)
		}
		// GORM may relax a stored NOT NULL constraint when the model is nullable.
		// Keep the constraint on columns covered by this policy.
		if !nullable || kind == "integer" || mysqlFollowStoredNullability[stmt.Table+"."+field.DBName] ||
			mysqlFollowStoredNullabilityEE[stmt.Table+"."+field.DBName] {
			fieldCopy.NotNull = !nullable
		}
		if !hasDefault || value == defaultValue {
			fieldCopy.HasDefaultValue = hasDefault
			fieldCopy.DefaultValue = value
			fieldCopy.DefaultValueInterface = nil
			if hasDefault {
				fieldCopy.DefaultValueInterface = value
			}
		}
		if length, known := columnType.Length(); known && length > 0 {
			fieldCopy.Size = int(length)
		}
		preserve = true
		return nil
	}); err != nil {
		return err
	}
	if preserve {
		dialector := migrationAwareDialector{Dialector: &m.Dialector, column: &fieldCopy, columnType: storedType}
		db := m.DB.Session(&gorm.Session{})
		db.Dialector = dialector
		m.Migrator.Migrator.Config.DB = db
		m.Migrator.Migrator.Config.Dialector = dialector
	}
	return m.Migrator.MigrateColumn(dst, &fieldCopy, columnType)
}

// AlterColumn uses the same scoped field for DDL as for comparison; GORM's
// cached model would otherwise reintroduce the attributes we preserved.
func (m namedIndexMigrator) AlterColumn(dst any, name string) error {
	if m.column == nil || name != m.column.DBName {
		return m.Migrator.AlterColumn(dst, name)
	}
	return m.RunWithValue(dst, func(stmt *gorm.Statement) error {
		definition := m.FullDataTypeOf(m.column)
		if m.DontSupportRenameColumnUnique {
			definition.SQL = strings.Replace(definition.SQL, " UNIQUE ", " ", 1)
		}
		return m.DB.Exec("ALTER TABLE ? MODIFY COLUMN ? ?",
			clause.Table{Name: stmt.Table}, clause.Column{Name: name}, definition).Error
	})
}

// mysqlFollowStoredNullability lists columns where the Go model is stricter
// than an older Python-created column. GORM would otherwise make the column NOT
// NULL, which can rebuild the table. These columns still keep the declared
// nullability on fresh installs.
var mysqlFollowStoredNullability = map[string]bool{
	"connector.status":            true,
	"dialog.llm_id":               true,
	"search.tenant_id":            true,
	"user_canvas.canvas_category": true,
	"user_canvas_version.release": true,
}

var mysqlStoredColumnTypes = map[string]*regexp.Regexp{
	"integer":  regexp.MustCompile(`(?i)^(?:int|bigint)(?:\([0-9]+\))?$`),
	"login":    regexp.MustCompile(`(?i)^varchar\((?:191|255)\)$`),
	"string":   regexp.MustCompile(`(?i)^(?:varchar\(255\)|longtext)$`),
	"text":     regexp.MustCompile(`(?i)^(?:text|longtext)$`),
	"boolean":  regexp.MustCompile(`(?i)^(?:bool|boolean|tinyint\(1\))$`),
	"category": regexp.MustCompile(`(?i)^varchar\(32\)$`),
	// The Python release stored model references as varchar(128) and webhook
	// states as varchar(16); gorm renders the same widths for these columns.
	"model_ref": regexp.MustCompile(`(?i)^varchar\(128\)$`),
	// permission.resource_id and the billing payment enum columns were created
	// as varchar(32) or varchar(255) by the Python release while the Go models
	// declare the opposite width. Changing a utf8mb4 column between these two
	// widths crosses the 1-byte/2-byte length-prefix boundary, which MySQL can
	// only apply by rebuilding the table; accept either stored width.
	"resource_ref": regexp.MustCompile(`(?i)^varchar\((?:32|255)\)$`),
	// billing_subscription.status was created as varchar(255) while the Go
	// model declares varchar(16); narrowing across the utf8mb4 length-prefix
	// boundary rebuilds the table, so accept either stored width.
	"status_ref":   regexp.MustCompile(`(?i)^varchar\((?:16|255)\)$`),
	"real":         regexp.MustCompile(`(?i)^(?:double|float)$`),
	"short_status": regexp.MustCompile(`(?i)^varchar\(16\)$`),
	"char1":        regexp.MustCompile(`(?i)^varchar\(1\)$`),
	// The Python release stored user_tenant.status as varchar(1) while the Go
	// model declares varchar(16). Both widths use the same utf8mb4 length
	// prefix, so widening is INPLACE; keeping the stored width avoids that
	// rebuild entirely.
	"membership_status": regexp.MustCompile(`(?i)^varchar\((?:1|16)\)$`),
	// The Python release's custom JSONField subclassed LongTextField, so the
	// parser_config columns it created are longtext; the Go model declares
	// type:json for them (a type change MySQL can only apply by copying the
	// whole table).
	"json":  regexp.MustCompile(`(?i)^(?:json|longtext)$`),
	"extra": regexp.MustCompile(`(?i)^varchar\((?:512|1024)\)$`),
}

func mysqlColumnPolicy(table, column string) (kind, defaultValue string) {
	switch table + "." + column {
	case "tenant.credit":
		return "integer", "512"
	case "file_commit.file_count", "knowledgebase.chunk_num", "api_4_conversation.tokens",
		"api_4_conversation.round", "api_4_conversation.thumb_up":
		return "integer", "0"
	// task: the Python release created the numeric columns as int/float NOT NULL without
	// SQL defaults, and digest as text. The Go model declares int64/float64
	// with defaults, bigint/double widths, and longtext, so preserve the
	// stored shape to avoid a table copy on upgrade.
	case "task.from_page", "task.priority", "task.retry_count":
		return "integer", "0"
	case "task.to_page":
		return "integer", "100000000"
	case "task.process_duration", "task.progress":
		return "real", "0"
	case "task.digest":
		return "text", ""
	// dialog.top_n and dialog.rerank_candidates_count: the Python release
	// created them as int NOT NULL with defaults 6 and 64, while the Go model
	// declares int64/bigint without a default — a type change MySQL can only
	// apply by copying the whole table. Adopt the stored int and its defaults
	// for existing tables; new tables keep the bigint rendering, which gorm's
	// integer policy treats as compatible.
	case "dialog.top_n":
		return "integer", "6"
	case "dialog.rerank_candidates_count":
		return "integer", "64"
	// api_4_conversation.duration and the dialog float columns: existing
	// installations may store float or double, NOT NULL, with or without a
	// DB-level default, while the Go model declares float64 without a default.
	// Preserve the stored width/default so no whole-table ALTER is issued;
	// new tables keep the plain double rendering.
	case "api_4_conversation.duration":
		return "real", "0"
	// api_4_conversation.errors: the stored column may be longtext while the
	// Go model declares text. Both are accepted, so no narrowing ALTER is
	// issued on existing databases; new tables keep the declared text.
	case "api_4_conversation.errors":
		return "text", ""
	// connector: the Python release created the numeric fields as int NOT NULL without SQL
	// defaults and status as nullable varchar(16) without a default. The Go
	// model declares int64/bigint with defaults and NOT NULL status; preserve
	// the stored shape to avoid a table copy or a nullability rebuild. New
	// tables keep the declared rendering.
	case "connector.refresh_freq", "connector.prune_freq":
		return "integer", "0"
	case "connector.timeout_secs":
		return "integer", "3600"
	case "connector.status":
		return "short_status", "schedule"
	// connector2kb.auto_parse follows the same create_tables path: the
	// stored varchar(1) NOT NULL has no SQL default, while the Go model
	// declares default '1'. Adopt the stored default state; new tables keep
	// the declared default.
	case "connector2kb.auto_parse":
		return "char1", ""
	case "dialog.similarity_threshold":
		return "real", "0.2"
	case "dialog.vector_similarity_weight":
		return "real", "0.3"
	// dialog.description: the Python release's TextField created it as text, the Go model
	// declares longtext — a type change MySQL can only apply by copying the
	// whole table. Keep the stored text for existing tables; new tables get
	// longtext.
	case "dialog.description":
		return "text", ""
	// dialog.llm_id / dialog.rerank_id: the stored default may or may not be
	// present depending on which Python release created the column, and gorm
	// reconciles defaults bidirectionally. Adopt the stored default state so
	// either stored shape converges without DDL.
	case "dialog.llm_id", "dialog.rerank_id":
		return "model_ref", ""
	// dialog.prompt_type and dialog.top_k follow the same the Python release's create_tables
	// path: no SQL default, and top_k was stored as int. The Go model declares
	// the prompt default and an int64-backed bigint, so preserve the stored
	// shape while keeping the declared rendering for new columns.
	case "dialog.prompt_type":
		return "short_status", ""
	case "dialog.top_k":
		return "integer", ""
	// document: the Python release's create_tables omitted DB defaults and stored thumbnail
	// as text, token_num/chunk_num as int, progress/process_duration as float.
	// The Go model declares defaults, longtext, bigint and double; preserving
	// the stored shape avoids both metadata ALTERs and full-table copies.
	// New tables keep the declared rendering. source_type reuses the
	// varchar(128) model_ref kind.
	case "document.content_hash":
		return "category", ""
	case "document.size":
		return "integer", ""
	case "document.source_type":
		return "model_ref", ""
	case "document.status":
		return "char1", ""
	case "document.thumbnail":
		return "text", ""
	case "document.token_num", "document.chunk_num":
		return "integer", "0"
	case "document.progress", "document.process_duration":
		return "real", "0"
	// file.size / source_type follow the same create_tables path: the
	// stored columns are NOT NULL without a DB default, while the Go model
	// declares default 0 / ''. Adopt the stored shape so a steady-state start
	// issues no MODIFY; new tables keep the declared rendering.
	case "file.size":
		return "integer", ""
	case "file.source_type":
		return "model_ref", ""
	// file_commit.comments: the Python release's TextField created it as text, the Go model
	// declares longtext — a type change MySQL can only apply by copying the
	// whole table. Keep the stored text for existing tables; new tables get
	// longtext.
	case "file_commit.comments":
		return "text", ""
	// file_commit.message: the stored varchar(512) NOT NULL carries no DB-level
	// default while the Go model declares default:'' — gorm reconciles
	// defaults bidirectionally. Adopt the stored default state; new tables
	// keep the declared default.
	case "file_commit.message":
		return "extra", ""
	// knowledgebase.parser_config: the Python release's custom JSONField
	// subclasses LongTextField, so the stored column is longtext while the Go
	// model declares type:json — a type change MySQL can only apply by
	// copying the whole table. Keep the stored longtext for existing tables;
	// new tables get json.
	case "knowledgebase.parser_config":
		return "json", ""
	// knowledgebase.parser_id / permission and the memory varchar columns:
	// the historical DDL emits no DEFAULT, so columns it created carry no
	// DB-level default while the Go model declares defaults — gorm would
	// MODIFY each on the first Go start. Where a stored default does exist
	// (columns created by legacy migration scripts), adopting it avoids
	// the same ALTER in reverse. The policies are direction-agnostic: adopt
	// the stored default state whatever it is.
	case "knowledgebase.parser_id":
		return "category", "naive"
	// knowledgebase doc_num / token_num / pagerank: the Python release created
	// them as int NOT NULL without a DB-level default (the historical DDL
	// emits no DEFAULT) while the Go model declares int64/bigint with
	// default:0 — a type change MySQL can only apply by copying the whole
	// table, plus a default reconciliation ALTER. Adopt the stored int for
	// existing tables; new tables keep the bigint rendering, which gorm's
	// integer policy treats as compatible.
	case "knowledgebase.doc_num", "knowledgebase.token_num", "knowledgebase.pagerank":
		return "integer", "0"
	case "knowledgebase.language":
		return "category", "English"
	case "knowledgebase.status":
		return "char1", ""
	case "knowledgebase.permission", "memory.permissions", "user_canvas.permission":
		return "short_status", "me"
	// knowledgebase.avatar / description: the Python release's TextField created
	// them as text while the Go model declares longtext — a type change MySQL can
	// only apply by copying the whole table. Keep the stored text for existing
	// tables; new tables get longtext.
	case "knowledgebase.avatar", "knowledgebase.description":
		return "text", ""
	// knowledgebase similarity_threshold / vector_similarity_weight: the
	// historical DDL may carry no DB-level default while the Go model declares
	// default:0.2 / default:0.3 — gorm reconciles defaults bidirectionally.
	// Adopt the stored default state; new tables keep the declared rendering.
	case "knowledgebase.similarity_threshold":
		return "real", "0.2"
	case "knowledgebase.vector_similarity_weight":
		return "real", "0.3"
	case "memory.storage_type", "memory.forgetting_policy":
		return "category", "table"
	// memory.memory_type / memory_size: the Python release created them as int NOT NULL
	// without SQL defaults while the Go model declares bigint (nullable for
	// memory_type) with defaults — a type change MySQL can only apply by
	// copying the whole table, plus a nullability rebuild. The integer policy
	// adopts both the stored int and its nullability; new tables keep the
	// declared bigint rendering.
	case "memory.memory_type":
		return "integer", "1"
	case "memory.memory_size":
		return "integer", "5242880"
	// user_canvas.tags: the Python release added it through its migration
	// helper, whose apply_default step writes DEFAULT ''; whether a DB-level
	// default survived depends on the creating path. Adopt the stored default
	// state; new tables keep the declared rendering.
	case "user_canvas.tags":
		return "extra", ""
	// user_canvas.avatar, user_canvas.description and
	// user_canvas_version.description: the Python release's TextField created them as text,
	// while the Go models declare longtext — a type change MySQL can only
	// apply by copying the whole table. Keep the stored text for existing
	// tables; new tables get longtext.
	case "user_canvas.avatar", "user_canvas.description", "user_canvas_version.description":
		return "text", ""
	// llm_factories.logo, mcp_server.description and the memory prompt
	// columns: the Python release's TextField created them as text, the Go model declares
	// longtext — a type change MySQL can only apply by copying the whole
	// table. Keep the stored text for existing tables; new tables get
	// longtext.
	case "llm_factories.logo", "mcp_server.description",
		"memory.avatar", "memory.description", "memory.system_prompt", "memory.user_prompt":
		return "text", ""
	// pipeline_operation_log.progress_msg, the search text columns and the
	// sync_logs message columns: same the Python release's TextField → Go type:longtext
	// signature. Keep the stored text for existing tables; new tables get
	// longtext.
	case "pipeline_operation_log.progress_msg",
		"search.avatar", "search.description",
		"sync_logs.error_msg", "sync_logs.full_exception_trace":
		return "text", ""
	// sync_logs.task_type: the historical DDL omitted the DB default while the Go model
	// declares default 'sync' — gorm would MODIFY the column on first start.
	// Adopt the stored default state; new tables keep the declared rendering.
	case "sync_logs.task_type":
		return "category", ""
	// search.tenant_id: the legacy column is nullable while the Go model is
	// NOT NULL. Pair the category policy with mysqlFollowStoredNullability so
	// AutoMigrate keeps the stored nullability; fresh installs stay NOT NULL.
	case "search.tenant_id":
		return "category", ""
	// sync_logs counters: the Python release created them as int NOT NULL without SQL
	// defaults while the Go model declares nullable bigint with default:0 —
	// a type change MySQL can only apply by copying the whole table, plus a
	// nullability rebuild. The integer policy adopts the stored shape; new
	// tables keep the bigint rendering.
	case "sync_logs.new_docs_indexed", "sync_logs.total_docs_indexed",
		"sync_logs.docs_removed_from_index", "sync_logs.error_count":
		return "integer", "0"
	// compilation_template.config: the Python release created it as longtext while the Go
	// model declares text — a type change MySQL can only apply by copying the
	// whole table. Keep the stored longtext for existing tables; new tables
	// get text. is_builtin / status: the historical DDL omitted the DB defaults while the
	// Go model declares them; adopt the stored default state.
	case "compilation_template.config":
		return "text", ""
	case "compilation_template.is_builtin":
		// Older releases removed the DB default while the Go model declared
		// default:false. The restore migration puts DEFAULT 0 back; adopting
		// that literal keeps GORM from issuing a MODIFY on every start.
		return "boolean", "0"
	case "compilation_template.status":
		return "char1", ""
	// compilation_template_group.status: same default reconciliation as
	// compilation_template.status — the historical DDL emitted no DB default while the Go
	// model declares default:'1'.
	case "compilation_template_group.status":
		return "char1", ""
	// pipeline_operation_log.avatar: the Python release's TextField created it as text, the
	// Go model declares longtext — a type change MySQL can only apply by
	// copying the whole table. Keep the stored text for existing tables; new
	// tables get longtext.
	case "pipeline_operation_log.avatar":
		return "text", ""
	// migrateIngestionLogRunIdentity adds run_count as int NULL, while the Go
	// model's *int maps to bigint on MySQL. Keep the stored int so the ADD
	// COLUMN is not immediately followed by a whole-table-copy MODIFY; fresh
	// installs still get the declared bigint rendering.
	case "pipeline_operation_log.run_count":
		return "integer", ""
	// pipeline_operation_log progress / process_duration: the Python release
	// created them as float NOT NULL without a DB-level default while the Go
	// model declares float64/double with default:0 — a type change MySQL can
	// only apply by copying the whole table, plus a default reconciliation
	// ALTER. Adopt the stored float for existing tables; new tables keep the
	// double rendering, which gorm's real policy treats as compatible.
	case "pipeline_operation_log.progress", "pipeline_operation_log.process_duration":
		return "real", "0"
	// memory.temperature: the Python release created it as float NOT NULL without a DB
	// default while the Go model declares double with default 0.5 — a type
	// change MySQL can only apply by copying the whole table. Adopt the
	// stored float; new tables keep the double rendering.
	case "memory.temperature":
		return "real", "0.5"
	// pipeline_operation_log.task_type: the historical DDL emits no DEFAULT,
	// so tables it created carry no DB-level default while the Go model
	// declares default:'' — gorm would MODIFY the column on the first Go
	// start. Adopt the stored default state; new tables keep the declared
	// rendering.
	case "pipeline_operation_log.task_type":
		return "category", ""
	// tenant.status: the historical DDL emits no DEFAULT, so the column
	// created by create_tables carries no DB-level default while the Go model
	// declares default:'1' — gorm would MODIFY the column on the first Go
	// start. Adopt the stored default state; new tables keep the declared
	// rendering.
	case "tenant.status":
		return "char1", ""
	// user.color_schema / status and user_tenant.status: the historical DDL
	// emits no DEFAULT, so the columns created by create_tables carry no
	// DB-level default while the Go model declares defaults — gorm would
	// MODIFY each on the first Go start. Adopt the stored default state; new
	// tables keep the declared rendering. user_tenant.status keeps the
	// declared varchar(16) rendering for new tables while the stored
	// varchar(1) stays untouched (INPLACE widening is avoided entirely).
	case "user.color_schema":
		return "category", "Bright"
	case "user.status":
		return "char1", ""
	case "user_tenant.status":
		return "membership_status", ""
	case "user_tenant.invited_by":
		// migrateInvitedByNullable owns this change to the stored constraint.
		return "category", ""
	// user is_authenticated / is_active / is_anonymous: same default
	// reconciliation for the single-char flag columns.
	case "user.is_authenticated":
		return "char1", "1"
	case "user.is_active":
		return "char1", "1"
	case "user.is_anonymous":
		return "char1", "0"
	case "chat_channel.status":
		return "integer", "1"
	case "user.login_channel":
		return "login", ""
	case "canvas_template.avatar", "tenant_llm.api_key":
		return "text", ""
	case "user_canvas_version.release", "user_canvas.release":
		return "boolean", "0"
	case "canvas_template.canvas_category", "user_canvas.canvas_category":
		return "category", "agent_canvas"
	default:
		return mysqlColumnPolicyEE(table, column)
	}
}

// MigrateColumnUnique drops a unique constraint only once it exists. The stock
// implementation equates "this column carries some single-column UNIQUE index"
// with "this column carries a UNIQUE constraint", derives the matching default
// name (uni_<table>_<column>) and drops it. Our named indexes are created as
// indexes and never under that name, so the DROP always targets a missing
// object and MySQL answers 1091 -- once per column, on every startup. The
// add-constraint branch is left alone: it names its own object, so it cannot
// hit the same mismatch.
// phantomUniqueDrop reports whether the stock migrator is about to drop a
// unique constraint this schema never created. See MigrateColumnUnique.
func phantomUniqueDrop(field *schema.Field, columnType gorm.ColumnType) bool {
	unique, _ := columnType.Unique()
	return unique && !field.Unique
}

func (m namedIndexMigrator) MigrateColumnUnique(dst interface{}, field *schema.Field, columnType gorm.ColumnType) error {
	if phantomUniqueDrop(field, columnType) {
		return nil
	}
	return m.Migrator.MigrateColumnUnique(dst, field, columnType)
}

// vastbaseDialector hands out a vastbaseMigrator instead of the stock one.
// B mode reports the named unique indexes the manual migrations create as
// single-column UNIQUE constraints, so the stock migrator derives the
// matching uni_<table>_<column> name and drops a constraint no code path
// ever created; the PostgreSQL wire answers 42704 and aborts --migrate on
// the first affected model (user.email, then ingestion_task.document_id).
type vastbaseDialector struct {
	*postgres.Dialector
}

// The capabilities gorm discovers by type assertion on db.Dialector.
var (
	_ gorm.Dialector                     = vastbaseDialector{}
	_ gorm.ErrorTranslator               = vastbaseDialector{}
	_ gorm.SavePointerDialectorInterface = vastbaseDialector{}
)

func (d vastbaseDialector) Migrator(db *gorm.DB) gorm.Migrator {
	migrator, ok := d.Dialector.Migrator(db).(postgres.Migrator)
	if !ok {
		// An unsupported driver shape degrades to the stock behaviour rather
		// than panicking, mirroring newMigrationAwareDialector.
		return d.Dialector.Migrator(db)
	}
	return vastbaseMigrator{Migrator: migrator}
}

// vastbaseMigrator is the postgres counterpart of namedIndexMigrator: the
// same phantom unique-constraint drop, guarded by the same predicate.
type vastbaseMigrator struct {
	postgres.Migrator
}

var _ migrator.BuildIndexOptionsInterface = vastbaseMigrator{}

func (m vastbaseMigrator) MigrateColumnUnique(dst interface{}, field *schema.Field, columnType gorm.ColumnType) error {
	if phantomUniqueDrop(field, columnType) {
		return nil
	}
	return m.Migrator.MigrateColumnUnique(dst, field, columnType)
}

// isVastbaseMetaDB reports whether db runs on the vastbase dialector. Guarding
// by the wrapper type rather than Dialector.Name() keeps a future genuine
// PostgreSQL dialector out of the skip: instead of silently skipping schema
// alignment, it fails loudly at the MySQL-flavored catalog probes.
func isVastbaseMetaDB(db *gorm.DB) bool {
	_, ok := db.Dialector.(vastbaseDialector)
	return ok
}

// newVastbaseDialector builds the metadata-database dialector. lib/pq is the
// driver (DriverName "postgres"), matching the document engine's connection to
// the same instance; WithoutReturning is the returning_clause=False
// escape hatch, off by default because plain RETURNING is how GORM reads back
// auto-increment ids.
//
// The metadata database must run in B (MySQL) compatibility mode — created
// that way by docker/vastbase/init/01_init.sh, with the catalog emulation
// enabled by 02_bcompat.sh (lower_case_table_names=1): without it unquoted
// identifiers keep their written case and the uppercase INFORMATION_SCHEMA
// views the migrations probe do not resolve. B mode parses MySQL syntax over
// the PostgreSQL wire protocol, so hand-written DML, DDL and catalog SQL all
// stay verbatim MySQL; no dialect branching is needed.
func newVastbaseDialector(cfg config.VastbaseMetaConfig) gorm.Dialector {
	base := postgres.New(postgres.Config{
		DriverName:       "postgres",
		DSN:              buildVastbaseMetaDSN(cfg),
		WithoutReturning: cfg.DisableReturning,
	})
	if dialector, ok := base.(*postgres.Dialector); ok {
		return vastbaseDialector{Dialector: dialector}
	}
	return base
}

// isLocalMetaDBHost reports whether the metadata host is loopback or a
// unix-socket path — the only addresses allowed to default to plaintext.
func isLocalMetaDBHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "localhost", "127.0.0.1", "::1", "[::1]":
		return true
	}
	return strings.HasPrefix(host, "/")
}

// quoteMetaDSNValue wraps a lib/pq keyword-DSN value in single quotes so
// hosts/users/passwords with special characters cannot break the DSN.
func quoteMetaDSNValue(v string) string {
	r := strings.ReplaceAll(v, `\`, `\\`)
	r = strings.ReplaceAll(r, `'`, `\'`)
	return "'" + r + "'"
}

// customMySQLTLSConfig is the name under which the CA-backed tls.Config is
// registered with go-sql-driver/mysql.
const customMySQLTLSConfig = "ragflow-mysql-custom"

// buildMySQLMetaDSN builds the go-sql-driver/mysql DSN for the metadata
// database. `tls` is optional, as managed MySQL offerings often require TLS.
// The built-in modes are passed through verbatim; `custom`
// verifies the server certificate against a PEM CA bundle in `tls_ca_file`
// in addition to the system roots. go-sql-driver has no
// allowPublicKeyRetrieval option: it requests the RSA public key itself
// during plaintext caching_sha2_password authentication, and an unknown DSN
// parameter would be sent as a system variable and rejected.
func buildMySQLMetaDSN(cfg config.MySQLConfig) (string, error) {
	params := url.Values{}
	params.Set("charset", cfg.Charset)
	params.Set("parseTime", "True")
	params.Set("loc", "Local")
	switch cfg.TLS {
	case "", "false":
		// No TLS, as before TLS was configurable.
	case "custom":
		if cfg.TLSCAFile == "" {
			return "", errors.New(`mysql.tls "custom" requires mysql.tls_ca_file`)
		}
		if err := registerMySQLCATLSConfig(cfg.TLSCAFile); err != nil {
			return "", err
		}
		params.Set("tls", customMySQLTLSConfig)
	default:
		// "true", "skip-verify" and "preferred" are recognized directly by
		// the driver. Anything else would be sent as a system variable.
		params.Set("tls", cfg.TLS)
	}
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?%s",
		cfg.User,
		cfg.Password,
		cfg.Host,
		cfg.Port,
		cfg.DatabaseName,
		params.Encode(),
	), nil
}

// registerMySQLCATLSConfig registers a tls.Config that verifies the MySQL
// server certificate against the system root CAs plus the PEM bundle in
// caFile. Registering again on startup replaces the previous registration.
func registerMySQLCATLSConfig(caFile string) error {
	pemBytes, err := os.ReadFile(caFile)
	if err != nil {
		return fmt.Errorf("read mysql.tls_ca_file: %w", err)
	}
	rootCAs, err := x509.SystemCertPool()
	if err != nil || rootCAs == nil {
		rootCAs = x509.NewCertPool()
	}
	if !rootCAs.AppendCertsFromPEM(pemBytes) {
		return fmt.Errorf("mysql.tls_ca_file contains no valid PEM certificates: %s", caFile)
	}
	return mysqldriver.RegisterTLSConfig(customMySQLTLSConfig, &tls.Config{RootCAs: rootCAs})
}

// buildVastbaseMetaDSN builds the lib/pq keyword DSN for the Vastbase metadata
// database, mirroring the document engine's DSN contract: quoted values, an
// empty ssl_mode resolved by host (disable on loopback, verify-full on every
// other TCP host) and the same connect/statement timeouts. lib/pq forwards
// unrecognized keywords as startup parameters, which is how statement_timeout
// reaches the server.
func buildVastbaseMetaDSN(cfg config.VastbaseMetaConfig) string {
	sslMode := cfg.SSLMode
	if sslMode == "" {
		if isLocalMetaDBHost(cfg.Host) {
			sslMode = "disable"
		} else {
			sslMode = "verify-full"
		}
	}
	parts := []string{
		fmt.Sprintf("host=%s", quoteMetaDSNValue(cfg.Host)),
		fmt.Sprintf("port=%d", cfg.Port),
		fmt.Sprintf("user=%s", quoteMetaDSNValue(cfg.User)),
		fmt.Sprintf("dbname=%s", quoteMetaDSNValue(cfg.DatabaseName)),
		fmt.Sprintf("sslmode=%s", quoteMetaDSNValue(sslMode)),
	}
	if cfg.Password != "" {
		parts = append(parts, fmt.Sprintf("password=%s", quoteMetaDSNValue(cfg.Password)))
	}
	parts = append(parts, "connect_timeout=30", "statement_timeout=300000")
	return strings.Join(parts, " ")
}

// ensureSyncLogFetchRetrySetColumn adds fetch_retry_set before AutoMigrate on
// dialects whose ADD COLUMN rejects a NOT NULL column on a populated table.
// Vastbase reports the postgres dialect and parses MySQL DDL verbatim in B
// mode, matching the versioned step's DDL. MySQL fills an added NOT NULL text
// column with an empty string itself, and SQLite goes through addSQLiteColumn.
func ensureSyncLogFetchRetrySetColumn(ctx context.Context, db *gorm.DB) error {
	if db.Dialector.Name() != "postgres" {
		return nil
	}
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&entity.SyncLogs{}) || migrator.HasColumn(&entity.SyncLogs{}, "fetch_retry_set") {
		return nil
	}
	return db.WithContext(ctx).Exec("ALTER TABLE sync_logs ADD COLUMN fetch_retry_set longtext NOT NULL DEFAULT ''").Error
}

// autoMigrateModels lists every entity AutoMigrate converges, as one source
// for InitDB and the dialect shape tests.
func autoMigrateModels() []interface{} {
	// tenant_llm, llm and llm_factories are historical tables. They are not
	// created or converged here; the HasTable-guarded manual migrations still
	// read tenant_llm when an existing installation has data in it.
	dataModels := []interface{}{
		&entity.User{},
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.File{},
		&entity.File2Document{},
		&entity.Chat{},
		&entity.ChatChannel{},
		&entity.ChatSession{},
		&entity.ConversationMessage{},
		&entity.Task{},
		&entity.APIToken{},
		&entity.API4Conversation{},
		&entity.API4ConversationMessage{},
		&entity.Knowledgebase{},
		&entity.InvitationCode{},
		&entity.Document{},
		&entity.UserCanvas{},
		&entity.AgentWebhookCredential{},
		&entity.CanvasTemplate{},
		&entity.UserCanvasVersion{},
		&entity.TenantLangfuse{},
		&entity.SystemSettings{},
		&entity.Connector{},
		&entity.Connector2Kb{},
		&entity.SyncLogs{},
		&entity.MCPServer{},
		&entity.Memory{},
		&entity.MemoryTask{},
		&entity.MemoryConsolidation{},
		&entity.Search{},
		&entity.PipelineOperationLog{},
		&entity.TimeRecord{},
		&entity.License{},
		&entity.SkillSpace{},
		&entity.SkillSearchConfig{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
		&entity.TenantModelProvider{},
		&entity.IngestionTask{},
		&entity.IngestionTaskLog{},
		&entity.KnowledgeCompileDataset{},
		&entity.KnowledgeCompileWriteLock{},
		&entity.KnowledgeCompileBacklog{},
		&entity.KnowledgeCompileInflight{},
		&entity.WikiDocumentDirty{},
		// The write intents (metadata, projection, blob) are enterprise tables:
		// they exist to repair a change that straddles the metadata database and
		// something without a transaction, which only that edition records. The
		// community build compiles the same paths but opens no intent, so it
		// carries neither the tables nor their sweeps.
		// Knowledge-compile compilation templates and their groups. The Go
		// KnowledgeCompilerComponent resolves a compilation_template (or group)
		// from these tables at runtime, so the Go side must guarantee they exist.
		&entity.CompilationTemplate{},
		&entity.CompilationTemplateGroup{},
		// Published model snapshots. Compilation reads the snapshot named by
		// compilation_template.version, so the table has to exist before the
		// first publish and not only when a model is restored.
		&entity.CompilationTemplateVersion{},
		// Which compilation models each dataset compiles against. The model
		// library answers "what breaks if I change this" from this table, so it
		// is created here and backfilled once from parser_config.
		&entity.DatasetModelRef{},
		// Action execution: the tool mapping and the audit trail. Kept out of the
		// engine because neither is derived from the corpus — a recompile must not
		// be able to rewrite which tool runs an action, and an audit row must
		// outlive the row it talks about.
		&entity.OntologyActionBinding{},
		&entity.OntologyActionExecution{},
		&entity.OntologyActionContractEdit{},
		// The measured half of a model, written when a compile finishes. Kept out
		// of the engine for the same reason as the action tables: the numbers
		// describe a scope that may be recompiled, and a recompile must replace
		// them rather than accumulate a second copy.
		&entity.OntologyInsight{},
		// A decision, unlike a measurement: dismissing a finding has to outlive
		// the compile that produced it, or the list trains its reader to ignore
		// it.
		&entity.OntologyDriftDismissal{},
		// mode 8 session -> Codex thread mapping (runtime table; see codexagent).
		&entity.CodexThreadMap{},
	}
	dataModels = append(dataModels, PermissionDataModelsEE()...)
	dataModels = append(dataModels, billingDataModelsEE()...)
	dataModels = append(dataModels, chunkVersionDataModelsEE()...)
	dataModels = append(dataModels, fileCommitDataModelsEE()...)
	dataModels = append(dataModels, datasetVersionDataModelsEE()...)
	// The enterprise write-intent tables (metadata, projection, blob). The
	// community build returns none here, and its paths open no intent.
	dataModels = append(dataModels, intentDataModelsEE()...)
	return dataModels
}

// InitDB opens the metadata database.
func InitDB() error {
	globalConfig := server.GetConfig()

	// The metadata database dialect: mysql/oceanbase share the MySQL wire
	// path, vastbase speaks PostgreSQL.
	var dialector gorm.Dialector
	var maxConnections, staleTimeout int
	switch globalConfig.DatabaseType() {
	case "vastbase":
		vastbaseConfig := globalConfig.GetVastbaseMetaConfig()
		dialector = newVastbaseDialector(vastbaseConfig)
		maxConnections = vastbaseConfig.MaxConnections
		staleTimeout = vastbaseConfig.StaleTimeout
	case "sqlite":
		sqliteConfig := globalConfig.GetSQLiteConfig()
		if sqliteConfig.Path == "" {
			return fmt.Errorf("sqlite path is empty")
		}
		// The DAO's hand-written SQL uses REGEXP for canvas tag filtering;
		// SQLite has the operator but no implementation.
		if err := registerSQLiteRegexp(); err != nil {
			return fmt.Errorf("failed to register the SQLite REGEXP function: %w", err)
		}
		// WAL lets a reader proceed while a write is in flight, and the busy
		// timeout covers the short overlaps that remain; the desktop process is
		// the only writer.
		dsn := "file:" + filepath.ToSlash(sqliteConfig.Path) +
			"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
		dialector = sqlite.Open(dsn)
		maxConnections = 6
		staleTimeout = 0
	default:
		databaseConfig := globalConfig.GetMySQLConfig()
		dsn, err := buildMySQLMetaDSN(databaseConfig)
		if err != nil {
			return fmt.Errorf("build mysql dsn: %w", err)
		}
		dialector = newMigrationAwareDialector(dsn)
		maxConnections = databaseConfig.MaxConnections
		staleTimeout = databaseConfig.StaleTimeout
	}

	// Set log level
	var gormLogLevel gormLogger.LogLevel
	if globalConfig.GetMode() == "debug" {
		gormLogLevel = gormLogger.Info
	} else {
		gormLogLevel = gormLogger.Silent
	}

	// Connect to database
	var err error
	DB, err = gorm.Open(dialector, &gorm.Config{
		Logger: gormLogger.Default.LogMode(gormLogLevel),
		NowFunc: func() time.Time {
			return time.Now().Local()
		},
		TranslateError: true,
	})
	if err != nil {
		return fmt.Errorf("failed to connect database: %w", err)
	}

	// Get general database object sql.DB
	sqlDB, err := DB.DB()
	if err != nil {
		return fmt.Errorf("failed to get database instance: %w", err)
	}

	// Set connection pool
	sqlDB.SetMaxIdleConns(maxConnections)
	sqlDB.SetMaxOpenConns(maxConnections)
	sqlDB.SetConnMaxLifetime(time.Duration(staleTimeout) * time.Second)

	return nil
}

// MigrateLegacy applies the historical metadata schema and data upgrades.
func MigrateLegacy(ctx context.Context, db *gorm.DB) error {
	var err error
	// Auto migrate all dataModels
	dataModels := autoMigrateModels()

	if db.Dialector.Name() == "sqlite" {
		// A desktop store is created by this binary and only ever upgraded by
		// it, so it needs "create what is missing", not the convergence the
		// other branches perform. AutoMigrate cannot do that on SQLite: it has
		// no ALTER COLUMN, so GORM converges an existing table by rebuilding it,
		// and the rebuild fails as soon as the model and the file disagree.
		if err = progress.RunStep(ctx, "Migrate SQLite schema", func() error {
			return migrateSQLiteStore(ctx, db, dataModels)
		}); err != nil {
			return err
		}
		if err = runMigrationStep(ctx, db, "Migrate agent session versions", migrateAgentSessionVersions); err != nil {
			return fmt.Errorf("failed to migrate agent session versions: %w", err)
		}
	} else {
		// Mirror the Python flow, where tools/scripts/run_migrations.sh runs before
		// the ORM creates and converges the schema: the manual migrations have to see
		// the legacy tables as they are. Running them after AutoMigrate would let
		// AutoMigrate rewrite tenant_model.model_type from text to int before the
		// model_type_merge step can read what the Python migration wrote.
		if err = runMigrationStep(ctx, db, "Run manual migrations", RunMigrations); err != nil {
			return fmt.Errorf("failed to run manual migrations: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Migrate ingestion log run identity", migrateIngestionLogRunIdentity); err != nil {
			return err
		}
		if err = runMigrationStep(ctx, db, "Deduplicate user_tenant memberships", migrateUserTenantDuplicates); err != nil {
			return fmt.Errorf("failed to deduplicate user_tenant memberships: %w", err)
		}
		// The memory table's decision model columns were named after a chat model
		// they never were. Rename them before AutoMigrate, which would otherwise
		// add the correctly named columns empty and leave the configuration in the
		// old ones. It runs on the handle being migrated, not the package global.
		if err = migrateMemoryDecisionColumns(ctx, db); err != nil {
			return fmt.Errorf("failed to rename the memory decision model columns: %w", err)
		}
		// A database created before version tracking runs this baseline before
		// versioned step 000011, so AutoMigrate would add fetch_retry_set as
		// NOT NULL without a default on a populated sync_logs table. Prepare
		// the column with its default first on dialects that need it.
		if err = runMigrationStep(ctx, db, "Prepare sync_logs.fetch_retry_set", ensureSyncLogFetchRetrySetColumn); err != nil {
			return fmt.Errorf("failed to prepare sync_logs.fetch_retry_set: %w", err)
		}

		if err = runMigrationStep(ctx, db, "Prepare resource user IDs before indexes", prepareResourceUserIDs); err != nil {
			return fmt.Errorf("prepare resource user IDs: %w", err)
		}

		if err = progress.RunStep(ctx, "Migrate database schema", func() error {
			return migrateDatabaseSchema(ctx, db, dataModels)
		}); err != nil {
			return err
		}

		if err = runMigrationStep(ctx, db, "Migrate billing schema", migrateBillingSchemaEE); err != nil {
			return fmt.Errorf("failed to migrate billing schema: %w", err)
		}

		// The backfill needs the new message schema, and must run before
		// ingestion conversion advances the shared migration version.
		if err = runMigrationStep(ctx, db, "Migrate conversation history", migrateConversationHistory); err != nil {
			return fmt.Errorf("failed to migrate conversation history: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Migrate ingestion parser configs", migrateIngestionParserConfigs); err != nil {
			return fmt.Errorf("failed to migrate ingestion parser configs: %w", err)
		}

		if err = runMigrationStep(ctx, db, "Backfill tenant model max tokens", migrateTenantModelMaxTokens); err != nil {
			return fmt.Errorf("failed to backfill tenant model max_tokens: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Migrate permissions", migratePermissions); err != nil {
			return fmt.Errorf("failed to migrate permissions: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Migrate tenant default models", migrateTenantDefaultModels); err != nil {
			return fmt.Errorf("failed to migrate tenant default models: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Migrate tenant model provider unique index", migrateTenantModelProviderUserUniqueIndex); err != nil {
			return fmt.Errorf("failed to migrate tenant model provider unique index: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Split knowledge compilation queues", migrateKnowledgeCompileQueues); err != nil {
			return fmt.Errorf("failed to split knowledge compilation queues: %w", err)
		}

		// Add pipeline_version_id columns and lock existing dataflow bindings to a
		// version. Runs after the lower-target migrations so the marker advances to
		// v1.0.0-rc3.dev6 after every lower-target migration (notably the
		// v1.0.0-rc3.dev5 tenant default-model column drop) has already run.
		if err = runMigrationStep(ctx, db, "Add DSL version columns", MigrateDSLVersionColumns); err != nil {
			return fmt.Errorf("failed to add DSL version columns: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Backfill DSL version bindings", BackfillDSLVersionBindings); err != nil {
			return fmt.Errorf("failed to backfill DSL version bindings: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Backfill resource user IDs", migrateResourceUserIDs); err != nil {
			return fmt.Errorf("failed to backfill resource user IDs: %w", err)
		}
		// Normalize the Python / early-Go ingestion shapes that the earlier
		// parser-config step deliberately left in component nodes and custom canvas DSLs.
		if err = runMigrationStep(ctx, db, "Normalize legacy ingestion configs", migrateIngestionLegacyConfigs); err != nil {
			return fmt.Errorf("failed to normalize legacy ingestion configs: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Migrate agent session versions", migrateAgentSessionVersions); err != nil {
			return fmt.Errorf("failed to migrate agent session versions: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Clean up legacy license", migrateLegacyLicense); err != nil {
			return fmt.Errorf("failed to clean up legacy license: %w", err)
		}
		if err = runMigrationStep(ctx, db, "Clear superuser model provider scope", migrateSuperuserModelProviderScope); err != nil {
			return fmt.Errorf("failed to clear superuser model provider scope: %w", err)
		}
	}
	if err = runMigrationStep(ctx, db, "Migrate connector identity schema", MigrateConnectorIdentitySchema); err != nil {
		return fmt.Errorf("failed to migrate connector identity schema: %w", err)
	}
	if err = runMigrationStep(ctx, db, "Ensure user.last_login_tenant", ensureLastLoginTenantColumn); err != nil {
		return fmt.Errorf("failed to ensure user.last_login_tenant: %w", err)
	}
	if err = runMigrationStep(ctx, db, "Migrate chat channel conversations", MigrateChatChannelConversations); err != nil {
		return err
	}
	// Conversation lists filter by dialog and usually order by update time.
	for _, table := range []string{"conversation", "api_4_conversation"} {
		if err = progress.RunStep(ctx, "Ensure conversation list index on "+table, func() error {
			indexName := "idx_" + table + "_dialog_updated"
			if db.WithContext(ctx).Migrator().HasIndex(table, indexName) {
				return nil
			}
			return db.WithContext(ctx).Exec("CREATE INDEX " + indexName + " ON " + table + " (dialog_id, update_time, id)").Error
		}); err != nil {
			return fmt.Errorf("create conversation list index for %s: %w", table, err)
		}
	}
	if err = EnsureFileTenantNameIndex(ctx, db); err != nil {
		return err
	}
	EnsureDocumentLowerNameIndex(ctx, db)
	// Older databases may still need this column after legacy schema convergence.
	if err = runMigrationStep(ctx, db, "Migrate ingestion task pipeline log ID", migrateIngestionTaskPipelineLogID); err != nil {
		return err
	}
	return nil
}

func ensureLastLoginTenantColumn(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&entity.User{}) || migrator.HasColumn(&entity.User{}, "LastLoginTenant") {
		return nil
	}
	return migrator.AddColumn(&entity.User{}, "LastLoginTenant")
}

const (
	documentLowerNameIndexName = "idx_document_kb_lower_name"
	fileTenantNameIndexName    = "idx_file_tenant_name"
)

// EnsureFileTenantNameIndex creates the composite (tenant_id, name) index on
// file so root-folder lookups avoid scanning every file in a tenant.
func EnsureFileTenantNameIndex(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&entity.File{}) ||
		!migrator.HasColumn(&entity.File{}, "tenant_id") ||
		!migrator.HasColumn(&entity.File{}, "name") ||
		migrator.HasIndex(&entity.File{}, fileTenantNameIndexName) {
		return nil
	}
	if err := db.WithContext(ctx).Exec("CREATE INDEX " + fileTenantNameIndexName + " ON file (tenant_id, name)").Error; err != nil {
		if !migrator.HasIndex(&entity.File{}, fileTenantNameIndexName) {
			return fmt.Errorf("create file tenant/name index: %w", err)
		}
	}
	return nil
}

var documentLowerNameIndexDegraded sync.Map

func documentLowerNameIndexDegradedKey(db *gorm.DB) (any, bool) {
	if db == nil {
		return nil, false
	}
	if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
		return sqlDB, true
	}
	if db.Config != nil && db.Config.ConnPool != nil {
		return db.Config.ConnPool, true
	}
	return nil, false
}

// EnsureDocumentLowerNameIndex creates a functional index on
// (kb_id, LOWER(name)) so NameExistsInKB stays on an index instead of scanning
// every document in a dataset. Functional key parts require MySQL >= 8.0.13
// (or expression-index support on PostgreSQL/SQLite); older servers degrade
// once per database handle with a warning rather than failing startup or
// repeating the failed DDL on every call.
func EnsureDocumentLowerNameIndex(ctx context.Context, db *gorm.DB) {
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&entity.Document{}) ||
		!migrator.HasColumn(&entity.Document{}, "kb_id") ||
		!migrator.HasColumn(&entity.Document{}, "name") {
		return
	}
	key, hasKey := documentLowerNameIndexDegradedKey(db)
	if migrator.HasIndex(&entity.Document{}, documentLowerNameIndexName) {
		if hasKey {
			documentLowerNameIndexDegraded.Delete(key)
		}
		return
	}
	if hasKey {
		if _, degraded := documentLowerNameIndexDegraded.Load(key); degraded {
			return
		}
	}
	ddl := documentLowerNameIndexDDL(db.Dialector.Name())
	if err := db.WithContext(ctx).Exec(ddl).Error; err != nil && !migrator.HasIndex(&entity.Document{}, documentLowerNameIndexName) {
		if hasKey {
			if _, alreadyDegraded := documentLowerNameIndexDegraded.LoadOrStore(key, struct{}{}); alreadyDegraded {
				return
			}
		}
		common.Warn("Failed to create functional document name index (requires MySQL >= 8.0.13 or expression-index support); NameExistsInKB will fall back to kb_id index",
			zap.String("index", documentLowerNameIndexName),
			zap.String("dialect", db.Dialector.Name()),
			zap.Error(err))
	}
}

func documentLowerNameIndexDDL(dialect string) string {
	if dialect == "mysql" {
		return "CREATE INDEX " + documentLowerNameIndexName + " ON document (kb_id, (LOWER(name)))"
	}
	return "CREATE INDEX " + documentLowerNameIndexName + " ON document (kb_id, LOWER(name))"
}

// GetDB get database instance
func GetDB() *gorm.DB {
	return DB
}

func migrateDatabaseSchema(ctx context.Context, db *gorm.DB, models []interface{}) error {
	for _, model := range models {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(model); err != nil {
			return fmt.Errorf("failed to parse model %T: %w", model, err)
		}
		if err := progress.RunStep(ctx, "table "+stmt.Table, func() error {
			if handled, err := migrateMySQLModelSchema(ctx, db, model, stmt); handled || err != nil {
				return err
			}
			if err := autoMigrateSafely(ctx, db, model); err != nil {
				return err
			}
			return deduplicateModelIndexes(ctx, db, model)
		}); err != nil {
			return fmt.Errorf("failed to migrate model %T: %w", model, err)
		}
	}
	return nil
}

// deduplicateModelIndexes removes redundant indexes with older names after
// AutoMigrate has created the GORM-named definitions. It only considers ordinary
// model indexes whose full ordered column list is declared in the current schema.
// A unique index can satisfy the same non-unique lookup and is retained in
// preference to a non-unique copy.
func deduplicateModelIndexes(ctx context.Context, db *gorm.DB, model interface{}) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return fmt.Errorf("parse model indexes: %w", err)
	}
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(model) {
		return nil
	}
	expectedIndexes := stmt.Schema.ParseIndexes()
	if len(expectedIndexes) == 0 {
		return nil
	}
	indexes, err := migrator.GetIndexes(model)
	if err != nil {
		return fmt.Errorf("inspect indexes: %w", err)
	}
	droppedIndexes := make(map[string]struct{})

	slices.SortFunc(expectedIndexes, func(a, b *schema.Index) int {
		return strings.Compare(a.Name, b.Name)
	})
	for _, expected := range expectedIndexes {
		name := expected.Name
		columns, supported := schemaIndexColumns(expected)
		if !supported {
			continue
		}
		uniqueExpected := strings.EqualFold(expected.Class, "UNIQUE")
		legacyName := stmt.Table + "_" + strings.Join(columns, "_")
		matching := make([]gorm.Index, 0, 2)
		for _, index := range indexes {
			if _, dropped := droppedIndexes[index.Name()]; dropped {
				continue
			}
			if !strings.EqualFold(index.Name(), name) && !strings.EqualFold(index.Name(), legacyName) {
				continue
			}
			if _, known := index.Unique(); !known {
				continue
			}
			if sameIndexColumnOrder(index.Columns(), columns) {
				matching = append(matching, index)
			}
		}
		if len(matching) < 2 {
			continue
		}

		// A unique definition is authoritative. If AutoMigrate failed to create
		// it, keep all existing indexes rather than accidentally removing the
		// only index that still exists.
		if uniqueExpected {
			hasUnique := false
			for _, index := range matching {
				unique, known := index.Unique()
				if known && unique {
					hasUnique = true
					break
				}
			}
			if !hasUnique {
				continue
			}
		} else {
			// Do not discard a legacy unique constraint when the current model
			// declares only a non-unique lookup. If a canonical unique index is
			// already present, the legacy copy can still be removed.
			legacyUnique := false
			canonicalUnique := false
			for _, index := range matching {
				unique, known := index.Unique()
				if !known || !unique {
					continue
				}
				if strings.EqualFold(index.Name(), name) {
					canonicalUnique = true
				} else {
					legacyUnique = true
				}
			}
			if legacyUnique && !canonicalUnique {
				continue
			}
		}

		keep := chooseIndexToKeep(matching, name, uniqueExpected)
		for _, index := range matching {
			if index.Name() == keep || index.Name() == "PRIMARY" {
				continue
			}
			if err := migrator.DropIndex(model, index.Name()); err != nil {
				return fmt.Errorf("drop duplicate index %s: %w", index.Name(), err)
			}
			droppedIndexes[index.Name()] = struct{}{}
		}
	}
	return nil
}

func chooseIndexToKeep(indexes []gorm.Index, expectedName string, uniqueExpected bool) string {
	// The primary key already provides the same ordered lookup and may not be
	// dropped as an ordinary index.
	for _, index := range indexes {
		if primary, known := index.PrimaryKey(); known && primary {
			return index.Name()
		}
	}
	if uniqueExpected {
		for _, index := range indexes {
			unique, known := index.Unique()
			if known && unique && index.Name() == expectedName {
				return index.Name()
			}
		}
		for _, index := range indexes {
			if unique, known := index.Unique(); known && unique {
				return index.Name()
			}
		}
	} else {
		// A pre-existing unique index also satisfies a non-unique index's lookup.
		for _, index := range indexes {
			if unique, known := index.Unique(); known && unique {
				return index.Name()
			}
		}
	}
	for _, index := range indexes {
		if index.Name() == expectedName {
			return index.Name()
		}
	}
	names := make([]string, 0, len(indexes))
	for _, index := range indexes {
		names = append(names, index.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func schemaIndexColumns(index *schema.Index) ([]string, bool) {
	if (index.Class != "" && !strings.EqualFold(index.Class, "UNIQUE")) || index.Type != "" || index.Where != "" || index.Option != "" {
		return nil, false
	}
	columns := make([]string, 0, len(index.Fields))
	for _, field := range index.Fields {
		if field.Field == nil || field.Expression != "" || field.Length != 0 || field.Sort != "" || field.Collate != "" {
			return nil, false
		}
		columns = append(columns, field.DBName)
	}
	return columns, len(columns) > 0
}

func sameIndexColumnOrder(actual, expected []string) bool {
	if len(actual) != len(expected) {
		return false
	}
	for i := range actual {
		if !strings.EqualFold(actual[i], expected[i]) {
			return false
		}
	}
	return true
}

// migrateSQLiteStore converges the desktop metadata file without ALTER COLUMN:
// it creates missing tables (with their indexes) and adds columns the model
// gained. SQLite cannot change a column's type or drop one, and a desktop file
// is never migrated from another database, so those cases do not arise here.
func migrateSQLiteStore(ctx context.Context, db *gorm.DB, models []interface{}) error {
	migrator := db.WithContext(ctx).Migrator()
	for _, m := range models {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil {
			return fmt.Errorf("failed to parse model %T: %w", m, err)
		}
		if err := progress.RunStep(ctx, "table "+stmt.Table, func() error {
			if !migrator.HasTable(m) {
				// CreateTable also creates the table's indexes.
				if err := migrator.CreateTable(m); err != nil {
					return fmt.Errorf("failed to create table for %T: %w", m, err)
				}
				return nil
			}
			for _, field := range stmt.Schema.Fields {
				if field.DBName == "" || field.IgnoreMigration {
					continue
				}
				if migrator.HasColumn(m, field.DBName) {
					continue
				}
				if err := addSQLiteColumn(db, stmt, m, field); err != nil {
					return fmt.Errorf("failed to add %T.%s: %w", m, field.DBName, err)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// addSQLiteColumn adds one missing column. SQLite refuses to add a NOT NULL
// column to a table that already holds rows unless the statement carries a
// default, and it cannot add the constraint afterwards. Such a column therefore
// gets its type's zero value as the default, which is what MySQL fills existing
// rows with; a column that declares its own default is added by GORM as usual.
//
// The type has to come from the dialect: field.DataType is GORM's abstract name
// ("string"), and SQLite gives STRING NUMERIC affinity, so a nickname such as
// "00123" would be stored and read back as 123.
func addSQLiteColumn(db *gorm.DB, stmt *gorm.Statement, model interface{}, field *schema.Field) error {
	if !field.NotNull || field.HasDefaultValue {
		return db.Migrator().AddColumn(model, field.DBName)
	}
	ddl := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s DEFAULT %s",
		stmt.Quote(stmt.Table), stmt.Quote(field.DBName),
		db.Migrator().FullDataTypeOf(field).SQL, sqliteZeroValue(field))
	return db.Exec(ddl).Error
}

// sqliteZeroValue renders the SQL literal an existing row takes for a newly
// added NOT NULL column, matching the Go zero value the readers expect.
func sqliteZeroValue(field *schema.Field) string {
	switch field.FieldType.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "0"
	default:
		return "''"
	}
}

// autoMigrateSafely runs AutoMigrate and tolerates supported schema conflicts.
func autoMigrateSafely(ctx context.Context, db *gorm.DB, model interface{}) error {
	//err := db.Debug().AutoMigrate(model) // to print debug info
	err := db.WithContext(ctx).AutoMigrate(model)
	if err == nil {
		return nil
	}

	// Check if error is MySQL duplicate index error (Error 1061)
	errStr := err.Error()
	if strings.Contains(errStr, "Error 1061") && strings.Contains(errStr, "Duplicate key name") {
		common.Warn("Index already exists, skipping", zap.String("error", errStr))
		return nil
	}

	if strings.Contains(errStr, "Error 1060") && strings.Contains(errStr, "Duplicate column name") {
		common.Warn("Column already exists, skipping", zap.String("error", errStr))
		return nil
	}

	if strings.Contains(errStr, "Error 1050") && strings.Contains(errStr, "Table") {
		common.Warn("Table already exists, skipping", zap.String("error", errStr))
		return nil
	}

	if strings.Contains(errStr, "Error 1091") && strings.Contains(errStr, "Can't DROP") {
		common.Warn("Index/column already dropped, skipping", zap.String("error", errStr))
		return nil
	}

	if strings.Contains(errStr, "Error 1138") && strings.Contains(errStr, "Invalid use of NULL") {
		common.Warn("NULL value in existing rows, skipping migration change", zap.String("error", errStr))
		return nil
	}

	// PostgreSQL/Vastbase: the same converging conditions surface as lib/pq
	// errors carrying SQLSTATE 42P07 (relation), 42701 (column) and 42710
	// (constraint/object). Matching the typed SQLSTATE rather than an
	// "already exists" text fragment keeps unrelated failures that merely
	// phrase themselves that way from being read as convergence. Verifying
	// that the named object belongs to the model being migrated is not
	// feasible: a re-created index reports the index name, not its table. A
	// blanket "does not exist" match is deliberately absent: it would also
	// hide a bad type name, which is a schema bug, not convergence.
	if isPostgresDuplicateObjectErr(err) {
		common.Warn("Schema object already exists, skipping", zap.String("error", errStr))
		return nil
	}

	return err
}

// isPostgresDuplicateObjectErr reports whether err is one of the
// PostgreSQL-wire SQLSTATEs that mean "the schema object AutoMigrate tried
// to create already exists": 42P07 (relation), 42701 (column) and 42710
// (constraint/object). The metadata connection speaks lib/pq, and gorm's
// postgres error translator maps only 23505/23503/42703, so these driver
// errors reach this check intact.
func isPostgresDuplicateObjectErr(err error) bool {
	var pqErr *pq.Error
	if !errors.As(err, &pqErr) {
		return false
	}
	switch pqErr.Code {
	case "42P07", "42701", "42710":
		return true
	}
	return false
}

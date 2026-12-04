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
	"ragflow/internal/entity/models"
	"ragflow/internal/utility"
	"regexp"
	"strings"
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
	return namedIndexMigrator{Migrator: migrator, column: d.column}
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
	column *schema.Field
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
		if kind == "integer" {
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

var mysqlStoredColumnTypes = map[string]*regexp.Regexp{
	"integer":  regexp.MustCompile(`(?i)^(?:int|bigint)(?:\([0-9]+\))?$`),
	"login":    regexp.MustCompile(`(?i)^varchar\((?:191|255)\)$`),
	"string":   regexp.MustCompile(`(?i)^(?:varchar\(255\)|longtext)$`),
	"text":     regexp.MustCompile(`(?i)^(?:text|longtext)$`),
	"boolean":  regexp.MustCompile(`(?i)^(?:bool|boolean|tinyint\(1\))$`),
	"category": regexp.MustCompile(`(?i)^varchar\(32\)$`),
	// The Python release stored model references as varchar(128) and webhook
	// states as varchar(16); gorm renders the same widths for these columns.
	"model_ref":    regexp.MustCompile(`(?i)^varchar\(128\)$`),
	"real":         regexp.MustCompile(`(?i)^(?:double|float)$`),
	"short_status": regexp.MustCompile(`(?i)^varchar\(16\)$`),
	"char1":        regexp.MustCompile(`(?i)^varchar\(1\)$`),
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
	// api_4_conversation.duration and the dialog float columns: the Python
	// release created them as double NOT NULL with defaults (0, 0.2, 0.3)
	// while the Go model declares float64 without a default — gorm would
	// MODIFY the column to drop the stored default on every first start.
	// Adopt the stored default; new tables keep the plain double rendering.
	case "api_4_conversation.duration":
		return "real", "0"
	case "dialog.similarity_threshold":
		return "real", "0.2"
	case "dialog.vector_similarity_weight":
		return "real", "0.3"
	// dialog.description: peewee TextField created it as text, the Go model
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
	// document content_hash / size / source_type / status: peewee does not
	// emit DEFAULT into DDL (verified against its Field.ddl), so the columns
	// created by create_tables carry no DB-level default, while the Go model
	// declares defaults on all four — gorm would MODIFY each column on the
	// first Go start to add the default. Adopt the stored default state; new
	// tables keep the declared rendering. source_type reuses the varchar(128)
	// model_ref kind.
	case "document.content_hash":
		return "category", ""
	case "document.size":
		return "integer", ""
	case "document.source_type":
		return "model_ref", ""
	case "document.status":
		return "char1", ""
	// file_commit.comments: peewee TextField created it as text, the Go model
	// declares longtext — a type change MySQL can only apply by copying the
	// whole table. Keep the stored text for existing tables; new tables get
	// longtext.
	case "file_commit.comments":
		return "text", ""
	// knowledgebase.parser_config: the Python release's custom JSONField
	// subclasses LongTextField, so the stored column is longtext while the Go
	// model declares type:json — a type change MySQL can only apply by
	// copying the whole table. Keep the stored longtext for existing tables;
	// new tables get json.
	case "knowledgebase.parser_config":
		return "json", ""
	// knowledgebase.parser_id / permission and the memory varchar columns:
	// peewee does not emit DEFAULT into DDL, so columns it created carry no
	// DB-level default while the Go model declares defaults — gorm would
	// MODIFY each on the first Go start. Where a stored default does exist
	// (columns created by Python's migration scripts), adopting it avoids
	// the same ALTER in reverse. The policies are direction-agnostic: adopt
	// the stored default state whatever it is.
	case "knowledgebase.parser_id":
		return "category", "naive"
	case "knowledgebase.permission", "memory.permissions", "user_canvas.permission":
		return "short_status", "me"
	case "memory.storage_type", "memory.forgetting_policy":
		return "category", "table"
	// user_canvas.tags: the Python release added it through its migration
	// helper, whose apply_default step writes DEFAULT ''; whether a DB-level
	// default survived depends on the creating path. Adopt the stored default
	// state; new tables keep the declared rendering.
	case "user_canvas.tags":
		return "extra", ""
	// user_canvas.description: peewee TextField created it as text, the Go
	// model declares longtext — a type change MySQL can only apply by copying
	// the whole table. Keep the stored text for existing tables; new tables
	// get longtext.
	case "user_canvas.description":
		return "text", ""
	// llm_factories.logo, mcp_server.description and the memory prompt
	// columns: peewee TextField created them as text, the Go model declares
	// longtext — a type change MySQL can only apply by copying the whole
	// table. Keep the stored text for existing tables; new tables get
	// longtext.
	case "llm_factories.logo", "mcp_server.description",
		"memory.description", "memory.system_prompt", "memory.user_prompt":
		return "text", ""
	// pipeline_operation_log.progress_msg, search.description and the
	// sync_logs message columns: same peewee TextField → Go type:longtext
	// signature. Keep the stored text for existing tables; new tables get
	// longtext.
	case "pipeline_operation_log.progress_msg", "search.description",
		"sync_logs.error_msg", "sync_logs.full_exception_trace":
		return "text", ""
	// pipeline_operation_log.task_type: peewee does not emit DEFAULT into
	// DDL, so tables it created carry no DB-level default while the Go model
	// declares default:'' — gorm would MODIFY the column on the first Go
	// start. Adopt the stored default state; new tables keep the declared
	// rendering.
	case "pipeline_operation_log.task_type":
		return "category", ""
	case "chat_channel.status":
		return "integer", "1"
	case "user.login_channel":
		return "login", ""
	case "canvas_template.avatar", "tenant_llm.api_key":
		return "text", ""
	case "user_canvas_version.release", "user_canvas.release":
		return "boolean", "0"
	case "user_canvas.canvas_category":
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
// the same instance; WithoutReturning is the peewee returning_clause=False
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
// database. `tls` is optional: managed MySQL offerings often require TLS
// (issue #22714). The built-in modes are passed through verbatim; `custom`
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

// autoMigrateModels lists every entity AutoMigrate converges, as one source
// for InitDB and the dialect shape tests.
func autoMigrateModels() []interface{} {
	dataModels := []interface{}{
		&entity.User{},
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.File{},
		&entity.File2Document{},
		&entity.TenantLLM{},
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
		&entity.LLMFactories{},
		&entity.LLM{},
		&entity.TenantLangfuse{},
		&entity.SystemSettings{},
		&entity.Connector{},
		&entity.Connector2Kb{},
		&entity.SyncLogs{},
		&entity.MCPServer{},
		&entity.Memory{},
		&entity.MemoryTask{},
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
		&entity.KnowledgeCompileBacklog{},
		&entity.KnowledgeCompileInflight{},
		&entity.WikiDocumentDirty{},
		// Knowledge-compile compilation templates and their groups. The Go
		// KnowledgeCompilerComponent resolves a compilation_template (or group)
		// from these tables at runtime, so the Go side must guarantee they exist.
		&entity.CompilationTemplate{},
		&entity.CompilationTemplateGroup{},
		// mode 8 session -> Codex thread mapping (runtime table; see codexagent).
		&entity.CodexThreadMap{},
	}
	dataModels = append(dataModels, permissionDataModelsEE()...)
	dataModels = append(dataModels, billingDataModelsEE()...)
	dataModels = append(dataModels, chunkVersionDataModelsEE()...)
	dataModels = append(dataModels, fileCommitDataModelsEE()...)
	dataModels = append(dataModels, datasetVersionDataModelsEE()...)
	return dataModels
}

// InitDB initialize database connection
func InitDB(ctx context.Context, migrateDB bool) error {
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

	// Auto migrate all dataModels
	dataModels := autoMigrateModels()

	if globalConfig.DatabaseType() == "sqlite" {
		// A desktop store is created by this binary and only ever upgraded by
		// it, so it needs "create what is missing", not the convergence the
		// other branches perform. AutoMigrate cannot do that on SQLite: it has
		// no ALTER COLUMN, so GORM converges an existing table by rebuilding it,
		// and the rebuild fails as soon as the model and the file disagree.
		common.Info("Migrating the desktop SQLite store...")
		if err = migrateSQLiteStore(ctx, DB, dataModels); err != nil {
			return err
		}
		if err = migrateAgentSessionVersions(ctx, DB); err != nil {
			return fmt.Errorf("failed to migrate agent session versions: %w", err)
		}
	} else if migrateDB {
		// Mirror the Python flow, where tools/scripts/run_migrations.sh runs before
		// the ORM creates and converges the schema: the manual migrations have to see
		// the legacy tables as they are. Running them after AutoMigrate would let
		// AutoMigrate rewrite tenant_model.model_type from text to int before the
		// model_type_merge step can read what the Python migration wrote.
		if err = RunMigrations(ctx, DB); err != nil {
			return fmt.Errorf("failed to run manual migrations: %w", err)
		}
		if err = migrateIngestionLogRunIdentity(ctx, DB); err != nil {
			return err
		}
		if err = migrateUserTenantDuplicates(ctx, DB); err != nil {
			return fmt.Errorf("failed to deduplicate user_tenant memberships: %w", err)
		}

		common.Info("Migrating database schema...")
		for _, m := range dataModels {
			if err = autoMigrateSafely(ctx, DB, m); err != nil {
				return fmt.Errorf("failed to migrate model %T: %w", m, err)
			}
		}

		if err = migrateBillingSchemaEE(ctx, DB); err != nil {
			return fmt.Errorf("failed to migrate billing schema: %w", err)
		}

		// Split the conversation message and reference payloads out of their
		// parent tables. It has to run after AutoMigrate, which unlike
		// RunMigrations creates the child tables this backfill writes to.
		if err = migrateConversationHistory(ctx, DB); err != nil {
			return fmt.Errorf("failed to migrate conversation history: %w", err)
		}
		// Run ingestion conversion after the conversation split. It invokes the
		// dataset cleanup last because both use the same version marker.
		if err = migrateIngestionParserConfigs(ctx, DB); err != nil {
			return fmt.Errorf("failed to migrate ingestion parser configs: %w", err)
		}

		if err = migrateTenantModelMaxTokens(ctx, DB); err != nil {
			return fmt.Errorf("failed to backfill tenant model max_tokens: %w", err)
		}
		if err = migratePermissions(ctx, DB); err != nil {
			return fmt.Errorf("failed to migrate permissions: %w", err)
		}
		if err = migrateTenantDefaultModels(ctx, DB); err != nil {
			return fmt.Errorf("failed to migrate tenant default models: %w", err)
		}
		if err = migrateTenantModelProviderUserUniqueIndex(ctx, DB); err != nil {
			return fmt.Errorf("failed to migrate tenant model provider unique index: %w", err)
		}
		if err = migrateKnowledgeCompileQueues(ctx, DB); err != nil {
			return fmt.Errorf("failed to split knowledge compilation queues: %w", err)
		}

		// Add pipeline_version_id columns and lock existing dataflow bindings to a
		// version. Runs after the lower-target migrations so the marker advances to
		// v1.0.0-rc3.dev6 after every lower-target migration (notably the
		// v1.0.0-rc3.dev5 tenant default-model column drop) has already run.
		if err = MigrateDSLVersionColumns(ctx, DB); err != nil {
			return fmt.Errorf("failed to add DSL version columns: %w", err)
		}
		if err = BackfillDSLVersionBindings(ctx, DB); err != nil {
			return fmt.Errorf("failed to backfill DSL version bindings: %w", err)
		}
		if err = migrateConversationReferences(ctx, DB); err != nil {
			return fmt.Errorf("failed to move references into messages: %w", err)
		}
		if err = migrateResourceUserIDs(ctx, DB); err != nil {
			return fmt.Errorf("failed to backfill resource user IDs: %w", err)
		}
		// Normalize the Python / early-Go ingestion shapes that the earlier
		// parser-config step deliberately left in component nodes and custom canvas DSLs.
		if err = migrateIngestionLegacyConfigs(ctx, DB); err != nil {
			return fmt.Errorf("failed to normalize legacy ingestion configs: %w", err)
		}
		if err = migrateAgentSessionVersions(ctx, DB); err != nil {
			return fmt.Errorf("failed to migrate agent session versions: %w", err)
		}
		common.Info("Database schema migrated successfully")
	} else {
		for _, column := range []string{"backlog_doc_ids", "inflight_doc_ids"} {
			if DB.WithContext(ctx).Migrator().HasColumn(&entity.KnowledgeCompileDataset{}, column) {
				return fmt.Errorf("knowledge compilation queues need migration: stop queue producers and ingestors, then run ragflow_server --migrate")
			}
		}
		if err = migrateIngestionLogRunIdentity(ctx, DB); err != nil {
			return err
		}
		// The version columns are written by every versioned change - a chunk
		// edit, an upload, a dataset configuration change, a content restore - and
		// only the full --migrate path creates them. Fail here, while the operator
		// is watching the start, instead of at the first write with an
		// unknown-column error.
		if err = requireDatasetVersionColumnEE(ctx, DB); err != nil {
			return err
		}
		version, err := GetDatabaseMigrationVersion(ctx, DB)
		if err != nil {
			return fmt.Errorf("read agent session migration version: %w", err)
		}
		if !shouldSkipMigration(version, agentSessionVersionTargetVersion) {
			return fmt.Errorf("agent sessions need migration: run ragflow_server --migrate")
		}
		// Ensure the Go-exclusive runtime tables exist. The manual migrations are
		// performed by the standalone --migrate action, so a server-mode process
		// only converges the tables it needs itself.
		if err = autoMigrateRuntimeModels(ctx, DB); err != nil {
			return fmt.Errorf("failed to auto-migrate runtime models: %w", err)
		}
	}
	if err = ensureLastLoginTenantColumn(ctx, DB); err != nil {
		return fmt.Errorf("failed to ensure user.last_login_tenant: %w", err)
	}
	if err = SeedSystemSettings(ctx, DB); err != nil {
		return fmt.Errorf("failed to seed system settings: %w", err)
	}
	// Conversation lists filter by dialog and usually order by update time.
	for _, table := range []string{"conversation", "api_4_conversation"} {
		indexName := "idx_" + table + "_dialog_updated"
		if !DB.WithContext(ctx).Migrator().HasIndex(table, indexName) {
			if err = DB.WithContext(ctx).Exec("CREATE INDEX " + indexName + " ON " + table + " (dialog_id, update_time, id)").Error; err != nil {
				common.Warn("Failed to create conversation list index", zap.String("table", table), zap.Error(err))
			}
		}
	}
	// ingestion_task.pipeline_log_id cannot be added by AutoMigrate (see the
	// helper for why), and every ingestion_task query selects all columns, so a
	// missing column fails the whole API with Error 1054. Ensure it on both
	// startup paths rather than trusting AutoMigrate.
	if err = migrateIngestionTaskPipelineLogID(ctx, DB); err != nil {
		return err
	}
	// Seed built-in agent templates so the Go backend can serve the
	// "create agent from template" catalogue without relying on Python-side
	// initialization.
	if err = SeedCanvasTemplates(ctx, DB); err != nil {
		common.Warn("Failed to seed canvas templates", zap.Error(err))
	}
	common.Info("Database connected and migrated successfully")

	err = models.InitProviderManager(filepath.Join(utility.ConfDir(), "models"))
	if err != nil {
		common.Fatal("Failed to load model providers", zap.Error(err))
	}

	common.Info("Model providers loaded successfully")

	return nil
}

func ensureLastLoginTenantColumn(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&entity.User{}) || migrator.HasColumn(&entity.User{}, "LastLoginTenant") {
		return nil
	}
	return migrator.AddColumn(&entity.User{}, "LastLoginTenant")
}

// GetDB get database instance
func GetDB() *gorm.DB {
	return DB
}

// autoMigrateSafely runs AutoMigrate and ignores duplicate index errors
// This handles cases where indexes already exist (e.g., created by Python backend)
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
		if !migrator.HasTable(m) {
			// CreateTable issues the table's indexes as well, so there is no
			// separate index pass here.
			if err := migrator.CreateTable(m); err != nil {
				return fmt.Errorf("failed to create table for %T: %w", m, err)
			}
			continue
		}
		for _, field := range stmt.Schema.Fields {
			if field.DBName == "" || field.IgnoreMigration {
				continue
			}
			if migrator.HasColumn(m, field.DBName) {
				continue
			}
			if err := migrator.AddColumn(m, field.DBName); err != nil {
				return fmt.Errorf("failed to add %T.%s: %w", m, field.DBName, err)
			}
		}
	}
	return nil
}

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

// autoMigrateRuntimeModels ensures the Go-exclusive runtime tables exist. The
// manual migrations run as the standalone --migrate action, so a server-mode
// process never runs them itself.
func autoMigrateRuntimeModels(ctx context.Context, db *gorm.DB) error {
	goRuntimeModels := []interface{}{
		&entity.IngestionTask{},
		&entity.IngestionTaskLog{},
		&entity.MemoryTask{},
		&entity.KnowledgeCompileBacklog{},
		&entity.KnowledgeCompileInflight{},
		&entity.ConversationMessage{},
		&entity.API4ConversationMessage{},
		// mode 8 session -> Codex thread mapping (runtime table; see codexagent).
		&entity.CodexThreadMap{},
	}
	// Edition-specific runtime tables: the chunk edit history and the dataset
	// history are written on every chunk and dataset mutation, but the
	// data-model migrations only run as the standalone --migrate action.
	// Without them a server started against a database that never ran the new
	// --migrate would lose that history silently (the writes are best-effort
	// and only log).
	goRuntimeModels = append(goRuntimeModels, chunkVersionRuntimeModelsEE()...)
	goRuntimeModels = append(goRuntimeModels, datasetVersionRuntimeModelsEE()...)
	goRuntimeModels = append(goRuntimeModels, permissionRuntimeModelsEE()...)
	for _, m := range goRuntimeModels {
		if err := autoMigrateSafely(ctx, db, m); err != nil {
			tableName := fmt.Sprintf("%T", m)
			if named, ok := m.(interface{ TableName() string }); ok {
				tableName = named.TableName()
			}
			return fmt.Errorf("failed to auto-migrate runtime table %s: %w", tableName, err)
		}
	}
	return nil
}

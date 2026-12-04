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

package legacy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/url"
	"os"
	"ragflow/internal/common"
	"ragflow/internal/migration/legacy/snapshot"
	"regexp"
	"strings"

	"ragflow/internal/server/config"

	mysqldriver "github.com/go-sql-driver/mysql"
	"go.uber.org/zap"

	// The vastbase metadata connection speaks lib/pq (DriverName "postgres"),
	// matching the document engine's client; the import registers the
	// database/sql driver regardless of which engines the binary links in,
	// and autoMigrateSafely classifies its error type.
	"github.com/lib/pq"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
)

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

func (d migrationAwareDialector) MySQLConfig() *mysql.Config { return d.Config }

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
}

func mysqlColumnPolicy(table, column string) (kind, defaultValue string) {
	switch table + "." + column {
	case "tenant.credit":
		return "integer", "512"
	case "file_commit.file_count", "knowledgebase.chunk_num", "api_4_conversation.tokens",
		"api_4_conversation.round", "api_4_conversation.thumb_up":
		return "integer", "0"
	case "chat_channel.status":
		return "integer", "1"
	case "user.login_channel":
		return "login", ""
	case "canvas_template.avatar", "tenant_llm.api_key":
		return "text", ""
	case "user_canvas_version.release":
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

// NewVastbaseDialector builds the metadata-database dialector. lib/pq is the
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
func NewVastbaseDialector(cfg config.VastbaseMetaConfig) gorm.Dialector {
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

// autoMigrateModels lists the models at the historical schema cutoff.
func autoMigrateModels() []interface{} {
	dataModels := []interface{}{
		&snapshot.User{},
		&snapshot.Tenant{},
		&snapshot.UserTenant{},
		&snapshot.File{},
		&snapshot.File2Document{},
		&snapshot.TenantLLM{},
		&snapshot.Chat{},
		&snapshot.ChatChannel{},
		&snapshot.ChatSession{},
		&snapshot.ConversationMessage{},
		&snapshot.Task{},
		&snapshot.APIToken{},
		&snapshot.API4Conversation{},
		&snapshot.API4ConversationMessage{},
		&snapshot.Knowledgebase{},
		&snapshot.InvitationCode{},
		&snapshot.Document{},
		&snapshot.UserCanvas{},
		&snapshot.AgentWebhookCredential{},
		&snapshot.CanvasTemplate{},
		&snapshot.UserCanvasVersion{},
		&snapshot.LLMFactories{},
		&snapshot.LLM{},
		&snapshot.TenantLangfuse{},
		&snapshot.SystemSettings{},
		&snapshot.Connector{},
		&snapshot.Connector2Kb{},
		&snapshot.SyncLogs{},
		&snapshot.MCPServer{},
		&snapshot.Memory{},
		&snapshot.MemoryTask{},
		&snapshot.Search{},
		&snapshot.PipelineOperationLog{},
		&snapshot.TimeRecord{},
		&snapshot.License{},
		&snapshot.SkillSpace{},
		&snapshot.SkillSearchConfig{},
		&snapshot.TenantModelInstance{},
		&snapshot.TenantModel{},
		&snapshot.TenantModelProvider{},
		&snapshot.IngestionTask{},
		&snapshot.IngestionTaskLog{},
		&snapshot.KnowledgeCompileDataset{},
		&snapshot.KnowledgeCompileBacklog{},
		&snapshot.KnowledgeCompileInflight{},
		&snapshot.WikiDocumentDirty{},
		// Knowledge-compile compilation templates and their groups. The Go
		// KnowledgeCompilerComponent resolves a compilation_template (or group)
		// from these tables at runtime, so the Go side must guarantee they exist.
		&snapshot.CompilationTemplate{},
		&snapshot.CompilationTemplateGroup{},
		// mode 8 session -> Codex thread mapping (runtime table; see codexagent).
		&snapshot.CodexThreadMap{},
	}
	dataModels = append(dataModels, permissionDataModelsEE()...)
	dataModels = append(dataModels, billingDataModelsEE()...)
	dataModels = append(dataModels, chunkVersionDataModelsEE()...)
	dataModels = append(dataModels, fileCommitDataModelsEE()...)
	dataModels = append(dataModels, datasetVersionDataModelsEE()...)
	return dataModels
}

func ensureLastLoginTenantColumn(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&snapshot.User{}) || migrator.HasColumn(&snapshot.User{}, "LastLoginTenant") {
		return nil
	}
	return migrator.AddColumn(&snapshot.User{}, "LastLoginTenant")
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

// NewMySQLDialector opens the legacy-aware MySQL dialect for the metadata store.
func NewMySQLDialector(cfg config.MySQLConfig) (gorm.Dialector, error) {
	dsn, err := buildMySQLMetaDSN(cfg)
	if err != nil {
		return nil, err
	}
	return newMigrationAwareDialector(dsn), nil
}

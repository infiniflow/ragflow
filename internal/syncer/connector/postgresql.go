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

package connector

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"ragflow/internal/utility/sqllex"
)

const (
	defaultPostgresBatchSize      = 32
	defaultPostgresConnectTimeout = 30
)

// PostgreSQLConnector imports PostgreSQL rows as documents.
//
// A custom SQL query runs verbatim; otherwise every table in the public schema
// is loaded. Rows become documents whose content is built from the configured
// content columns (or every column), the id column (or an MD5 of the content)
// forms the stable document id, and the timestamp column drives incremental
// sync and the document update time.
type PostgreSQLConnector struct {
	host            string
	port            int
	database        string
	query           string
	contentColumns  []string
	metadataColumns []string
	idColumn        string
	timestampColumn string
	fileExtension   string
	batchSize       int
	username        string
	password        string
	sslmode         string
	connectTimeout  int

	openDB func(dsn string) (*sql.DB, error)
}

// NewPostgreSQLConnector creates a PostgreSQL connector from connector config.
func NewPostgreSQLConnector(config map[string]any) (*PostgreSQLConnector, error) {
	credentials, _ := config["credentials"].(map[string]any)
	connector := &PostgreSQLConnector{
		host:            strings.TrimSpace(stringConfig(config["host"])),
		port:            configInt(config["port"], 5432),
		database:        strings.TrimSpace(stringConfig(config["database"])),
		idColumn:        strings.TrimSpace(stringConfig(config["id_column"])),
		timestampColumn: strings.TrimSpace(stringConfig(config["timestamp_column"])),
		fileExtension:   fileExtensionFromConfig(config["file_extension"]),
		batchSize:       configInt(config["batch_size"], defaultPostgresBatchSize),
		username:        strings.TrimSpace(stringConfig(credentials["username"])),
		password:        stringConfig(credentials["password"]),
		sslmode:         strings.TrimSpace(stringConfig(config["sslmode"])),
		connectTimeout:  configInt(config["connect_timeout"], defaultPostgresConnectTimeout),
	}
	// Production dials through the SSRF-guarded, DNS-pinned openDB. Tests
	// replace it with an injected openDB that avoids the real network.
	connector.openDB = func(dsn string) (*sql.DB, error) {
		return connector.openPinned(dsn)
	}
	if connector.sslmode == "" {
		connector.sslmode = "prefer"
	}
	connector.query = connector.sanitizeQuery(stringConfig(config["query"]))
	connector.contentColumns = connector.splitColumns(config["content_columns"])
	connector.metadataColumns = connector.splitColumns(config["metadata_columns"])
	return connector, nil
}

// Validate validates PostgreSQL connector settings and credentials.
func (c *PostgreSQLConnector) Validate(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("postgresql connector is nil")
	}
	if c.username == "" {
		return fmt.Errorf("RDBMS (postgresql): missing username")
	}
	if c.host == "" {
		return fmt.Errorf("Database host is required")
	}
	if c.database == "" {
		return fmt.Errorf("Database name is required")
	}
	if c.batchSize <= 0 {
		return fmt.Errorf("batch_size must be a positive integer")
	}
	db, err := c.open()
	if err != nil {
		return fmt.Errorf("Failed to connect to PostgreSQL: %w", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("Failed to connect to PostgreSQL: %w", err)
	}
	return nil
}

// ValidateConnectorSetting validates PostgreSQL settings from an unsaved config.
func (c *PostgreSQLConnector) ValidateConnectorSetting(ctx context.Context, request map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, connectorSettingValidationTimeout)
	defer cancel()
	return c.Validate(ctx)
}

// OpenSync opens one PostgreSQL sync session.
func (c *PostgreSQLConnector) OpenSync(ctx context.Context, request SyncRequest) (SyncSession, error) {
	return openRDBMSSync(ctx, "PostgreSQL", c.rowConfig(), c.openQueries, c.buildSyncQueries, c.syncOrderColumn, c.batchSize, isPostgresUnknownColumn, request)
}

// OpenPrune opens one complete PostgreSQL prune snapshot session.
func (c *PostgreSQLConnector) OpenPrune(ctx context.Context, request PruneRequest) (PruneSession, error) {
	return openRDBMSPrune(ctx, "PostgreSQL", c.rowConfig(), c.openQueries, c.buildSlimQuery, c.batchSize)
}

// open builds a PostgreSQL connection from the connector settings. The DSN
// carries connector-controlled sslmode (defaulting to prefer) and a finite
// connect_timeout so an unreachable host cannot hang a sync worker.
func (c *PostgreSQLConnector) open() (*sql.DB, error) {
	dsn := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.username, c.password),
		Host:   fmt.Sprintf("%s:%d", c.host, c.port),
		Path:   "/" + url.PathEscape(c.database),
	}
	query := dsn.Query()
	query.Set("sslmode", c.sslmode)
	query.Set("connect_timeout", strconv.Itoa(c.connectTimeout))
	dsn.RawQuery = query.Encode()
	return c.openDB(dsn.String())
}

// openPinned is the production openDB: it validates the configured host with
// the shared host-type SSRF guard and installs a pgx DialFunc pinned to the
// validated IP, closing the DNS-rebinding window between validation and the
// TCP connect. The DSN keeps the original hostname so TLS ServerName /
// host-based authentication are unchanged; only the underlying TCP dial is
// rewritten.
func (c *PostgreSQLConnector) openPinned(dsn string) (*sql.DB, error) {
	pinIP, err := assertConnectorHostSafe(c.host)
	if err != nil {
		return nil, err
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(c.connectTimeout) * time.Second
	port := strconv.Itoa(int(config.Port))
	config.DialFunc = postgresPinnedDial(pinIP, port, timeout)
	return stdlib.OpenDB(*config), nil
}

func (c *PostgreSQLConnector) rowConfig() rdbmsRowConfig {
	return newRDBMSRowConfig("postgresql", c.database, c.idColumn, c.timestampColumn, c.contentColumns, c.metadataColumns, c.fileExtension)
}

// postgresPinnedDial returns a pgx DialFunc that connects every dial to
// pinIP:port, ignoring the host parsed from the DSN.
func postgresPinnedDial(pinIP net.IP, port string, timeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, net.JoinHostPort(pinIP.String(), port))
	}
}

func (c *PostgreSQLConnector) openQueries(ctx context.Context, wrapped bool) (rdbmsSessionDB, []rdbmsQuery, error) {
	return openRDBMSQueries(ctx, c.open, c.tableQueries, c.query, sqllex.PostgreSQL, wrapped)
}

// tableQueries returns a SELECT per table. Table names
// are sorted so the sync stream order is stable across runs and a resume
// cursor can reliably skip already-processed tables.
func (c *PostgreSQLConnector) tableQueries(ctx context.Context, db *sql.DB) ([]rdbmsQuery, error) {
	rows, err := db.QueryContext(ctx, "SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(tables)
	queries := make([]rdbmsQuery, 0, len(tables))
	for _, table := range tables {
		queries = append(queries, rdbmsQuery{name: table, sql: fmt.Sprintf("SELECT * FROM \"public\".%s", quotePostgresIdentifier(table))})
	}
	return queries, nil
}

// quotePostgresIdentifier double-quotes an identifier for PostgreSQL, escaping
// any embedded double quotes, so catalog-discovered names with mixed case or
// special characters survive the unquoted lowercase folding.
func quotePostgresIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// buildSyncQueries applies the incremental window and a stable ordering when
// one is available, so a checkpoint can resume the stream from an anchor.
// Each query carries an unordered fallback used when a custom SQL query does
// not expose the configured ordering column.
func (c *PostgreSQLConnector) buildSyncQueries(bases []rdbmsQuery, request SyncRequest, mode rdbmsSyncMode) []rdbmsSyncQuery {
	queries := make([]rdbmsSyncQuery, 0, len(bases))
	switch mode {
	case rdbmsTimeWindow:
		start := request.WindowStart
		end := &request.WindowEnd
		for _, base := range bases {
			queries = append(queries, rdbmsSyncQuery{
				name:     base.name,
				sql:      c.buildTimeFilteredOrderedQuery(base.sql, start, end),
				ordered:  true,
				fallback: c.buildTimeFilteredQuery(base.sql, start, end),
			})
		}
	case rdbmsOrderByID:
		for _, base := range bases {
			queries = append(queries, rdbmsSyncQuery{
				name:     base.name,
				sql:      c.buildOrderedQuery(base.sql, c.idColumn),
				ordered:  true,
				fallback: wrapRDBMSQuery(base.sql, "*"),
			})
		}
	default:
		for _, base := range bases {
			queries = append(queries, rdbmsSyncQuery{name: base.name, sql: base.sql})
		}
	}
	return queries
}

// syncOrderColumn returns the ordering key that makes this sync window
// deterministic, or "" when the connector cannot checkpoint/resume the
// stream (no stable ordering key). Incremental windows order by timestamp
// plus id so rows sharing a timestamp still resume deterministically.
func (c *PostgreSQLConnector) syncOrderColumn(request SyncRequest) string {
	switch {
	case !request.FromBeginning && c.timestampColumn != "" && c.idColumn != "":
		return c.timestampColumn + "," + c.idColumn
	case request.FromBeginning && c.idColumn != "":
		return c.idColumn
	}
	return ""
}

// buildOrderedQuery wraps the base query and orders it by a stable column so
// connector sync can resume from a checkpoint.
func (c *PostgreSQLConnector) buildOrderedQuery(base, orderColumn string) string {
	return wrapRDBMSQuery(base, "*") + " ORDER BY ragflow_src." + orderColumn + " ASC"
}

// buildTimeFilteredQuery wraps the base query and appends timestamp bounds.
func (c *PostgreSQLConnector) buildTimeFilteredQuery(base string, start, end *time.Time) string {
	conditions := []string{}
	if start != nil {
		conditions = append(conditions, fmt.Sprintf("ragflow_src.%s >= %s", c.timestampColumn, c.formatDatetime(*start)))
	}
	if end != nil {
		conditions = append(conditions, fmt.Sprintf("ragflow_src.%s <= %s", c.timestampColumn, c.formatDatetime(*end)))
	}
	query := wrapRDBMSQuery(base, "*")
	if len(conditions) > 0 {
		query = query + " WHERE " + strings.Join(conditions, " AND ")
	}
	return query
}

// buildTimeFilteredOrderedQuery is the incremental query plus a deterministic
// ORDER BY on the timestamp and id columns, which resume relies on. Without a
// configured id column the order is timestamp-only and the stream is not
// checkpointed.
func (c *PostgreSQLConnector) buildTimeFilteredOrderedQuery(base string, start, end *time.Time) string {
	query := c.buildTimeFilteredQuery(base, start, end) + " ORDER BY ragflow_src." + c.timestampColumn + " ASC"
	if c.idColumn != "" {
		query += ", ragflow_src." + c.idColumn + " ASC"
	}
	return query
}

// buildSlimQuery selects only the columns needed to identify documents.
func (c *PostgreSQLConnector) buildSlimQuery(base string) string {
	columns := []string{}
	if c.idColumn != "" {
		columns = []string{c.idColumn}
	} else {
		columns = c.contentColumns
	}
	if len(columns) == 0 {
		return wrapRDBMSQuery(base, "*")
	}
	selects := make([]string, 0, len(columns))
	for _, column := range columns {
		selects = append(selects, fmt.Sprintf("ragflow_src.%s", column))
	}
	return wrapRDBMSQuery(base, strings.Join(selects, ", "))
}

// formatDatetime renders a UTC time as an ISO-8601 PostgreSQL literal.
func (c *PostgreSQLConnector) formatDatetime(value time.Time) string {
	return "'" + value.UTC().Format(time.RFC3339Nano) + "'"
}

// rowToSourceDocument converts a database row into the syncer model.
func (c *PostgreSQLConnector) rowToSourceDocument(row map[string]any, orderedColumns []string) (SourceDocument, bool) {
	return c.rowConfig().rowToSourceDocument("", row, orderedColumns)
}

// sanitizeQuery tolerates queries pasted from a markdown code fence.
func (c *PostgreSQLConnector) sanitizeQuery(raw string) string {
	fenceLanguages := map[string]bool{"sql": true, "tsql": true, "t-sql": true, "mssql": true, "mysql": true, "postgresql": true, "psql": true}
	query := strings.TrimSpace(raw)
	if query == "" {
		return ""
	}
	if strings.HasPrefix(query, "```") {
		query = query[3:]
		if strings.HasSuffix(query, "```") {
			query = query[:len(query)-3]
		}
		query = strings.TrimSpace(query)
	}
	if head, tail, found := strings.Cut(query, "\n"); found {
		if fenceLanguages[strings.ToLower(strings.TrimSpace(head))] {
			query = strings.TrimSpace(tail)
		}
	}
	return query
}

// splitColumns parses a comma-separated string or list column config.
func (c *PostgreSQLConnector) splitColumns(value any) []string {
	switch typed := value.(type) {
	case string:
		parts := strings.Split(typed, ",")
		columns := make([]string, 0, len(parts))
		for _, part := range parts {
			if column := strings.TrimSpace(part); column != "" {
				columns = append(columns, column)
			}
		}
		return columns
	case []any:
		columns := make([]string, 0, len(typed))
		for _, item := range typed {
			if column := strings.TrimSpace(stringConfig(item)); column != "" {
				columns = append(columns, column)
			}
		}
		return columns
	}
	return nil
}

// isPostgresUnknownColumn reports whether err is PostgreSQL SQLSTATE 42703
// (undefined column), used to detect custom queries that do not expose the
// configured ordering column.
func isPostgresUnknownColumn(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42703"
}

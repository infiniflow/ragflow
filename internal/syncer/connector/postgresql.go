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
	"crypto/md5"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"ragflow/internal/common"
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
	mode := request.rdbmsMode(c.idColumn, c.timestampColumn)
	db, bases, err := c.openQueries(ctx, mode != rdbmsVerbatim)
	if err != nil {
		return nil, err
	}
	queries := c.buildSyncQueries(bases, request, mode)
	orderColumn := c.syncOrderColumn(request)
	session := &postgresSyncSession{
		connector:         c,
		db:                db,
		batchSize:         c.batchSize,
		orderColumn:       orderColumn,
		checkpointEnabled: orderColumn != "",
		lastDocQuery:      -1,
	}
	for _, q := range queries {
		session.queries = append(session.queries, q.sql)
		session.queryNames = append(session.queryNames, q.name)
		session.orderedFlags = append(session.orderedFlags, q.ordered)
		session.fallbackQueries = append(session.fallbackQueries, q.fallback)
	}
	if err := session.applyResume(request.Resume); err != nil {
		db.Close()
		return nil, err
	}
	return session, nil
}

// OpenPrune opens one complete PostgreSQL prune snapshot session.
func (c *PostgreSQLConnector) OpenPrune(ctx context.Context, request PruneRequest) (PruneSession, error) {
	db, bases, err := c.openQueries(ctx, true)
	if err != nil {
		return nil, err
	}
	queries := make([]rdbmsQuery, 0, len(bases))
	for _, base := range bases {
		queries = append(queries, rdbmsQuery{name: base.name, sql: c.buildSlimQuery(base.sql)})
	}
	return &postgresPruneSession{connector: c, db: db, queries: queries, batchSize: c.batchSize}, nil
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

// scanRow scans the current row into an ordered column map.
func (c *PostgreSQLConnector) scanRow(rows *sql.Rows) (map[string]any, []string, error) {
	columns, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for i := range values {
		pointers[i] = &values[i]
	}
	if err := rows.Scan(pointers...); err != nil {
		return nil, nil, err
	}
	row := make(map[string]any, len(columns))
	for i, column := range columns {
		row[column] = c.normalizeValue(values[i])
	}
	return row, columns, nil
}

// normalizeValue converts driver-specific values into plain strings so
// content and metadata rendering stay dialect-agnostic. Byte slices (jsonb)
// and driver value types (numeric) become their text form; time.Time passes
// through untouched.
func (c *PostgreSQLConnector) normalizeValue(value any) any {
	if bytes, ok := value.([]byte); ok {
		return string(bytes)
	}
	if _, ok := value.(time.Time); ok {
		return value
	}
	if valuer, ok := value.(driver.Valuer); ok {
		if converted, err := valuer.Value(); err == nil {
			return c.normalizeValue(converted)
		}
	}
	return value
}

// contentColumnsForRow resolves the content columns for a row, excluding the
// structural id and timestamp columns when no content columns are configured.
func (c *PostgreSQLConnector) contentColumnsForRow(row map[string]any, orderedColumns []string) []string {
	if len(c.contentColumns) > 0 {
		return c.contentColumns
	}
	excluded := map[string]bool{}
	if c.idColumn != "" {
		excluded[c.idColumn] = true
	}
	if c.timestampColumn != "" {
		excluded[c.timestampColumn] = true
	}
	columns := make([]string, 0, len(orderedColumns))
	for _, column := range orderedColumns {
		if _, ok := row[column]; ok && !excluded[column] {
			columns = append(columns, column)
		}
	}
	return columns
}

// buildContent renders the document content from the resolved content columns.
func (c *PostgreSQLConnector) buildContent(row map[string]any, columns []string) string {
	parts := []string{}
	for _, column := range columns {
		value, ok := row[column]
		if !ok || value == nil {
			continue
		}
		parts = append(parts, fmt.Sprintf("【%s】:\n%s", column, c.renderValue(value)))
	}
	return strings.Join(parts, "\n\n")
}

// documentIDPrefix returns the namespace prefix for a document ID.
// Automatic table scans include the URL-escaped table name under a separate
// "postgresql-table:" prefix so rows from different tables cannot collide and
// table-qualified IDs stay unambiguous from custom-query IDs.
func (c *PostgreSQLConnector) documentIDPrefix(table string) string {
	if table != "" {
		return fmt.Sprintf("postgresql-table:%s:%s:", c.database, url.QueryEscape(table))
	}
	return fmt.Sprintf("postgresql:%s:", c.database)
}

// buildDocumentID derives the stable document id in the format
// "postgresql-table:<database>:<escaped table>:<id value>" for automatic table
// scans or "postgresql:<database>:<id value>" for custom SQL queries, falling
// back to an MD5 hash of the content.
func (c *PostgreSQLConnector) buildDocumentID(table string, row map[string]any, orderedColumns []string) string {
	prefix := c.documentIDPrefix(table)
	if c.idColumn != "" {
		if value, ok := row[c.idColumn]; ok && value != nil {
			return prefix + fmt.Sprint(value)
		}
	}
	content := c.buildContent(row, c.contentColumnsForRow(row, orderedColumns))
	sum := md5.Sum([]byte(content))
	return prefix + hex.EncodeToString(sum[:])
}

// rowToSourceDocument converts a database row into the syncer model.
func (c *PostgreSQLConnector) rowToSourceDocument(row map[string]any, orderedColumns []string) (SourceDocument, bool) {
	return c.rowToSourceDocumentForTable("", row, orderedColumns)
}

// rowToSourceDocumentForTable converts a database row into the syncer model,
// scoping automatic table-scan document IDs by table when table is non-empty.
func (c *PostgreSQLConnector) rowToSourceDocumentForTable(table string, row map[string]any, orderedColumns []string) (SourceDocument, bool) {
	contentColumns := c.contentColumnsForRow(row, orderedColumns)
	content := c.buildContent(row, contentColumns)

	metadata := map[string]any{}
	for _, column := range c.metadataColumns {
		value, ok := row[column]
		if !ok || value == nil {
			continue
		}
		metadata[column] = c.formatMetadataValue(value)
	}

	updatedAt := time.Now().UTC()
	if c.timestampColumn != "" {
		if ts, ok := row[c.timestampColumn].(time.Time); ok {
			updatedAt = ts.UTC()
		}
	}

	semanticID := "database_record"
	if len(contentColumns) > 0 {
		if value, ok := row[contentColumns[0]]; ok && value != nil {
			semanticID = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(fmt.Sprint(value), "\n", " "), "\r", " "))
			if semanticID == "" {
				semanticID = "database_record"
			} else {
				// Cap by runes: a byte cut can split a multi-byte character
				// and leave an invalid UTF-8 document name.
				semanticID = common.TruncateRunes(semanticID, 100)
			}
		}
	}

	sourceID := c.buildDocumentID(table, row, orderedColumns)
	blob := []byte(content)
	return SourceDocument{
		SourceID:           sourceID,
		SemanticIdentifier: semanticID,
		Extension:          c.fileExtension,
		Blob:               blob,
		UpdatedAt:          updatedAt,
		SizeBytes:          int64(len(blob)),
		Metadata:           metadata,
		Fingerprint: stableFingerprint(map[string]any{
			"id":       sourceID,
			"content":  content,
			"metadata": metadata,
		}),
	}, true
}

// renderValue formats a row value for document content.
func (c *PostgreSQLConnector) renderValue(value any) string {
	if typed, ok := value.(time.Time); ok {
		return typed.Format("2006-01-02 15:04:05")
	}
	return fmt.Sprint(value)
}

// formatMetadataValue formats a row value for metadata as RFC3339 for
// timestamps and string rendering otherwise.
func (c *PostgreSQLConnector) formatMetadataValue(value any) string {
	if typed, ok := value.(time.Time); ok {
		return typed.Format(time.RFC3339)
	}
	return fmt.Sprint(value)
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

type postgresSyncSession struct {
	connector  *PostgreSQLConnector
	db         rdbmsSessionDB
	queries    []string
	queryNames []string
	// orderedFlags[i] reports whether queries[i] carries a stable ORDER BY.
	orderedFlags []bool
	// fallbackQueries[i] is the unordered variant of queries[i], used when a
	// custom SQL query does not expose the configured ordering column.
	fallbackQueries []string
	queryIndex      int
	// lastDocQuery is the index of the query that produced the most recently
	// appended document, used to checkpoint against the right query name even
	// when later queries in the batch contributed no documents.
	lastDocQuery int
	rows         *sql.Rows
	batchSize    int

	orderColumn       string
	checkpointEnabled bool
	orderable         bool
	resume            *rdbmsResumeCursor
	resumePending     bool
}

// NextBatch returns the next PostgreSQL document batch.
func (s *postgresSyncSession) NextBatch(ctx context.Context) (SyncBatch, error) {
	documents := make([]SourceDocument, 0, s.batchSize)
	for len(documents) < s.batchSize {
		if s.rows == nil {
			if s.queryIndex >= len(s.queries) {
				if len(documents) == 0 {
					return s.endOfStream()
				}
				break
			}
			if err := s.openNextQuery(ctx); err != nil {
				return SyncBatch{}, err
			}
		}
		if !s.rows.Next() {
			if err := s.rows.Err(); err != nil {
				s.closeRows()
				return SyncBatch{}, err
			}
			s.closeRows()
			continue
		}
		row, columns, err := s.connector.scanRow(s.rows)
		if err != nil {
			// Skip rows that fail to scan/convert rather than aborting the batch.
			continue
		}
		currentQueryIdx := s.queryIndex - 1
		tableName := ""
		if currentQueryIdx >= 0 && currentQueryIdx < len(s.queryNames) {
			tableName = s.queryNames[currentQueryIdx]
		}
		if doc, ok := s.connector.rowToSourceDocumentForTable(tableName, row, columns); ok {
			if !s.includeResumed(doc) {
				continue
			}
			documents = append(documents, doc)
			s.lastDocQuery = currentQueryIdx
		}
	}
	if len(documents) == 0 {
		return s.endOfStream()
	}
	return SyncBatch{Documents: documents, Checkpoint: s.batchCheckpoint(documents[len(documents)-1])}, nil
}

// Close closes the PostgreSQL sync session.
func (s *postgresSyncSession) Close() error {
	s.closeRows()
	return s.db.Close()
}

// openNextQuery runs the next base query. When a custom SQL query does not
// expose the configured ordering column (PostgreSQL SQLSTATE 42703), it falls
// back to the unordered query and stops checkpointing so the remaining stream
// is never resumed against a non-deterministic order. A pending resume never
// falls back: the ordering that produced the anchor is gone, so the window
// restarts.
func (s *postgresSyncSession) openNextQuery(ctx context.Context) error {
	idx := s.queryIndex
	s.queryIndex++
	rows, err := s.db.QueryContext(ctx, s.queries[idx])
	if err != nil {
		if s.orderedFlags[idx] && isPostgresUnknownColumn(err) {
			if s.resumePending {
				return fmt.Errorf("PostgreSQL sync resume query lost its ordering column: %w", ErrSyncResumeInvalid)
			}
			s.checkpointEnabled = false
			rows, err = s.db.QueryContext(ctx, s.fallbackQueries[idx])
			if err != nil {
				return fmt.Errorf("PostgreSQL query failed: %w", err)
			}
			s.orderable = false
			s.rows = rows
			return nil
		}
		return fmt.Errorf("PostgreSQL query failed: %w", err)
	}
	s.orderable = s.orderedFlags[idx]
	s.rows = rows
	return nil
}

// closeRows releases the current result set.
func (s *postgresSyncSession) closeRows() {
	if s.rows != nil {
		s.rows.Close()
		s.rows = nil
	}
}

// applyResume positions the session after the last committed batch. The
// cursor's query and ordering column must still exist, otherwise the runner
// restarts the task window.
func (s *postgresSyncSession) applyResume(checkpoint *SyncCheckpoint) error {
	if checkpoint == nil {
		return nil
	}
	cursor, err := parseRDBMSCursor(checkpoint.Cursor)
	if err != nil {
		return err
	}
	if s.orderColumn == "" || cursor.Order != s.orderColumn {
		return fmt.Errorf("PostgreSQL sync resume ordering changed from %q to %q: %w", cursor.Order, s.orderColumn, ErrSyncResumeInvalid)
	}
	idx := -1
	for i, name := range s.queryNames {
		if name == cursor.Query {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("PostgreSQL sync resume query %q no longer exists: %w", cursor.Query, ErrSyncResumeInvalid)
	}
	if table := s.queryNames[idx]; table != "" && !strings.HasPrefix(cursor.SourceID, s.connector.documentIDPrefix(table)) {
		return fmt.Errorf("PostgreSQL sync resume anchor %q does not match table-scoped prefix for table %q: %w", cursor.SourceID, table, ErrSyncResumeInvalid)
	}
	s.queryIndex = idx
	s.resume = &cursor
	s.resumePending = true
	return nil
}

// includeResumed reports whether doc should be emitted. While a resume is
// pending, every row before (and including) the anchor is skipped because it
// was already committed.
func (s *postgresSyncSession) includeResumed(doc SourceDocument) bool {
	if !s.resumePending {
		return true
	}
	if s.resume != nil && doc.SourceID == s.resume.SourceID {
		s.resumePending = false
		return false
	}
	return false
}

// batchCheckpoint builds the checkpoint for a batch whose last row is doc.
// Batches from a non-deterministic (unordered) query never carry a checkpoint.
func (s *postgresSyncSession) batchCheckpoint(doc SourceDocument) *SyncCheckpoint {
	if !s.checkpointEnabled || !s.orderable {
		return nil
	}
	queryName := ""
	if idx := s.lastDocQuery; idx >= 0 && idx < len(s.queryNames) {
		queryName = s.queryNames[idx]
	}
	updatedAt := doc.UpdatedAt
	return &SyncCheckpoint{
		Cursor:    encodeRDBMSCursor(queryName, s.orderColumn, doc.SourceID),
		SourceID:  doc.SourceID,
		UpdatedAt: &updatedAt,
	}
}

// endOfStream returns io.EOF when the stream is exhausted, or
// ErrSyncResumeInvalid when a pending resume anchor was never found.
func (s *postgresSyncSession) endOfStream() (SyncBatch, error) {
	if s.resumePending {
		anchor := ""
		if s.resume != nil {
			anchor = s.resume.SourceID
		}
		return SyncBatch{}, fmt.Errorf("PostgreSQL resume anchor %q was not found in the current result: %w", anchor, ErrSyncResumeInvalid)
	}
	return SyncBatch{}, io.EOF
}

// isPostgresUnknownColumn reports whether err is PostgreSQL SQLSTATE 42703
// (undefined column), used to detect custom queries that do not expose the
// configured ordering column.
func isPostgresUnknownColumn(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42703"
}

type postgresPruneSession struct {
	connector    *PostgreSQLConnector
	db           rdbmsSessionDB
	queries      []rdbmsQuery
	queryIndex   int
	currentTable string
	rows         *sql.Rows
	batchSize    int
}

// NextBatch returns the next PostgreSQL prune snapshot batch.
func (s *postgresPruneSession) NextBatch(ctx context.Context) (PruneBatch, error) {
	documents := make([]SlimDocument, 0, s.batchSize)
	for len(documents) < s.batchSize {
		if s.rows == nil {
			if s.queryIndex >= len(s.queries) {
				if len(documents) == 0 {
					return PruneBatch{}, io.EOF
				}
				break
			}
			if err := s.openNextQuery(ctx); err != nil {
				return PruneBatch{}, err
			}
		}
		if !s.rows.Next() {
			if err := s.rows.Err(); err != nil {
				s.closeRows()
				return PruneBatch{}, err
			}
			s.closeRows()
			continue
		}
		row, columns, err := s.connector.scanRow(s.rows)
		if err != nil {
			continue
		}
		documents = append(documents, SlimDocument{SourceID: s.connector.buildDocumentID(s.currentTable, row, columns)})
	}
	return PruneBatch{Documents: documents}, nil
}

// Close closes the PostgreSQL prune session.
func (s *postgresPruneSession) Close() error {
	s.closeRows()
	return s.db.Close()
}

// openNextQuery runs the next slim query.
func (s *postgresPruneSession) openNextQuery(ctx context.Context) error {
	query := s.queries[s.queryIndex]
	s.queryIndex++
	s.currentTable = query.name
	rows, err := s.db.QueryContext(ctx, query.sql)
	if err != nil {
		return fmt.Errorf("PostgreSQL query failed: %w", err)
	}
	s.rows = rows
	return nil
}

// closeRows releases the current result set.
func (s *postgresPruneSession) closeRows() {
	if s.rows != nil {
		s.rows.Close()
		s.rows = nil
	}
}

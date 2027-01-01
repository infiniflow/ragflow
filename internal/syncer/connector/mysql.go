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
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"ragflow/internal/utility/sqllex"
)

const defaultMySQLBatchSize = 32

// MySQLConnector imports MySQL rows as documents.
//
// A custom SQL query runs verbatim; otherwise every table is loaded. Rows
// become documents whose content is built from the configured content columns
// (or every column), the id column (or an MD5 of the content) forms the stable
// document id, and the timestamp column drives incremental sync and the
// document update time.
type MySQLConnector struct {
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

	openDB func(dsn string) (*sql.DB, error)
}

// NewMySQLConnector creates a MySQL connector from connector config.
func NewMySQLConnector(config map[string]any) (*MySQLConnector, error) {
	credentials, _ := config["credentials"].(map[string]any)
	connector := &MySQLConnector{
		host:            strings.TrimSpace(stringConfig(config["host"])),
		port:            configInt(config["port"], 3306),
		database:        strings.TrimSpace(stringConfig(config["database"])),
		idColumn:        strings.TrimSpace(stringConfig(config["id_column"])),
		timestampColumn: strings.TrimSpace(stringConfig(config["timestamp_column"])),
		fileExtension:   fileExtensionFromConfig(config["file_extension"]),
		batchSize:       configInt(config["batch_size"], defaultMySQLBatchSize),
		username:        strings.TrimSpace(stringConfig(credentials["username"])),
		password:        stringConfig(credentials["password"]),
	}
	// Production dials through the SSRF-guarded, DNS-pinned openDB. Tests
	// replace it with an injected openDB that avoids the real network.
	connector.openDB = func(dsn string) (*sql.DB, error) {
		return connector.openPinned(dsn)
	}
	connector.query = connector.sanitizeQuery(stringConfig(config["query"]))
	connector.contentColumns = connector.splitColumns(config["content_columns"])
	connector.metadataColumns = connector.splitColumns(config["metadata_columns"])
	return connector, nil
}

// Validate validates MySQL connector settings and credentials.
func (c *MySQLConnector) Validate(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("mysql connector is nil")
	}
	if c.username == "" {
		return fmt.Errorf("RDBMS (mysql): missing username")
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
		return fmt.Errorf("Failed to connect to MySQL: %w", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("Failed to connect to MySQL: %w", err)
	}
	return nil
}

// ValidateConnectorSetting validates MySQL settings from an unsaved config.
func (c *MySQLConnector) ValidateConnectorSetting(ctx context.Context, request map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, connectorSettingValidationTimeout)
	defer cancel()
	return c.Validate(ctx)
}

// OpenSync opens one MySQL sync session.
func (c *MySQLConnector) OpenSync(ctx context.Context, request SyncRequest) (SyncSession, error) {
	return openRDBMSSync(ctx, "MySQL", c.rowConfig(), c.openQueries, c.buildSyncQueries, c.syncOrderColumn, c.batchSize, isMySQLUnknownColumn, request)
}

// OpenPrune opens one complete MySQL prune snapshot session.
func (c *MySQLConnector) OpenPrune(ctx context.Context, request PruneRequest) (PruneSession, error) {
	return openRDBMSPrune(ctx, "MySQL", c.rowConfig(), c.openQueries, c.buildSlimQuery, c.batchSize)
}

// open builds a MySQL connection with utf8mb4 charset and UTC timestamps. The default
// openDB (wired in NewMySQLConnector) validates the host against the shared
// SSRF guard and pins the dial; tests inject an openDB that bypasses the real
// network.
func (c *MySQLConnector) open() (*sql.DB, error) {
	cfg := mysql.NewConfig()
	cfg.User = c.username
	cfg.Passwd = c.password
	cfg.Net = "tcp"
	cfg.Addr = fmt.Sprintf("%s:%d", c.host, c.port)
	cfg.DBName = c.database
	cfg.Params = map[string]string{"charset": "utf8mb4"}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	return c.openDB(cfg.FormatDSN())
}

// openPinned is the production openDB: it validates the configured host with
// the shared host-type SSRF guard and routes the connection through a custom
// network whose dialer is pinned to the validated IP, closing the
// DNS-rebinding window between validation and the TCP connect. The DSN keeps
// the original hostname (TLS ServerName / host-based routing), while
// go-sql-driver resolves the custom network through mysql.RegisterDialContext.
func (c *MySQLConnector) openPinned(_ string) (*sql.DB, error) {
	pinIP, err := assertConnectorHostSafe(c.host)
	if err != nil {
		return nil, err
	}
	network := mysqlPinnedNetwork(c.host, c.port, pinIP)
	mysql.RegisterDialContext(network, mysqlPinnedDial(pinIP, c.port))
	cfg := mysql.NewConfig()
	cfg.User = c.username
	cfg.Passwd = c.password
	cfg.Net = network
	cfg.Addr = net.JoinHostPort(c.host, strconv.Itoa(c.port))
	cfg.DBName = c.database
	cfg.Params = map[string]string{"charset": "utf8mb4"}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	return sql.Open("mysql", cfg.FormatDSN())
}

// mysqlPinnedNetwork returns a deterministic custom network name for a
// host/port/IP pin. Each distinct pin gets its own registered network, so a DNS
// change can never make one connector reuse another connector's dialer. The
// name is hex-only so it round-trips through go-sql-driver's DSN parser.
func mysqlPinnedNetwork(host string, port int, pinIP net.IP) string {
	sum := md5.Sum([]byte(fmt.Sprintf("%s:%d:%s", host, port, pinIP.String())))
	return "pinned-" + hex.EncodeToString(sum[:8])
}

func (c *MySQLConnector) rowConfig() rdbmsRowConfig {
	return newRDBMSRowConfig("mysql", c.database, c.idColumn, c.timestampColumn, c.contentColumns, c.metadataColumns, c.fileExtension)
}

// mysqlPinnedDial returns a go-sql-driver dialer that connects every dial on
// its registered network to pinIP:port, ignoring the host the driver parsed
// from the DSN.
func mysqlPinnedDial(pinIP net.IP, port int) mysql.DialContextFunc {
	return func(ctx context.Context, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(pinIP.String(), strconv.Itoa(port)))
	}
}

func (c *MySQLConnector) openQueries(ctx context.Context, wrapped bool) (rdbmsSessionDB, []rdbmsQuery, error) {
	return openRDBMSQueries(ctx, c.open, c.tableQueries, c.query, sqllex.MySQL, wrapped)
}

// hasTimestampType reports whether the timestamp column of base is a TIMESTAMP.
// A missing column is left for the sync query to report.
func (c *MySQLConnector) hasTimestampType(ctx context.Context, db rdbmsSessionDB, base string) (bool, error) {
	rows, err := db.QueryContext(ctx, wrapRDBMSQuery(base, "ragflow_src."+c.timestampColumn)+" LIMIT 0")
	if err != nil {
		if isMySQLUnknownColumn(err) {
			return false, nil
		}
		return false, err
	}
	defer rows.Close()
	types, err := rows.ColumnTypes()
	if err != nil {
		return false, err
	}
	return len(types) == 1 && types[0].DatabaseTypeName() == "TIMESTAMP", nil
}

// tableQueries returns a SELECT per table. Table names
// are sorted so the sync stream order is stable across runs and a resume
// cursor can reliably skip already-processed tables.
func (c *MySQLConnector) tableQueries(ctx context.Context, db *sql.DB) ([]rdbmsQuery, error) {
	rows, err := db.QueryContext(ctx, "SHOW TABLES")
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
		queries = append(queries, rdbmsQuery{name: table, sql: fmt.Sprintf("SELECT * FROM `%s`", strings.ReplaceAll(table, "`", "``"))})
	}
	return queries, nil
}

// buildSyncQueries applies the incremental window and a stable ordering when
// one is available, so a checkpoint can resume the stream from an anchor.
// Each query carries an unordered fallback used when a custom SQL query does
// not expose the configured ordering column.
func (c *MySQLConnector) buildSyncQueries(bases []rdbmsQuery, request SyncRequest, mode rdbmsSyncMode) []rdbmsSyncQuery {
	queries := make([]rdbmsSyncQuery, 0, len(bases))
	switch mode {
	case rdbmsTimeWindow:
		start := request.WindowStart
		end := &request.WindowEnd
		for _, base := range bases {
			queries = append(queries, rdbmsSyncQuery{
				name:    base.name,
				ordered: true,
				build: func(ctx context.Context, db rdbmsSessionDB) (string, string, error) {
					timestampType, err := c.hasTimestampType(ctx, db, base.sql)
					if err != nil {
						return "", "", err
					}
					return c.buildTimeFilteredOrderedQuery(base.sql, timestampType, start, end),
						c.buildTimeFilteredQuery(base.sql, timestampType, start, end), nil
				},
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
func (c *MySQLConnector) syncOrderColumn(request SyncRequest) string {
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
func (c *MySQLConnector) buildOrderedQuery(base, orderColumn string) string {
	return wrapRDBMSQuery(base, "*") + " ORDER BY ragflow_src." + orderColumn + " ASC"
}

// buildTimeFilteredQuery wraps the base query and appends timestamp bounds.
func (c *MySQLConnector) buildTimeFilteredQuery(base string, timestampType bool, start, end *time.Time) string {
	if timestampType && end != nil {
		return wrapRDBMSQuery(base, "*") + " WHERE " + c.timestampTypeWindow(start, *end)
	}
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
func (c *MySQLConnector) buildTimeFilteredOrderedQuery(base string, timestampType bool, start, end *time.Time) string {
	query := c.buildTimeFilteredQuery(base, timestampType, start, end) + " ORDER BY ragflow_src." + c.timestampColumn + " ASC"
	if c.idColumn != "" {
		query += ", ragflow_src." + c.idColumn + " ASC"
	}
	return query
}

// buildSlimQuery selects only the columns needed to identify documents.
func (c *MySQLConnector) buildSlimQuery(base string) string {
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

// timestampTypeWindow bounds a TIMESTAMP column. MySQL compares such a column
// in the session time zone, so the bounds are converted to that zone.
func (c *MySQLConnector) timestampTypeWindow(start *time.Time, end time.Time) string {
	column := "ragflow_src." + c.timestampColumn
	untilEnd := fmt.Sprintf("%s <= FROM_UNIXTIME(%d)", column, end.Unix())
	if start == nil {
		return untilEnd
	}
	// When the clock goes back, the same local times occur twice. Near such a
	// change, start earlier by the same amount, so that no row is lost.
	const nearby = 3 * 60 * 60
	clockBack := fmt.Sprintf("GREATEST(0, %d - TIMESTAMPDIFF(SECOND, FROM_UNIXTIME(%d), FROM_UNIXTIME(%d)))",
		2*nearby, max(start.Unix()-nearby, 0), start.Unix()+nearby)
	// Older versions compared with UTC text, so east of UTC each change arrived
	// late. This range still selects changes that were waiting at the upgrade.
	waiting := fmt.Sprintf("%[1]s >= %[2]s AND %[1]s <= %[3]s", column, c.formatDatetime(*start), c.formatDatetime(end))
	return fmt.Sprintf("(%s >= FROM_UNIXTIME(%d) - INTERVAL %s SECOND OR (%s)) AND %s", column, start.Unix(), clockBack, waiting, untilEnd)
}

// formatDatetime renders a UTC time as a MySQL datetime literal.
func (c *MySQLConnector) formatDatetime(value time.Time) string {
	return "'" + value.UTC().Format("2006-01-02 15:04:05") + "'"
}

// rowToSourceDocument converts a database row into the syncer model.
func (c *MySQLConnector) rowToSourceDocument(row map[string]any, orderedColumns []string) (SourceDocument, bool) {
	return c.rowConfig().rowToSourceDocument("", row, orderedColumns)
}

// sanitizeQuery tolerates queries pasted from a markdown code fence.
func (c *MySQLConnector) sanitizeQuery(raw string) string {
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
func (c *MySQLConnector) splitColumns(value any) []string {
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

// isMySQLUnknownColumn reports whether err is MySQL error 1054 (unknown column
// in the order/result), used to detect custom queries that do not expose the
// configured ordering column.
func isMySQLUnknownColumn(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1054
}

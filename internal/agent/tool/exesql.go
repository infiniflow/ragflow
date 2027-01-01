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

// Package tool — ExeSQL tool.
//
// ExeSQL lets an Agent component execute a SQL statement on a
// user-configured external database and return the rows as
// column→value maps via a per-invocation `database/sql` connection
// scoped to the tool's params (host/port/database/username/password),
// without ORM or GORM — those layers are for RAGFlow's own metadata DB
// (`internal/dao`) and would be the wrong abstraction here.
//
// Why `database/sql` (not GORM, not sqlx):
//   - ExeSQL returns `[]map[string]any` (dynamic schema, LLM-supplied
//     SQL), so there is nothing to struct-scan — sqlx's headline
//     feature would be unused.
//   - GORM is for object-relational mapping of RAGFlow's metadata
//     tables. Reusing `internal/dao`'s GORM here would couple the
//     tool to RAGFlow's own DB pool and require an `internal/dao`
//     connection for a tool that has no business touching RAGFlow's
//     metadata at all.
//   - `database/sql` is stdlib, no extra runtime dependency beyond
//     the per-driver package (`go-sql-driver/mysql`, `lib/pq`,
//     `denisenkom/go-mssqldb`).
package tool

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	// SQL drivers — registered via their init() side effects.
	_ "github.com/denisenkom/go-mssqldb"
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/utility/sqllex"
)

// ExeSQL-specific errors. ErrExeSQLDAOMissing is surfaced when
// no DAO is registered. The current implementation routes
// through `database/sql` (see openSQLDB below).
// implementation in place, the error surface is:
//   - ErrExeSQLNotSelect: SQL failed the SELECT-only safety filter.
//   - ErrExeSQLNoCredentials: the tool has no db_type/host/etc. set
//     (caller forgot to wire the connection params).
//   - ErrExeSQLUnsupportedDB: db_type is one we have not ported yet
//     (trino, IBM DB2).
var (
	errExeSQLRowLimit  = errors.New("ExeSQL: result exceeds max_records")
	errExeSQLByteLimit = errors.New("ExeSQL: result exceeds max_result_bytes")
	ErrExeSQLNotSelect = errors.New(
		"ExeSQL: only SELECT statements are allowed; " +
			"INSERT/UPDATE/DELETE/DDL is rejected for safety",
	)
	ErrExeSQLNoCredentials = errors.New(
		"ExeSQL: connection params not configured (db_type/host/port/database/username/password)",
	)
	ErrExeSQLUnsupportedDB = errors.New(
		"ExeSQL: db_type not yet supported in Go port (trino, IBM DB2 are pending)",
	)
)

const (
	exesqlToolName        = "execute_sql"
	exesqlToolDescription = "This is a tool that can execute SQL."

	exesqlDefaultSQL            = "{sys.query}"
	exesqlDefaultDBType         = "mysql"
	exesqlDefaultPort           = 3306
	exesqlDefaultMaxRecords     = 1024
	exesqlDefaultMaxResultBytes = 8 << 20
	exesqlDefaultTimeout        = 60 * time.Second
)

// exesqlConnParams holds the ExeSQL connection and query configuration. SQL
// is the only model-emitted runtime input; the remaining fields are Canvas
// node configuration and are not exposed from Info.
type exesqlConnParams struct {
	SQL            string `json:"sql" doc:"The SQL statement to execute. Must be a SELECT (read-only)." required:"true"`
	DBType         string `json:"db_type" schema:"-"` // mysql | postgres | mariadb | mssql | oceanbase
	Database       string `json:"database" schema:"-"`
	Username       string `json:"username" schema:"-"`
	Host           string `json:"host" schema:"-"`
	Port           int    `json:"port" schema:"-"`
	Password       string `json:"password" schema:"-"`
	MaxRecords     int    `json:"max_records" schema:"-"`
	MaxResultBytes int    `json:"max_result_bytes" schema:"-"`
}

func defaultExeSQLConnParams() exesqlConnParams {
	return exesqlConnParams{
		SQL:            exesqlDefaultSQL,
		DBType:         exesqlDefaultDBType,
		Port:           exesqlDefaultPort,
		MaxRecords:     exesqlDefaultMaxRecords,
		MaxResultBytes: exesqlDefaultMaxResultBytes,
	}
}

// ExeSQLConnParams is the public alias of exesqlConnParams for
// external callers (e.g. internal/agent/component/Universe A
// delegation wrappers). The internal lowercase name stays for
// backward-compat with existing in-package callers.
type ExeSQLConnParams = exesqlConnParams

// NewExeSQLConnParams decodes a canvas-node params map into an
// ExeSQLConnParams. Defaults are applied before node values;
// host, database, and username remain required configuration.
//
// Callers (e.g. the Universe A exesqlComponent wrapper) build the
// params map from the canvas DSL; the tool-side decoding stays
// in this package so the schema lives next to the type.
func NewExeSQLConnParams(params map[string]any) (ExeSQLConnParams, error) {
	conn := defaultExeSQLConnParams()
	if v, ok := params["sql"].(string); ok {
		conn.SQL = v
	}
	if v, ok := params["db_type"].(string); ok {
		conn.DBType = v
	}
	if v, ok := params["database"].(string); ok {
		conn.Database = v
	}
	if v, ok := params["username"].(string); ok {
		conn.Username = v
	}
	if v, ok := params["host"].(string); ok {
		conn.Host = v
	}
	if v, ok := intParam(params, "port"); ok {
		conn.Port = v
	}
	if v, ok := params["password"].(string); ok {
		conn.Password = v
	}
	if v, ok := intParam(params, "max_records"); ok {
		conn.MaxRecords = v
	} else if v, ok := intParam(params, "top_n"); ok {
		conn.MaxRecords = v
	}
	if v, ok := intParam(params, "max_result_bytes"); ok && v > 0 {
		conn.MaxResultBytes = v
	}
	if conn.DBType == "" || conn.Host == "" || conn.Username == "" || conn.Database == "" {
		return conn, fmt.Errorf("%w: missing required connection params (db_type/host/database/username)", ErrExeSQLNoCredentials)
	}
	return conn, nil
}

// exesqlArgs is the JSON shape the model sends in; SQL is the only runtime
// parameter.
type exesqlArgs struct {
	SQL string `json:"sql"`
}

// exesqlResult is the JSON envelope returned to the model. Keep only
// encoded rows. The bytes we charge are also the bytes we return.
type exesqlResult struct {
	Columns     []string          `json:"columns,omitempty"`
	Rows        []json.RawMessage `json:"rows,omitempty"`
	MessageRows []int             `json:"message_rows,omitempty"`
	Error       string            `json:"_ERROR,omitempty"`

	bytesLeft int
}

// A successful result always has rows (possibly the no-record message).
// Charge each array's key and brackets once, then one comma per extra
// item. The optional arrays each account for their own separating comma.
func (r *exesqlResult) chargeItem(size, count int, first string) error {
	overhead := 1
	if count == 0 {
		overhead = len(first)
	}
	if size > r.bytesLeft-overhead {
		return errExeSQLByteLimit
	}
	r.bytesLeft -= size + overhead
	return nil
}

func (r *exesqlResult) addRow(row map[string]any) error {
	encoded, err := json.Marshal(row)
	if err != nil {
		return fmt.Errorf("exesql: marshal row: %w", err)
	}
	if err := r.chargeItem(len(encoded), len(r.Rows), `"rows":[]`); err != nil {
		return err
	}
	r.Rows = append(r.Rows, encoded)
	return nil
}

func (r *exesqlResult) addMessage(message string) error {
	if len(message) > r.bytesLeft {
		return errExeSQLByteLimit
	}
	index := len(r.Rows)
	if err := r.chargeItem(len(strconv.Itoa(index)), len(r.MessageRows), `,"message_rows":[]`); err != nil {
		return err
	}
	r.MessageRows = append(r.MessageRows, index)
	return r.addRow(map[string]any{"content": message})
}

// exesqlDialer abstracts `sql.Open` for test injection. Production code
// uses defaultExeSQLDialer (== sql.Open). Tests inject a dialer that
// returns a `*sql.DB` backed by DATA-DOG/go-sqlmock so no real DB is
// required.
//
// Returning a *sql.DB (not a Tx) means each statement gets its own
// fresh conn from the pool for an open → execute → close lifecycle.
type exesqlDialer func(driver, dsn string) (*sql.DB, error)

func defaultExeSQLDialer(driver, dsn string) (*sql.DB, error) {
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	// Do not pool across tool calls — every invocation uses a fresh connect:
	// set MaxOpenConns=1 and Close() in InvokableRun so we never leak a
	// connection. Timeouts are honoured by the caller's context.
	db.SetMaxOpenConns(1)
	return db, nil
}

// ExeSQLTool is the ExeSQL tool.
// It validates read-only SQL before database access and executes the
// statement against a user-configured external DB via `database/sql`.
type ExeSQLTool struct {
	conn   exesqlConnParams
	dialer exesqlDialer
}

var _ ToolComponent = (*ExeSQLTool)(nil)

// NewExeSQLTool returns an ExeSQLTool wired to the given connection
// params. The dialer defaults to `sql.Open`; tests can pass a
// sqlmock-backed dialer via WithExeSQLDialer.
func NewExeSQLTool(conn exesqlConnParams) *ExeSQLTool {
	defaults := defaultExeSQLConnParams()
	if conn.SQL == "" {
		conn.SQL = defaults.SQL
	}
	if conn.DBType == "" {
		conn.DBType = defaults.DBType
	}
	if conn.Port == 0 {
		conn.Port = defaults.Port
	}
	if conn.MaxRecords <= 0 {
		conn.MaxRecords = defaults.MaxRecords
	}
	if conn.MaxResultBytes <= 0 {
		conn.MaxResultBytes = defaults.MaxResultBytes
	}
	return &ExeSQLTool{
		conn:   conn,
		dialer: defaultExeSQLDialer,
	}
}

// WithExeSQLDialer swaps the connection opener. Returns the tool for
// chaining. Used by tests; production code should leave it alone.
func (e *ExeSQLTool) WithExeSQLDialer(d exesqlDialer) *ExeSQLTool {
	if d != nil {
		e.dialer = d
	}
	return e
}

// Info returns the tool's metadata for the chat model. Only `sql` is
// visible to the LLM; connection params are set on the tool instance as
// configuration, not function-call arguments.
func (e *ExeSQLTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(exesqlToolName, exesqlToolDescription, exesqlConnParams{})
}

func (e *ExeSQLTool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"sql": "SQL statement to execute (SELECT-only; DML/DDL rejected).",
		},
		Outputs: map[string]string{
			"formalized_content": "SQL result rendered as Markdown.",
			"json":               "Raw SQL statement results.",
		},
		InputForm: map[string]any{
			"sql": map[string]any{"name": "SQL", "type": "line"},
		},
		// A BIGINT or a large amount does not survive the float64 round trip:
		// it is shown as 1.234567e+06 and loses digits above 2^53.
		PreserveJSONNumbers: true,
	}
}

// InvokableRun validates the SQL, opens a fresh connection scoped to
// the tool's params, executes each semicolon-separated statement, and
// returns the rows. Per-statement errors do not abort the node: they
// are accumulated in the response.
func (e *ExeSQLTool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	if argumentsInJSON == "" {
		return exesqlErrorResult(errors.New("exesql: empty arguments")), errors.New("exesql: empty arguments")
	}
	args := exesqlArgs{SQL: e.conn.SQL}
	if err := json.Unmarshal([]byte(argumentsInJSON), &args); err != nil {
		return exesqlErrorResult(fmt.Errorf("exesql: parse arguments: %w", err)),
			fmt.Errorf("exesql: parse arguments: %w", err)
	}
	if state, stateErr := runtime.GetStateFromContext(ctx); stateErr == nil && state != nil {
		resolved, resolveErr := runtime.ResolveTemplate(args.SQL, state)
		if resolveErr != nil {
			return exesqlErrorResult(resolveErr), resolveErr
		}
		args.SQL = resolved
	}
	if strings.TrimSpace(args.SQL) == "" {
		return exesqlErrorResult(errors.New("exesql: empty sql")), errors.New("exesql: empty sql")
	}
	conn := e.conn
	if err := validateExeSQLStatements(args.SQL, conn.DBType); err != nil {
		return exesqlErrorResult(ErrExeSQLNotSelect), ErrExeSQLNotSelect
	}

	if err := conn.check(); err != nil {
		return exesqlErrorResult(err), err
	}

	// The DB host/port are node-author-controlled and are connected to
	// server-side, so guard against SSRF (internal hosts, loopback, cloud
	// metadata) before any driver dispatch. Connect to the validated,
	// resolved public IP so a later DNS change cannot rebind the host
	// to an internal address.
	safeHost, ssrfErr := ValidateDBHost(conn.Host)
	if ssrfErr != nil {
		return exesqlErrorResult(ssrfErr), ssrfErr
	}
	conn.Host = safeHost

	driver, dsn, err := exesqlDriverAndDSN(conn)
	if err != nil {
		return exesqlErrorResult(err), err
	}

	db, err := e.dialer(driver, dsn)
	if err != nil {
		return exesqlErrorResult(fmt.Errorf("exesql: open %s: %w", driver, err)),
			fmt.Errorf("exesql: open %s: %w", driver, err)
	}
	defer db.Close()

	// Apply a wall-clock timeout if the caller did not provide one.
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, exesqlDefaultTimeout)
		defer cancel()
	}

	if err = db.PingContext(ctx); err != nil {
		return exesqlErrorResult(fmt.Errorf("exesql: ping: %w", err)),
			fmt.Errorf("exesql: ping: %w", err)
	}

	res, err := exesqlExecute(ctx, db, args.SQL, conn.DBType, conn.MaxRecords, conn.MaxResultBytes)
	if err != nil {
		return exesqlErrorResult(err), err
	}
	return exesqlMarshalResult(res)
}

func (e *ExeSQLTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	rows := envelopeSlice(envelope, "rows")
	columns := envelopeSlice(envelope, "columns")
	content := renderExeSQLMarkdown(columns, rows, envelopeSlice(envelope, "message_rows"))
	for _, value := range rows {
		if row, ok := value.(map[string]any); ok {
			for column, cell := range row {
				row[column] = exesqlNumber(cell)
			}
		}
	}
	jsonResult := make([]any, 0, 1)
	if len(rows) == 1 {
		if row, ok := rows[0].(map[string]any); ok && len(row) == 1 {
			if _, hasContent := row["content"]; hasContent {
				jsonResult = append(jsonResult, row)
			}
		}
	}
	if len(jsonResult) == 0 && len(rows) > 0 {
		jsonResult = append(jsonResult, rows)
	}
	return map[string]any{
		"formalized_content": content,
		"json":               jsonResult,
	}
}

// exesqlNumber turns a json.Number cell into a Go number, so later nodes can
// calculate with it: float64 like any other JSON number, or int64 for an integer
// float64 may round. A number neither can hold keeps its digits.
func exesqlNumber(value any) any {
	number, ok := value.(json.Number)
	if !ok {
		return value
	}
	const maxSafeInteger = 1<<53 - 1
	if n, err := number.Int64(); err == nil && (n > maxSafeInteger || n < -maxSafeInteger) {
		return n
	}
	if f, err := number.Float64(); err == nil {
		// database/sql floats were encoded by encoding/json, so a number that
		// float64 holds is encoded to the same digits again.
		if encoded, err := json.Marshal(f); err == nil && string(encoded) == number.String() {
			return f
		}
	}
	return number
}

// renderExeSQLMarkdown renders one table per run of rows with the same columns,
// and the rows listed in messageRows as plain text between them.
func renderExeSQLMarkdown(columns, rows, messageRows []any) string {
	columnNames := make([]string, 0, len(columns))
	for _, column := range columns {
		columnNames = append(columnNames, fmt.Sprint(column))
	}
	isMessage := make(map[int]bool, len(messageRows))
	for _, value := range messageRows {
		if i, ok := common.ToFloat(value); ok {
			isMessage[int(i)] = true
		}
	}

	var builder strings.Builder
	var header []string
	for i, value := range rows {
		row, ok := value.(map[string]any)
		if !ok || len(row) == 0 {
			continue
		}
		if isMessage[i] {
			header = nil
			fmt.Fprintf(&builder, "\n%v\n", row["content"])
			continue
		}
		names := exesqlRowColumns(columnNames, row)
		if !slices.Equal(names, header) {
			header = names
			fmt.Fprintf(&builder, "\n| %s |\n|%s\n", strings.Join(names, " | "), strings.Repeat(" --- |", len(names)))
		}
		cells := make([]string, len(names))
		for i, column := range names {
			if row[column] == nil {
				continue // NULL is an empty cell.
			}
			cells[i] = strings.ReplaceAll(strings.ReplaceAll(fmt.Sprint(row[column]), "|", "\\|"), "\n", "<br>")
		}
		fmt.Fprintf(&builder, "| %s |\n", strings.Join(cells, " | "))
	}
	return strings.Trim(builder.String(), "\n")
}

// exesqlRowColumns returns the columns present in row, in query order, or
// sorted when the envelope carries no column list.
func exesqlRowColumns(columnNames []string, row map[string]any) []string {
	if len(columnNames) == 0 {
		return slices.Sorted(maps.Keys(row))
	}
	names := make([]string, 0, len(columnNames))
	for _, column := range columnNames {
		if _, ok := row[column]; ok {
			names = append(names, column)
		}
	}
	return names
}

// exesqlExecute splits the SQL on statement-delimiting semicolons and runs
// each statement independently. A failing statement is recorded as an
// error entry but does not abort subsequent statements — this is
// the same isolation guarantee the Python tool provides so that
// earlier results survive a bad statement later in the batch. The result
// limit applies to the entire invocation, including statement errors.
func exesqlExecute(ctx context.Context, db *sql.DB, sqlText, dbType string, maxRows, maxBytes int) (*exesqlResult, error) {
	res := exesqlResult{bytesLeft: maxBytes - len("{}")}
	seen := make(map[string]bool)
	for _, stmt := range splitSQLStatements(sqlText, dbType) {
		stmt = strings.TrimSpace(stripChunkIDMarkers(stmt))
		if stmt == "" {
			continue
		}
		// Stage only appends. A driver error partway through a statement
		// must discard both its rows and their charges, keeping prior results.
		next := res
		err := exesqlQueryOne(ctx, db, stmt, &next, seen, maxRows)
		// A cancelled invocation must not turn into one message per
		// remaining statement or mask cancellation with a limit error.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if errors.Is(err, errExeSQLByteLimit) {
				return nil, errExeSQLByteLimit
			}
			if errors.Is(err, errExeSQLRowLimit) || len(res.Rows) == maxRows {
				return nil, errExeSQLRowLimit
			}
			clear(next.Rows[len(res.Rows):])
			clear(next.Columns[len(res.Columns):])
			if err := res.addMessage("SQL Execution Failed: " + stmt + "\n" + err.Error()); err != nil {
				return nil, err
			}
			continue
		}
		for _, col := range next.Columns[len(res.Columns):] {
			seen[col] = true
		}
		res = next
	}
	if len(res.Rows) == 0 {
		// Keep the schema and the Python tool's no-record sentinel.
		if err := res.addMessage("No record in the database!"); err != nil {
			return nil, err
		}
	}
	return &res, nil
}

// exesqlQueryOne appends a statement's columns and encoded rows. The caller
// commits them only when the cursor completes successfully.
func exesqlQueryOne(ctx context.Context, db *sql.DB, stmt string, res *exesqlResult, seen map[string]bool, maxRows int) error {
	queryCtx, cancel := context.WithCancel(ctx)
	rows, err := db.QueryContext(queryCtx, stmt)
	if err != nil {
		cancel()
		return err
	}
	defer func() {
		// Signal the driver before closing a cursor with unread rows.
		cancel()
		rows.Close()
	}()

	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	cols = exesqlColumnNames(cols)
	for _, col := range cols {
		if seen[col] {
			continue
		}
		if len(col) > res.bytesLeft {
			return errExeSQLByteLimit
		}
		encoded, err := json.Marshal(col)
		if err != nil {
			return err
		}
		if err := res.chargeItem(len(encoded), len(res.Columns), `,"columns":[]`); err != nil {
			return err
		}
		res.Columns = append(res.Columns, col)
	}

	var remaining int
	cells := make([]exesqlCell, len(cols))
	ptrs := make([]any, len(cols))
	for i := range cells {
		cells[i].remaining = &remaining
		ptrs[i] = &cells[i]
	}
	for rows.Next() {
		// An empty result after the last allowed row still fits. Only
		// reject the batch if the driver actually has another row.
		if len(res.Rows) >= maxRows {
			return errExeSQLRowLimit
		}
		remaining = res.bytesLeft
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			row[c] = cells[i].value
		}
		if err := res.addRow(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Scanning into *any would copy a driver's []byte before we can reject
// it. Check a lower bound across all cells before copying text. addRow
// then charges the exact JSON size including keys, quotes and escapes.
type exesqlCell struct {
	value     any
	remaining *int
}

func (c *exesqlCell) Scan(src any) error {
	switch v := src.(type) {
	case []byte:
		*c.remaining -= len(v)
	case string:
		*c.remaining -= len(v)
	}
	if *c.remaining < 0 {
		return errExeSQLByteLimit
	}
	c.value = exesqlNormalizeCell(src)
	return nil
}

// Keep the last occurrence under the original key, as existing row lookups
// expect. Suffix earlier duplicates without taking an explicit SQL alias.
func exesqlColumnNames(cols []string) []string {
	last := make(map[string]int, len(cols))
	for i, name := range cols {
		last[name] = i
	}
	if len(last) == len(cols) {
		return cols
	}

	names := slices.Clone(cols)
	suffix := make(map[string]int)
	for i, name := range cols {
		if last[name] == i {
			continue
		}
		for {
			suffix[name]++
			candidate := name + "_" + strconv.Itoa(suffix[name])
			if _, reserved := last[candidate]; !reserved {
				names[i] = candidate
				break
			}
		}
	}
	return names
}

// exesqlNormalizeCell mirrors the Python tool's per-cell conversions:
//   - time.Time -> "YYYY-MM-DD" (Python: df[col].dt.strftime('%Y-%m-%d'))
//   - []byte  -> string (most drivers return text columns as []byte;
//     decoding to string gives JSON-friendly output and matches the
//     Python "df.to_dict(orient='records')" serialization).
//   - nil / NaN / Inf -> JSON null (Python: df.where(pd.notnull(df), None))
//   - everything else passes through unchanged.
func exesqlNormalizeCell(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case time.Time:
		return x.Format("2006-01-02")
	case []byte:
		return string(x)
	case float64:
		// JSON does not represent NaN / Inf; the Python tool drops
		// them via `convert_decimals` -> None.
		if isBadFloat(x) {
			return nil
		}
		return x
	}
	return v
}

func isBadFloat(f float64) bool {
	// NaN != NaN; Abs(Inf) > max finite. Avoid importing math.
	if f != f {
		return true
	}
	if f > 1e308 || f < -1e308 {
		return true
	}
	return false
}

// splitSQLStatements preserves the original SQL and splits only on delimiters
// outside strings, quoted identifiers, and comments. SQL quoting differs by
// database, so the scanner enables backslash escapes, dollar quotes, bracketed
// identifiers, and # comments only for dialects that support them.
func splitSQLStatements(s, dbType string) []string {
	masked, _ := sqllex.MaskLiteralsAndComments(s, dbType)
	statements := make([]string, 0, strings.Count(masked, ";")+1)
	start := 0
	for i := range masked {
		if masked[i] != ';' {
			continue
		}
		statements = append(statements, s[start:i])
		start = i + 1
	}
	return append(statements, s[start:])
}

// validateExeSQLStatements rejects the entire batch before any database work.
// Each executable fragment is checked independently so a read-only first
// statement cannot hide a later write statement.
func validateExeSQLStatements(sqlText, dbType string) error {
	if _, executableComment := sqllex.MaskLiteralsAndComments(sqlText, dbType); executableComment {
		return ErrExeSQLNotSelect
	}
	hasStatement := false
	for _, stmt := range splitSQLStatements(sqlText, dbType) {
		stmt = strings.TrimSpace(stripChunkIDMarkers(stmt))
		if stmt == "" {
			continue
		}
		hasStatement = true
		if !isReadOnlySQLStatement(stmt, dbType) {
			return ErrExeSQLNotSelect
		}
	}
	if !hasStatement {
		return ErrExeSQLNotSelect
	}
	return nil
}

// stripChunkIDMarkers drops the [ID:123] tokens the RAGFlow chunker
// sometimes embeds in SQL strings (`re.sub(r"\[ID:[0-9]+\]", "", ...)`
// in the Python tool).
var exesqlChunkIDRe = regexp.MustCompile(`\[ID:[0-9]+\]`)

func stripChunkIDMarkers(s string) string { return exesqlChunkIDRe.ReplaceAllString(s, "") }

// exesqlErrorResult returns the JSON envelope for an error path.
func exesqlErrorResult(err error) string {
	b, _ := json.Marshal(exesqlResult{Error: err.Error()})
	return string(b)
}

func exesqlMarshalResult(r *exesqlResult) (string, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return "", fmt.Errorf("exesql: marshal result: %w", err)
	}
	return string(b), nil
}

// exesqlDriverAndDSN maps a (db_type, conn) tuple to the registered
// driver name and DSN. OceanBase reuses the MySQL driver with a
// utf8mb4 charset — same trick the Python tool pulls in
// `pymysql.connect(..., charset='utf8mb4')`.
//
// IPv6 safety: `ValidateDBHost` can return a public IPv6
// literal (e.g. "2001:db8::1"). The MySQL driver requires bracketed
// host:port for IPv6 — we route the MySQL/OceanBase paths through
// net.JoinHostPort so an IPv6 host produces `tcp([2001:db8::1]:3306)`.
//
// Driver-specific format rules:
//   - mysql / oceanbase: `tcp(<host:port>)` URL form — host:port is
//     a single bracketed value (JoinHostPort handles IPv6).
//   - lib/pq: keyword=value DSN — `host=` and `port=` are DISTINCT
//     fields. Combining them as `host=h:p` is rejected by the driver.
//   - go-mssqldb (denisenkom): ADO-style DSN — `server=` and `port=`
//     are DISTINCT fields. `server=h:p;port=p` is also rejected.
func exesqlDriverAndDSN(c exesqlConnParams) (driver, dsn string, err error) {
	mysqlHostPort := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	switch strings.ToLower(c.DBType) {
	case "mysql", "mariadb":
		return "mysql", fmt.Sprintf(
			"%s:%s@tcp(%s)/%s?parseTime=true&charset=utf8mb4",
			c.Username, c.Password, mysqlHostPort, c.Database,
		), nil
	case "oceanbase":
		// OceanBase MySQL-compat mode: same driver, MySQL wire protocol.
		return "mysql", fmt.Sprintf(
			"%s:%s@tcp(%s)/%s?parseTime=true&charset=utf8mb4",
			c.Username, c.Password, mysqlHostPort, c.Database,
		), nil
	case "postgres", "postgresql":
		// lib/pq: keyword DSN — host and port are separate fields.
		// For IPv6, lib/pq accepts `host=[2001:db8::1]` (the bracketed
		// form is the documented IPv6 representation).
		pgHost := c.Host
		if strings.Contains(pgHost, ":") {
			pgHost = "[" + pgHost + "]"
		}
		return "postgres", fmt.Sprintf(
			"host=%s port=%d user=%s password=%s dbname=%s sslmode=disable",
			pgHost, c.Port, c.Username, c.Password, c.Database,
		), nil
	case "mssql", "sqlserver":
		// denisenkom/go-mssqldb: ADO-style DSN — server and port are
		// separate fields. For IPv6, the ADO form requires the
		// bracketed host. We use the bracketed form whenever the host
		// contains a colon (the unambiguous IPv6 marker).
		msHost := c.Host
		if strings.Contains(msHost, ":") {
			msHost = "[" + msHost + "]"
		}
		return "sqlserver", fmt.Sprintf(
			"server=%s;port=%d;user id=%s;password=%s;database=%s",
			msHost, c.Port, c.Username, c.Password, c.Database,
		), nil
	case "trino":
		return "trino", trinoDSN(c), nil
	case "ibm db2":
		return "", "", fmt.Errorf("%w: ibm db2", ErrExeSQLUnsupportedDB)
	default:
		return "", "", fmt.Errorf("ExeSQL: unknown db_type %q", c.DBType)
	}
}

// check returns ErrExeSQLNoCredentials when the required fields are
// missing. Mirrors the Python ExeSQLParam.check() but stripped of
// the UI-specific "empty value" messages.
func (c exesqlConnParams) check() error {
	if c.DBType == "" || c.Host == "" || c.Username == "" || c.Database == "" {
		return ErrExeSQLNoCredentials
	}
	if c.Port <= 0 {
		return fmt.Errorf("ExeSQL: invalid port %d", c.Port)
	}
	return nil
}

// writeCapableSQLKeywords are rejected anywhere in SELECT, WITH, and EXPLAIN
// statements. Checking every executable token prevents data-modifying CTEs
// such as `WITH t AS (DELETE ... RETURNING *) SELECT ...` from passing merely
// because their first keyword is WITH.
var writeCapableSQLKeywords = map[string]struct{}{
	"INSERT": {}, "UPDATE": {}, "DELETE": {}, "REPLACE": {},
	"MERGE":    {},
	"TRUNCATE": {},
	"CREATE":   {}, "DROP": {}, "ALTER": {}, "RENAME": {},
	"GRANT": {}, "REVOKE": {},
	"LOCK": {}, "UNLOCK": {},
	"CALL": {}, "EXEC": {}, "EXECUTE": {},
	"COPY":   {},
	"VACUUM": {},
	"SET":    {}, "RESET": {},
	"USE":        {},
	"KILL":       {},
	"LOAD":       {},
	"CHECKPOINT": {},
	"BEGIN":      {}, "COMMIT": {}, "ROLLBACK": {}, "START": {},
	"SHUTDOWN": {},
}

// isReadOnlySQLStatement validates executable tokens rather than only the
// leading keyword. Quoted text and comments are masked first, so write verbs
// in data values do not cause false rejections.
func isReadOnlySQLStatement(sql, dbType string) bool {
	masked, executableComment := sqllex.MaskLiteralsAndComments(sql, dbType)
	if executableComment {
		return false
	}
	words := sqlKeywordRe.FindAllString(masked, -1)
	if len(words) == 0 {
		return false
	}
	for i := range words {
		words[i] = strings.ToUpper(words[i])
	}

	switch words[0] {
	case "SHOW", "DESCRIBE", "DESC", "PRAGMA":
		return true
	case "SELECT", "WITH", "EXPLAIN":
		for _, word := range words[1:] {
			if _, bad := writeCapableSQLKeywords[word]; bad {
				return false
			}
			switch word {
			case "INTO", "OUTFILE", "DUMPFILE":
				return false
			}
		}
		return true
	}
	return false
}

var sqlKeywordRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_$]*`)

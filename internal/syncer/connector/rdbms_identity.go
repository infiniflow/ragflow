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
	"net/url"
	"ragflow/internal/common"
	"strings"
	"time"
)

// rdbmsRowConfig holds the dialect-agnostic row mapping and document-identity
// settings shared by the MySQL and PostgreSQL connectors.
type rdbmsRowConfig struct {
	dialect         string
	database        string
	idColumn        string
	timestampColumn string
	contentColumns  []string
	metadataColumns []string
	fileExtension   string
}

func newRDBMSRowConfig(
	dialect, database, idColumn, timestampColumn string,
	contentColumns, metadataColumns []string,
	fileExtension string,
) rdbmsRowConfig {
	return rdbmsRowConfig{
		dialect:         dialect,
		database:        database,
		idColumn:        idColumn,
		timestampColumn: timestampColumn,
		contentColumns:  contentColumns,
		metadataColumns: metadataColumns,
		fileExtension:   fileExtension,
	}
}

// documentIDPrefix returns the namespace prefix for an RDBMS document ID.
// Automatic table scans include the URL-escaped table name under a separate
// "<dialect>-table:" prefix so rows from different tables cannot collide and
// table-qualified IDs stay unambiguous from custom-query IDs.
func (r rdbmsRowConfig) documentIDPrefix(table string) string {
	if table != "" {
		return fmt.Sprintf("%s-table:%s:%s:", r.dialect, r.database, url.QueryEscape(table))
	}
	return fmt.Sprintf("%s:%s:", r.dialect, r.database)
}

// contentColumnsForRow resolves the content columns for a row, excluding the
// structural id and timestamp columns when no content columns are configured.
func (r rdbmsRowConfig) contentColumnsForRow(row map[string]any, orderedColumns []string) []string {
	if len(r.contentColumns) > 0 {
		return r.contentColumns
	}
	excluded := map[string]bool{}
	if r.idColumn != "" {
		excluded[r.idColumn] = true
	}
	if r.timestampColumn != "" {
		excluded[r.timestampColumn] = true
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
func (r rdbmsRowConfig) buildContent(row map[string]any, columns []string) string {
	parts := []string{}
	for _, column := range columns {
		value, ok := row[column]
		if !ok || value == nil {
			continue
		}
		parts = append(parts, fmt.Sprintf("【%s】:\n%s", column, renderRDBMSValue(value)))
	}
	return strings.Join(parts, "\n\n")
}

// buildDocumentID derives the stable document id in the format
// "<dialect>-table:<database>:<escaped table>:<id value>" for automatic table
// scans or "<dialect>:<database>:<id value>" for custom SQL queries, falling
// back to an MD5 hash of the content.
func (r rdbmsRowConfig) buildDocumentID(table string, row map[string]any, orderedColumns []string) string {
	prefix := r.documentIDPrefix(table)
	if r.idColumn != "" {
		if value, ok := row[r.idColumn]; ok && value != nil {
			return prefix + fmt.Sprint(value)
		}
	}
	content := r.buildContent(row, r.contentColumnsForRow(row, orderedColumns))
	sum := md5.Sum([]byte(content))
	return prefix + hex.EncodeToString(sum[:])
}

// rdbmsSemanticID derives a UTF-8 safe semantic identifier from the first
// non-empty content column value.
func rdbmsSemanticID(row map[string]any, contentColumns []string) string {
	if len(contentColumns) == 0 {
		return "database_record"
	}
	value, ok := row[contentColumns[0]]
	if !ok || value == nil {
		return "database_record"
	}
	semanticID := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(fmt.Sprint(value), "\n", " "), "\r", " "))
	if semanticID == "" {
		return "database_record"
	}
	// Cap by runes: a byte cut can split a multi-byte character
	// and leave an invalid UTF-8 document name.
	return common.TruncateRunes(semanticID, 100)
}

// rowToSourceDocument converts a database row into the syncer model, scoping
// automatic table-scan document IDs by table when table is non-empty.
func (r rdbmsRowConfig) rowToSourceDocument(table string, row map[string]any, orderedColumns []string) (SourceDocument, bool) {
	contentColumns := r.contentColumnsForRow(row, orderedColumns)
	content := r.buildContent(row, contentColumns)

	metadata := map[string]any{}
	for _, column := range r.metadataColumns {
		value, ok := row[column]
		if !ok || value == nil {
			continue
		}
		metadata[column] = formatRDBMSMetadataValue(value)
	}

	updatedAt := time.Now().UTC()
	if r.timestampColumn != "" {
		if ts, ok := row[r.timestampColumn].(time.Time); ok {
			updatedAt = ts.UTC()
		}
	}

	sourceID := r.buildDocumentID(table, row, orderedColumns)
	blob := []byte(content)
	return SourceDocument{
		SourceID:           sourceID,
		SemanticIdentifier: rdbmsSemanticID(row, contentColumns),
		Extension:          r.fileExtension,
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

// scanRDBMSRow scans the current row into an ordered column map.
func scanRDBMSRow(rows *sql.Rows) (map[string]any, []string, error) {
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
		row[column] = normalizeRDBMSValue(values[i])
	}
	return row, columns, nil
}

// normalizeRDBMSValue converts driver-specific values into plain strings so
// content and metadata rendering stay dialect-agnostic.
func normalizeRDBMSValue(value any) any {
	if bytes, ok := value.([]byte); ok {
		return string(bytes)
	}
	if _, ok := value.(time.Time); ok {
		return value
	}
	if valuer, ok := value.(driver.Valuer); ok {
		if converted, err := valuer.Value(); err == nil {
			return normalizeRDBMSValue(converted)
		}
	}
	return value
}

// renderRDBMSValue formats a row value for document content.
func renderRDBMSValue(value any) string {
	if typed, ok := value.(time.Time); ok {
		return typed.Format("2006-01-02 15:04:05")
	}
	return fmt.Sprint(value)
}

// formatRDBMSMetadataValue formats a row value for metadata as RFC3339 for
// timestamps and string rendering otherwise.
func formatRDBMSMetadataValue(value any) string {
	if typed, ok := value.(time.Time); ok {
		return typed.Format(time.RFC3339)
	}
	return fmt.Sprint(value)
}

// rdbmsRowCursor manages sequential query execution and row scanning shared
// by both RDBMS sync and prune sessions.
type rdbmsRowCursor struct {
	db         rdbmsSessionDB
	rows       *sql.Rows
	queryIndex int
}

func (c *rdbmsRowCursor) closeRows() {
	if c.rows != nil {
		c.rows.Close()
		c.rows = nil
	}
}

// Close releases any open result set and closes the underlying session DB.
func (c *rdbmsRowCursor) Close() error {
	c.closeRows()
	return c.db.Close()
}

// next advances to the next scannable row, opening subsequent queries via
// openNext as result sets exhaust, and returns io.EOF when done.
func (c *rdbmsRowCursor) next(
	ctx context.Context,
	queryCount int,
	openNext func(context.Context, int) (*sql.Rows, error),
) (map[string]any, []string, int, error) {
	for {
		if c.rows == nil {
			if c.queryIndex >= queryCount {
				return nil, nil, -1, io.EOF
			}
			idx := c.queryIndex
			c.queryIndex++
			rows, err := openNext(ctx, idx)
			if err != nil {
				return nil, nil, -1, err
			}
			c.rows = rows
		}
		if !c.rows.Next() {
			if err := c.rows.Err(); err != nil {
				c.closeRows()
				return nil, nil, -1, err
			}
			c.closeRows()
			continue
		}
		row, columns, err := scanRDBMSRow(c.rows)
		if err != nil {
			// Skip rows that fail to scan/convert rather than aborting the batch.
			continue
		}
		return row, columns, c.queryIndex - 1, nil
	}
}

func collectRDBMSBatch[T any](
	ctx context.Context,
	cursor *rdbmsRowCursor,
	batchSize int,
	queryCount int,
	openQuery func(context.Context, int) (*sql.Rows, error),
	consume func(row map[string]any, columns []string, queryIdx int) (T, bool),
) ([]T, error) {
	items := make([]T, 0, batchSize)
	for len(items) < batchSize {
		row, columns, idx, err := cursor.next(ctx, queryCount, openQuery)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if item, ok := consume(row, columns, idx); ok {
			items = append(items, item)
		}
	}
	return items, nil
}

type rdbmsSyncSession struct {
	rdbmsRowCursor
	label           string
	rowCfg          rdbmsRowConfig
	queries         []string
	queryNames      []string
	orderedFlags    []bool
	fallbackQueries []string
	queryBuilders   []func(context.Context, rdbmsSessionDB) (string, string, error)
	lastDocQuery    int
	lastDocIsAnchor bool
	batchSize       int

	orderColumn       string
	checkpointEnabled bool
	orderable         bool
	resume            *rdbmsResumeCursor
	resumePending     bool
	resumeUpdatedAt   *time.Time
	timeWindow        bool
	isUnknownColumn   func(error) bool
}

func openRDBMSSync(
	ctx context.Context,
	label string,
	rowCfg rdbmsRowConfig,
	openQueries func(context.Context, bool) (rdbmsSessionDB, []rdbmsQuery, error),
	buildSyncQueries func([]rdbmsQuery, SyncRequest, rdbmsSyncMode) []rdbmsSyncQuery,
	syncOrderColumn func(SyncRequest) string,
	batchSize int,
	isUnknownColumn func(error) bool,
	request SyncRequest,
) (SyncSession, error) {
	mode := request.rdbmsMode(rowCfg.idColumn, rowCfg.timestampColumn)
	db, bases, err := openQueries(ctx, mode != rdbmsVerbatim)
	if err != nil {
		return nil, err
	}
	queries := buildSyncQueries(bases, request, mode)
	orderColumn := syncOrderColumn(request)
	session := &rdbmsSyncSession{
		rdbmsRowCursor:    rdbmsRowCursor{db: db},
		label:             label,
		rowCfg:            rowCfg,
		batchSize:         batchSize,
		orderColumn:       orderColumn,
		checkpointEnabled: orderColumn != "",
		lastDocQuery:      -1,
		timeWindow:        mode == rdbmsTimeWindow,
		isUnknownColumn:   isUnknownColumn,
	}
	for _, q := range queries {
		session.queries = append(session.queries, q.sql)
		session.queryNames = append(session.queryNames, q.name)
		session.orderedFlags = append(session.orderedFlags, q.ordered)
		session.fallbackQueries = append(session.fallbackQueries, q.fallback)
		session.queryBuilders = append(session.queryBuilders, q.build)
	}
	if err := session.applyResume(request.Resume); err != nil {
		db.Close()
		return nil, err
	}
	return session, nil
}

func (s *rdbmsSyncSession) queryNameAt(idx int) string {
	if idx >= 0 && idx < len(s.queryNames) {
		return s.queryNames[idx]
	}
	return ""
}

func (s *rdbmsSyncSession) consumeRow(row map[string]any, columns []string, idx int) (SourceDocument, bool) {
	doc, ok := s.rowCfg.rowToSourceDocument(s.queryNameAt(idx), row, columns)
	if !ok || !s.includeResumed(doc, row) {
		return SourceDocument{}, false
	}
	s.lastDocQuery = idx
	// A resume cannot check an anchor without a timestamp, so it gets no checkpoint.
	_, hasTimestamp := s.rowTimestamp(row)
	s.lastDocIsAnchor = hasTimestamp || !s.timeWindow
	return doc, true
}

// NextBatch returns the next RDBMS document batch.
func (s *rdbmsSyncSession) NextBatch(ctx context.Context) (SyncBatch, error) {
	documents, err := collectRDBMSBatch(ctx, &s.rdbmsRowCursor, s.batchSize, len(s.queries), s.openQuery, s.consumeRow)
	if err != nil {
		return SyncBatch{}, err
	}
	if len(documents) == 0 {
		return s.endOfStream()
	}
	return SyncBatch{Documents: documents, Checkpoint: s.batchCheckpoint(documents[len(documents)-1])}, nil
}

// openQuery runs queries[idx]. When a custom SQL query does not expose the
// configured ordering column, it falls back to the unordered query and stops
// checkpointing. A pending resume never falls back.
func (s *rdbmsSyncSession) openQuery(ctx context.Context, idx int) (*sql.Rows, error) {
	query, fallback := s.queries[idx], s.fallbackQueries[idx]
	if build := s.queryBuilders[idx]; build != nil {
		var err error
		if query, fallback, err = build(ctx, s.db); err != nil {
			return nil, fmt.Errorf("%s query failed: %w", s.label, err)
		}
	}
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		if s.orderedFlags[idx] && s.isUnknownColumn(err) {
			if s.resumePending {
				return nil, fmt.Errorf("%s sync resume query lost its ordering column: %w", s.label, ErrSyncResumeInvalid)
			}
			s.checkpointEnabled = false
			rows, err = s.db.QueryContext(ctx, fallback)
			if err != nil {
				return nil, fmt.Errorf("%s query failed: %w", s.label, err)
			}
			s.orderable = false
			return rows, nil
		}
		return nil, fmt.Errorf("%s query failed: %w", s.label, err)
	}
	s.orderable = s.orderedFlags[idx]
	return rows, nil
}

// applyResume positions the session after the last committed batch.
func (s *rdbmsSyncSession) applyResume(checkpoint *SyncCheckpoint) error {
	if checkpoint == nil {
		return nil
	}
	cursor, err := parseRDBMSCursor(checkpoint.Cursor)
	if err != nil {
		return err
	}
	if s.orderColumn == "" || cursor.Order != s.orderColumn {
		return fmt.Errorf("%s sync resume ordering changed from %q to %q: %w", s.label, cursor.Order, s.orderColumn, ErrSyncResumeInvalid)
	}
	idx := -1
	for i, name := range s.queryNames {
		if name == cursor.Query {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%s sync resume query %q no longer exists: %w", s.label, cursor.Query, ErrSyncResumeInvalid)
	}
	if table := s.queryNames[idx]; table != "" && !strings.HasPrefix(cursor.SourceID, s.rowCfg.documentIDPrefix(table)) {
		return fmt.Errorf("%s sync resume anchor %q does not match table-scoped prefix for table %q: %w", s.label, cursor.SourceID, table, ErrSyncResumeInvalid)
	}
	s.queryIndex = idx
	s.resume = &cursor
	s.resumeUpdatedAt = checkpoint.UpdatedAt
	s.resumePending = true
	return nil
}

func (s *rdbmsSyncSession) includeResumed(doc SourceDocument, row map[string]any) bool {
	if !s.resumePending {
		return true
	}
	if s.resume != nil && doc.SourceID == s.resume.SourceID && !s.anchorMoved(row) {
		s.resumePending = false
		return false
	}
	return false
}

// anchorMoved reports whether the anchor changed after its checkpoint. It then
// sorts later in the time window, so a resume would skip the rows that it passed.
func (s *rdbmsSyncSession) anchorMoved(row map[string]any) bool {
	if !s.timeWindow || s.resumeUpdatedAt == nil {
		return false
	}
	updatedAt, ok := s.rowTimestamp(row)
	return !ok || !updatedAt.Equal(*s.resumeUpdatedAt)
}

func (s *rdbmsSyncSession) rowTimestamp(row map[string]any) (time.Time, bool) {
	updatedAt, ok := row[s.rowCfg.timestampColumn].(time.Time)
	return updatedAt, ok
}

func (s *rdbmsSyncSession) batchCheckpoint(doc SourceDocument) *SyncCheckpoint {
	if !s.checkpointEnabled || !s.orderable || !s.lastDocIsAnchor {
		return nil
	}
	updatedAt := doc.UpdatedAt
	return &SyncCheckpoint{
		Cursor:    encodeRDBMSCursor(s.queryNameAt(s.lastDocQuery), s.orderColumn, doc.SourceID),
		SourceID:  doc.SourceID,
		UpdatedAt: &updatedAt,
	}
}

func (s *rdbmsSyncSession) endOfStream() (SyncBatch, error) {
	if s.resumePending {
		anchor := ""
		if s.resume != nil {
			anchor = s.resume.SourceID
		}
		return SyncBatch{}, fmt.Errorf("%s resume anchor %q was not found in the current result: %w", s.label, anchor, ErrSyncResumeInvalid)
	}
	return SyncBatch{}, io.EOF
}

type rdbmsPruneSession struct {
	rdbmsRowCursor
	label     string
	rowCfg    rdbmsRowConfig
	queries   []rdbmsQuery
	batchSize int
}

func openRDBMSPrune(
	ctx context.Context,
	label string,
	rowCfg rdbmsRowConfig,
	openQueries func(context.Context, bool) (rdbmsSessionDB, []rdbmsQuery, error),
	buildSlimQuery func(string) string,
	batchSize int,
) (PruneSession, error) {
	db, bases, err := openQueries(ctx, true)
	if err != nil {
		return nil, err
	}
	queries := make([]rdbmsQuery, 0, len(bases))
	for _, base := range bases {
		queries = append(queries, rdbmsQuery{name: base.name, sql: buildSlimQuery(base.sql)})
	}
	return &rdbmsPruneSession{
		rdbmsRowCursor: rdbmsRowCursor{db: db},
		label:          label,
		rowCfg:         rowCfg,
		queries:        queries,
		batchSize:      batchSize,
	}, nil
}

func (s *rdbmsPruneSession) consumeRow(row map[string]any, columns []string, idx int) (SlimDocument, bool) {
	return SlimDocument{SourceID: s.rowCfg.buildDocumentID(s.queries[idx].name, row, columns)}, true
}

// NextBatch returns the next RDBMS prune snapshot batch.
func (s *rdbmsPruneSession) NextBatch(ctx context.Context) (PruneBatch, error) {
	documents, err := collectRDBMSBatch(ctx, &s.rdbmsRowCursor, s.batchSize, len(s.queries), s.openQuery, s.consumeRow)
	if err != nil {
		return PruneBatch{}, err
	}
	if len(documents) == 0 {
		return PruneBatch{}, io.EOF
	}
	return PruneBatch{Documents: documents}, nil
}

func (s *rdbmsPruneSession) openQuery(ctx context.Context, idx int) (*sql.Rows, error) {
	rows, err := s.db.QueryContext(ctx, s.queries[idx].sql)
	if err != nil {
		return nil, fmt.Errorf("%s query failed: %w", s.label, err)
	}
	return rows, nil
}

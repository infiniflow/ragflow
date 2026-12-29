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

package infinity

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"

	infinity "github.com/infiniflow/infinity-go-sdk"
)

const chunkGroupCount = "ragflow_group_count"
const chunkGroupValuePrefix = "ragflow_group_value_"

func (e *Engine) GroupChunks(ctx context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	groups, err := e.readChunkGroups(ctx, req)
	if err != nil || groups == nil {
		return err
	}
	for _, row := range chunksFromColumnData(groups.Data) {
		count, ok := common.GetInt(row[chunkGroupCount])
		if !ok {
			return fmt.Errorf("missing Infinity chunk group count")
		}
		delete(row, chunkGroupCount)
		if count > 0 {
			for _, field := range req.Fields {
				alias := chunkGroupValuePrefix + field
				if value, ok := row[alias]; ok {
					row[field] = value
					delete(row, alias)
				}
			}
			if err := decodeJSONFields(row); err != nil {
				return err
			}
			if err := visit(types.ChunkGroup{Fields: row, Count: int64(count)}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) readChunkGroups(ctx context.Context, req types.ChunkGroupRequest) (*infinity.QueryResult, error) {
	db, release, err := e.client.checkoutDatabase(ctx, "GroupChunks")
	if err != nil {
		return nil, fmt.Errorf("get Infinity database for chunk grouping: %w", err)
	}
	defer release()

	tableName := buildChunkTableName(req.IndexName, req.DatasetID)
	table, err := db.GetTable(tableName)
	if err != nil {
		var engineErr *infinity.InfinityException
		if errors.As(err, &engineErr) && engineErr.ErrorCode == int(infinity.ErrorCodeTableNotExist) {
			return nil, nil
		}
		if isConnectionLevelError(err) {
			e.client.dropConnectionFor(db, "GroupChunks")
		}
		return nil, fmt.Errorf("open Infinity chunk group table %s: %w", tableName, err)
	}
	columns, err := loadTableColumns(table)
	if err != nil {
		if isConnectionLevelError(err) {
			e.client.dropConnectionFor(db, "GroupChunks")
		}
		return nil, fmt.Errorf("load Infinity chunk group columns: %w", err)
	}
	output, groupBy, castJSON := chunkGroupColumns(req.Fields, columns)

	filter := maps.Clone(req.Filter)
	delete(filter, "kb_id")
	if len(req.RequireAnyField) > 0 {
		var fields []string
		for _, field := range req.RequireAnyField {
			if _, ok := columns[field]; ok {
				fields = append(fields, field)
			}
		}
		if len(fields) == 0 {
			return nil, nil
		}
		filter = map[string]any{"and": []map[string]any{filter, types.AnyChunkFieldExists(fields)}}
	}
	if req.RequireNonEmptyContent {
		if _, ok := columns["content"]; !ok {
			return nil, nil
		}
		filter = map[string]any{"and": []map[string]any{filter, {"exists": "content"}}}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	query := table.Output(append(output, "count(*) AS "+chunkGroupCount))
	if len(groupBy) > 0 {
		query = query.GroupBy(groupBy)
	}
	if condition := equivalentConditionToStr(filter, columns); condition != "" {
		query = query.Filter(condition)
	}
	result, err := query.ToResult()
	if err != nil {
		if isConnectionLevelError(err) {
			e.client.dropConnectionFor(db, "GroupChunks")
		}
		var engineErr *infinity.InfinityException
		if castJSON && errors.As(err, &engineErr) {
			switch infinity.ErrorCode(engineErr.ErrorCode) {
			case infinity.ErrorCodeNotSupported, infinity.ErrorCodeNotSupportedTypeConversion, infinity.ErrorCodeQueryNotSupported:
				return nil, fmt.Errorf("%w: %v", types.ErrChunkGroupingUnsupported, err)
			}
		}
		return nil, fmt.Errorf("group Infinity chunks: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	groups, ok := result.(*infinity.QueryResult)
	if !ok {
		return nil, fmt.Errorf("unexpected Infinity chunk group result type %T", result)
	}
	return groups, nil
}

func chunkGroupColumns(fields []string, columns map[string]struct {
	Type    string
	Default interface{}
}) (output, groupBy []string, castJSON bool) {
	for _, field := range fields {
		column, ok := columns[field]
		if !ok {
			continue
		}
		if strings.EqualFold(column.Type, "json") {
			// Group by the serialized value to keep list order and membership.
			// Infinity binds the cast through its output alias in GROUP BY.
			alias := chunkGroupValuePrefix + field
			groupBy = append(groupBy, alias)
			output = append(output, fmt.Sprintf("cast(%s as varchar) AS %s", field, alias))
			castJSON = true
			continue
		}
		groupBy = append(groupBy, field)
		output = append(output, field)
	}
	return output, groupBy, castJSON
}

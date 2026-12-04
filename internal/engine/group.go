package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"ragflow/internal/engine/types"
)

// ChunkGrouper performs grouping in the document engine. It may report
// ErrChunkGroupingUnsupported before visiting any groups.
type ChunkGrouper interface {
	GroupChunks(context.Context, types.ChunkGroupRequest, types.ChunkGroupVisitor) error
}

// VisitChunkGroups uses native grouping when available. For engines without it,
// each matching row is visited with count one, so callers can use the same reducer.
// The timeout applies to the native read or to each fallback page.
func VisitChunkGroups(ctx context.Context, docEngine DocEngine, req types.ChunkGroupRequest, timeout time.Duration, visit types.ChunkGroupVisitor) error {
	if docEngine == nil {
		return fmt.Errorf("document engine is not initialized")
	}
	if req.IndexName == "" || req.DatasetID == "" || len(req.Fields) == 0 {
		return fmt.Errorf("chunk grouping requires an index, dataset and fields")
	}
	if req.GroupByMember && len(req.Fields) != 1 {
		return fmt.Errorf("chunk grouping by member requires exactly one field")
	}
	if grouper, ok := docEngine.(ChunkGrouper); ok {
		groupCtx, cancel := chunkGroupContext(ctx, timeout)
		err := grouper.GroupChunks(groupCtx, req, visit)
		cancel()
		if !errors.Is(err, types.ErrChunkGroupingUnsupported) {
			return err
		}
	}

	filter := make(map[string]any, len(req.Filter)+2)
	maps.Copy(filter, req.Filter)
	filter["kb_id"] = []string{req.DatasetID}
	if len(req.RequireAnyField) > 0 && (Type(docEngine) == EngineElasticsearch || Type(docEngine) == EngineOpenSearch) {
		filter = map[string]any{"and": []map[string]any{filter, types.AnyChunkFieldExists(req.RequireAnyField)}}
	}
	const pageSize = 1000
	for offset := 0; ; offset += pageSize {
		searchCtx, cancel := chunkGroupContext(ctx, timeout)
		result, err := docEngine.Search(searchCtx, &types.SearchRequest{
			IndexNames:         []string{req.IndexName},
			KbIDs:              []string{req.DatasetID},
			Offset:             offset,
			Limit:              pageSize,
			SelectFields:       req.Fields,
			Filter:             filter,
			IncludeUnavailable: req.IncludeUnavailable,
		})
		cancel()
		if err != nil {
			return err
		}
		if result == nil || len(result.Chunks) == 0 {
			return nil
		}
		for _, row := range result.Chunks {
			if err := visit(types.ChunkGroup{Fields: row, Count: 1}); err != nil {
				return err
			}
		}
		if int64(offset+len(result.Chunks)) >= result.Total {
			return nil
		}
	}
}

func chunkGroupContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(ctx, timeout)
	}
	return ctx, func() {}
}

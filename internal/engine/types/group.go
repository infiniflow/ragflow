package types

import "errors"

var ErrChunkGroupingUnsupported = errors.New("chunk grouping is unsupported")

// ChunkGroupRequest groups a filter-only search within one dataset. Field values
// retain their stored shape, except when grouping a single list field by member.
type ChunkGroupRequest struct {
	IndexName          string
	DatasetID          string
	Filter             map[string]any
	Fields             []string
	RequireAnyField    []string
	IncludeUnavailable bool
	// GroupByMember allows an adapter to group a single list field by individual
	// members. Consumers of this mode only use the union of values, not counts.
	GroupByMember bool
}

type ChunkGroup struct {
	Fields map[string]any
	Count  int64
}

type ChunkGroupVisitor func(ChunkGroup) error

func AnyChunkFieldExists(fields []string) map[string]any {
	clauses := make([]map[string]any, 0, len(fields))
	for _, field := range fields {
		clauses = append(clauses, map[string]any{"exists": field})
	}
	return map[string]any{"or": clauses}
}

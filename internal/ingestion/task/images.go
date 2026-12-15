package task

import (
	"context"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/imageupload"
	"ragflow/internal/ingestion/pipeline"
	"ragflow/internal/parser/parser"
	"ragflow/internal/service/chunkversion"

	"go.uber.org/zap"
)

func (s *PipelineExecutor) prepareImageRun(ctx context.Context, dsl string) (context.Context, func(), error) {
	doc := s.taskCtx.Doc

	// Saved node overrides already contain the effective strategy. Only
	// canvases with references baked into their DSL need a defaults lookup.
	enabled := false
	for _, raw := range doc.ParserConfig {
		params, _ := raw.(map[string]any)
		if params[schema.ImageStrategyKey] == schema.ImageReferences {
			enabled = true
			break
		}
	}
	if !enabled && strings.Contains(dsl, schema.ImageStrategyKey) && strings.Contains(dsl, schema.ImageReferences) {
		graph, err := pipeline.UnwrapCanvasDSL([]byte(dsl))
		if err != nil {
			return ctx, nil, err
		}
		enabled, err = pipeline.ImageReferences(graph, doc.ParserConfig)
		if err != nil {
			return ctx, nil, err
		}
	}
	if !enabled || s.taskCtx.IsDebug() {
		return ctx, func() {}, nil
	}
	ctx = parser.WithInlineImages(ctx)
	run := &imageupload.Run{Task: s.taskCtx.IngestionTask}
	if s.deps.KV != nil {
		run.Cache = s.deps.KV
	}
	index := "ragflow_" + s.taskCtx.Tenant.ID
	var previous []entity.ImageRefOwner
	if doc.ChunkNum > 0 {
		var err error
		previous, err = chunkversion.CollectImageRefs(ctx, s.deps.Engine, index, doc.KbID, doc.ID, nil)
		if err != nil {
			common.Warn("Could not collect previous chunk image references", zap.Error(err))
		}
	}
	return imageupload.WithRun(ctx, run), func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		reclaim := func(refs []entity.ImageRefOwner) error {
			return chunkversion.ReclaimImageRefs(cleanupCtx, s.deps.Engine, index, doc.KbID, doc.ID, refs)
		}
		if err := run.Settle(cleanupCtx, reclaim); err != nil {
			common.Warn("Failed to settle chunk image uploads", zap.Error(err))
		}
		if err := reclaim(previous); err != nil {
			common.Warn("Could not reclaim replaced chunk image references", zap.Error(err))
		}
	}, nil
}

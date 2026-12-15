package task

import (
	"context"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/imageupload"
	"ragflow/internal/service/chunkversion"

	"go.uber.org/zap"
)

func (s *PipelineExecutor) finishImageRun(ctx context.Context, run *imageupload.Run, previous []entity.ImageRefOwner) {
	doc := s.taskCtx.Doc
	index := "ragflow_" + s.taskCtx.Tenant.ID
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
}

//go:build !ee

package knowledge_compile

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/engine"
)

func withKnowledgeCompileLLMProgress(
	ctx context.Context,
	_, _ string,
) (context.Context, func()) {
	return ctx, func() {}
}

// SubmitCompilerLLMJobs preserves pool submission without enterprise progress reporting.
func SubmitCompilerLLMJobs(ctx context.Context, jobs []CompilerJob) error {
	return SubmitCompilerJobs(ctx, jobs)
}

// newWikiPageVersionRecorder returns no recorder in the community edition: wiki
// page history is an enterprise feature, so a compilation never reads or writes
// the page commit chain here.
func newWikiPageVersionRecorder(_ engine.DocEngine, _ *gorm.DB) pageVersionRecorder {
	return nil
}

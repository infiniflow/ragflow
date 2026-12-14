//go:build !ee

package knowledge_compile

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/engine"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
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

// This build keeps no dataset version history, so there is no version to record a
// wiki compile pointer under and no restore that could ask for one. These are the
// implementations the shared ingestion code links against here.
//
// Recording nothing is not a loss: without versions nothing can move the wiki back
// to an earlier pointer, so the pointer the engine holds is always the current one
// and is never replayed.

// RecordWikiActiveVersions is a no-op without dataset versions.
func RecordWikiActiveVersions(context.Context, *gorm.DB, int64, []kccommon.WikiMapActiveState) error {
	return nil
}

// ReplayWikiActiveStates yields no pointer without dataset versions.
func ReplayWikiActiveStates(context.Context, *gorm.DB, string, string, []string, int64) ([]kccommon.WikiMapActiveState, error) {
	return nil, nil
}

// WriteWikiMapActiveStates writes nothing back without dataset versions.
func WriteWikiMapActiveStates(context.Context, *gorm.DB, engine.DocEngine, []kccommon.WikiMapActiveState) error {
	return nil
}

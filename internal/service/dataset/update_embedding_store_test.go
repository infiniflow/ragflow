package dataset

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/service"
)

// vectorlessEngine serves a fixed set of vectorless chunks so the embedding
// switch scan reads every chunk the dataset row counts.
type vectorlessEngine struct {
	recordingChunkStoreEngine
	rows []map[string]interface{}
}

func (e *vectorlessEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	if req.Offset >= len(e.rows) {
		return &types.SearchResult{Total: int64(len(e.rows))}, nil
	}
	end := min(req.Offset+req.Limit, len(e.rows))
	page := make([]map[string]interface{}, 0, end-req.Offset)
	for _, row := range e.rows[req.Offset:end] {
		id, _ := row["id"].(string)
		page = append(page, map[string]interface{}{"id": id, "chunk_id": id})
	}
	return &types.SearchResult{Chunks: page, Total: int64(len(e.rows))}, nil
}

func (e *vectorlessEngine) GetChunk(_ context.Context, _ string, chunkID string, _ []string) (interface{}, error) {
	for _, row := range e.rows {
		if row["id"] == chunkID {
			return row, nil
		}
	}
	return nil, nil
}

type recordingChunkStoreEngine struct {
	fakeChatDocEngine
	calls       int
	baseName    string
	datasetID   string
	vectorSize  int
	parserID    string
	language    string
	vectorSizes []int
	languages   []string
	err         error
	// failCalls limits err to the first N creations; 0 makes it permanent.
	failCalls int
	// onCreate runs at the start of every CreateChunkStore call.
	onCreate func()
	// storeMissing makes ChunkStoreExists report an absent store.
	storeMissing bool
	// probeCalls counts ChunkStoreExists calls; the permission gate must run
	// before the first one.
	probeCalls int
	// cleanupCalls counts chunk deletions made while cleaning up an orphaned
	// store.
	cleanupCalls int
}

// DeleteChunks records the cleanup a deleted dataset's engine data receives.
func (e *recordingChunkStoreEngine) DeleteChunks(context.Context, map[string]interface{}, string, string) (int64, error) {
	e.cleanupCalls++
	return 0, nil
}

func (e *recordingChunkStoreEngine) CreateChunkStore(_ context.Context, baseName, datasetID string, vectorSize int, parserID, language string) error {
	e.calls++
	e.baseName, e.datasetID, e.vectorSize = baseName, datasetID, vectorSize
	e.parserID, e.language = parserID, language
	e.vectorSizes = append(e.vectorSizes, vectorSize)
	e.languages = append(e.languages, language)
	if e.onCreate != nil {
		e.onCreate()
	}
	if e.err != nil && (e.failCalls == 0 || e.calls <= e.failCalls) {
		// The engines write the table before their indexes, so a failed creation
		// leaves a store that ChunkStoreExists already reports as present.
		e.storeMissing = false
		return e.err
	}
	e.storeMissing = false
	return nil
}

func (e *recordingChunkStoreEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	e.probeCalls++
	return !e.storeMissing, nil
}

// An embedding-model change on an empty dataset must prepare the chunk store for
// the new model. Infinity otherwise keeps only the previous model's
// q_<n>_vec column, so both retrieval and the next parse fail on the new one.
func TestUpdateDatasetPreparesChunkStoreForNewEmbeddingModel(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{}
	probes := 0
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(_ context.Context, tenantID, embdID string) (int, error) {
		probes++
		if tenantID != "tenant-1" {
			t.Fatalf("probe tenant = %q, want tenant-1", tenantID)
		}
		if embdID != "BAAI/bge-m3@Builtin" {
			t.Fatalf("probe model = %q, want BAAI/bge-m3@Builtin", embdID)
		}
		return 1024, nil
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err != nil {
		t.Fatalf("UpdateDataset failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if probes != 1 || eng.calls != 1 {
		t.Fatalf("probe calls = %d, chunk store calls = %d, want 1/1", probes, eng.calls)
	}
	if eng.baseName != "ragflow_tenant-1" {
		t.Fatalf("base name = %q, want ragflow_tenant-1", eng.baseName)
	}
	if eng.datasetID != "kb-1" {
		t.Fatalf("dataset id = %q, want kb-1", eng.datasetID)
	}
	if eng.vectorSize != 1024 {
		t.Fatalf("vector size = %d, want 1024", eng.vectorSize)
	}
	if eng.parserID != string(entity.ParserTypeNaive) {
		t.Fatalf("parser id = %q, want %q", eng.parserID, entity.ParserTypeNaive)
	}
}

// A dataset that still holds chunks cannot reinterpret them with a new model, so
// the store must be left alone.
func TestUpdateDatasetKeepsChunkStoreWhenChunksExist(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("chunk_num", 3).Error; err != nil {
		t.Fatalf("seed chunk_num: %v", err)
	}

	eng := &vectorlessEngine{rows: vectorlessChunks(3)}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) {
		t.Fatal("dimension must not be probed when the dataset still has chunks")
		return 0, nil
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 0 {
		t.Fatalf("chunk store calls = %d, want 0", eng.calls)
	}
}

// Re-submitting the current model must not touch the store or the provider.
func TestUpdateDatasetSkipsChunkStoreWhenModelUnchanged(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) {
		t.Fatal("dimension must not be probed when the model is unchanged")
		return 0, nil
	}

	model := "BAAI/bge-large-zh-v1.5@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 0 {
		t.Fatalf("chunk store calls = %d, want 0", eng.calls)
	}
}

// A preparation failure must leave the dataset untouched. The store is prepared
// before the commit, so there is no committed model switch to roll back and no
// state in which the retry would skip the repair.
func TestUpdateDatasetLeavesBindingUntouchedWhenChunkStorePreparationFails(t *testing.T) {
	cases := []struct {
		name string
		// failProbe fails the dimension probe instead of the store creation.
		failProbe bool
	}{
		{name: "probe", failProbe: true},
		{name: "create_store", failProbe: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupDatasetUpdateTestDB(t)
			pushServiceDB(t, db)
			insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

			eng := &recordingChunkStoreEngine{}
			if !tc.failProbe {
				eng.err = errors.New("engine unavailable")
			}
			svc := testDatasetUpdateService(t)
			svc.docEngine = eng
			var probeErr error
			if tc.failProbe {
				probeErr = errors.New("provider unavailable")
			}
			svc.embeddingDimension = func(context.Context, string, string) (int, error) {
				return 1024, probeErr
			}

			model := "BAAI/bge-m3@Builtin"
			ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
			_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
			if err == nil || code != common.CodeServerError {
				t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
			}
			if !strings.Contains(err.Error(), "prepare the chunk store") {
				t.Fatalf("error %q does not name the chunk store preparation", err)
			}
			if strings.Contains(err.Error(), "dataset settings were saved") {
				t.Fatalf("error %q reports saved settings for an update that changed nothing", err)
			}

			var kb entity.Knowledgebase
			if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
				t.Fatalf("reload dataset: %v", err)
			}
			if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
				t.Fatalf("embd_id after failed preparation = %q, want the previous model", kb.EmbdID)
			}
			if kb.TenantEmbdID != nil {
				t.Fatalf("tenant_embd_id after failed preparation = %q, want nil", *kb.TenantEmbdID)
			}

			eng.err = nil
			probeErr = nil
			svc.embeddingDimension = func(context.Context, string, string) (int, error) {
				return 1024, nil
			}
			if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
				t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
			}
			if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
				t.Fatalf("reload dataset: %v", err)
			}
			if kb.EmbdID != model {
				t.Fatalf("embd_id after retry = %q, want %q", kb.EmbdID, model)
			}
			wantCalls := 3
			if tc.failProbe {
				wantCalls = 1
			}
			if eng.calls != wantCalls {
				t.Fatalf("chunk store calls = %d, want %d", eng.calls, wantCalls)
			}
		})
	}
}

func TestEnsureChunkStoreForEmbeddingWithoutEngine(t *testing.T) {
	svc := &DatasetService{}
	if err := svc.ensureChunkStoreForEmbedding(t.Context(), &entity.Knowledgebase{ID: "kb-1"}, "BAAI/bge-m3@Builtin"); err != nil {
		t.Fatalf("ensureChunkStoreForEmbedding without engine = %v, want nil", err)
	}
}

// A dataset deleted while its chunk store is being prepared must not leave the
// store this call created behind: the row is gone, so the store is removed
// again and the update reports the deletion.
func TestEnsureChunkStoreRemovesTheStoreWhenTheDatasetIsDeletedDuringCreation(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	eng := &recordingChunkStoreEngine{}
	eng.onCreate = func() {
		if err := dao.DB.Where("id = ?", "kb-1").Delete(&entity.Knowledgebase{}).Error; err != nil {
			t.Errorf("delete dataset: %v", err)
		}
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }
	err := svc.ensureChunkStoreForEmbedding(t.Context(),
		&entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"}, "BAAI/bge-m3@Builtin")
	if err == nil || !strings.Contains(err.Error(), "deleted") {
		t.Fatalf("ensureChunkStoreForEmbedding = %v, want an error reporting the deleted dataset", err)
	}
	if eng.calls != 1 {
		t.Fatalf("chunk store creations = %d, want 1", eng.calls)
	}
	if eng.cleanupCalls != 1 {
		t.Fatalf("chunk store cleanup calls = %d, want the created store removed again", eng.cleanupCalls)
	}
}

// When the dataset is deleted during a creation that fails twice, the partial
// store from the attempts is still removed before the error is returned.
func TestEnsureChunkStoreRemovesPartialStoreWhenDeletedAndCreationFails(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	eng := &recordingChunkStoreEngine{err: errors.New("index build failed")}
	eng.onCreate = func() {
		if err := dao.DB.Where("id = ?", "kb-1").Delete(&entity.Knowledgebase{}).Error; err != nil {
			t.Errorf("delete dataset: %v", err)
		}
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }
	err := svc.ensureChunkStoreForEmbedding(t.Context(),
		&entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"}, "BAAI/bge-m3@Builtin")
	if err == nil || !strings.Contains(err.Error(), "prepare chunk store") {
		t.Fatalf("ensureChunkStoreForEmbedding = %v, want the creation failure", err)
	}
	if eng.calls != 2 {
		t.Fatalf("chunk store creations = %d, want 2 attempts", eng.calls)
	}
	if eng.cleanupCalls != 1 {
		t.Fatalf("chunk store cleanup calls = %d, want the partial store removed", eng.cleanupCalls)
	}
}

// A client that disconnects while the store is being prepared must not leave
// the dataset on a model whose store was never prepared: the preparation runs
// before the commit, so the cancelled attempt changes nothing and the retry
// repairs the store.
func TestUpdateDatasetRepairsChunkStoreWhenRequestIsCancelledDuringPreparation(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng

	requestCtx, cancelRequest := context.WithCancel(t.Context())
	defer cancelRequest()
	svc.embeddingDimension = func(context.Context, string, string) (int, error) {
		// The probe runs before the transaction, and the client goes away
		// while it is in flight.
		cancelRequest()
		return 0, context.Canceled
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(requestCtx, "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}

	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id after a cancelled request = %q, want the previous model", kb.EmbdID)
	}

	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }
	retryCtx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(retryCtx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 1 {
		t.Fatalf("chunk store calls = %d, want 1 on the retry", eng.calls)
	}
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != model {
		t.Fatalf("embd_id after retry = %q, want %q", kb.EmbdID, model)
	}
}

// The engine fixes the fulltext analyzer when it creates the store, so a model
// switch that also changes the language must prepare with the language the same
// update persists, not the one it replaces.
func TestUpdateDatasetPreparesChunkStoreWithUpdatedLanguage(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	model := "BAAI/bge-m3@Builtin"
	language := "Chinese"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model, Language: &language}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 1 {
		t.Fatalf("chunk store calls = %d, want 1", eng.calls)
	}
	if eng.language != language {
		t.Fatalf("chunk store language = %q, want %q", eng.language, language)
	}

	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.Language == nil || *kb.Language != language {
		t.Fatalf("persisted language = %v, want %q", kb.Language, language)
	}
}

// A store that was never created has to be created after the commit: creating
// it earlier would bake the new analyzer and dimension into a store the row
// keeps even when the update is rejected.
func TestUpdateDatasetCreatesMissingChunkStoreAfterCommit(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	model := "BAAI/bge-m3@Builtin"
	language := "Chinese"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model, Language: &language}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 2 {
		t.Fatalf("chunk store calls = %d, want the new model's store and the still-bound model's column", eng.calls)
	}
	if eng.language != language {
		t.Fatalf("chunk store language = %q, want %q", eng.language, language)
	}
}

// A rejected update must leave an absent store absent, so a later request with
// the original settings still sees a clean state.
func TestUpdateDatasetDoesNotCreateChunkStoreWhenUpdateIsRejected(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	insertDatasetUpdateKB(t, "kb-2", "tenant-1", "Existing")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	model := "BAAI/bge-m3@Builtin"
	duplicate := "Existing"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{Name: &duplicate, EmbeddingModel: &model})
	if err == nil || code != common.CodeDataError {
		t.Fatalf("UpdateDataset = (%d, %v), want a duplicate-name error", code, err)
	}
	if eng.calls != 0 {
		t.Fatalf("chunk store calls = %d, want 0 for a rejected update", eng.calls)
	}

	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id after a rejected update = %q, want the previous model", kb.EmbdID)
	}

	name := "Renamed"
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{Name: &name, EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 2 {
		t.Fatalf("chunk store calls = %d, want 2 on the retry", eng.calls)
	}
}

// Re-submitting the current model is not a model change. Probing the provider
// here would make a rename fail while the provider is down, and the store
// missing in this state cannot come from a failed creation of this update: that
// path restores the previous binding before returning, so the retry is still a
// model change.
func TestUpdateDatasetSkipsMissingChunkStoreWhenModelUnchanged(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) {
		t.Fatal("dimension must not be probed when the model does not change")
		return 0, nil
	}

	model := "BAAI/bge-large-zh-v1.5@Builtin"
	name := "Renamed"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{Name: &name, EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 0 {
		t.Fatalf("chunk store calls = %d, want 0 for an unchanged model", eng.calls)
	}
}

// The switch is committed only after the store is ready. When the creation
// fails, the row still names the previous model, so retrying the same request
// prepares the store again and completes the table the failed attempt left.
func TestUpdateDatasetKeepsPreviousBindingWhenCreationFails(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{
		storeMissing: true,
		err:          errors.New("index creation failed"),
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if !strings.Contains(err.Error(), "the embedding model was not switched") {
		t.Fatalf("error %q does not say the switch failed", err)
	}
	if eng.calls != 2 {
		t.Fatalf("chunk store calls = %d, want two attempts", eng.calls)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the previous model kept", kb.EmbdID)
	}

	// The failed attempt left the table behind. The retry finds the store and
	// repairs it in place instead of creating a fresh one.
	eng.err = nil
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 3 {
		t.Fatalf("chunk store calls = %d, want 3 after the retry", eng.calls)
	}
	if eng.storeMissing {
		t.Fatal("store still missing after the retry")
	}
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != model {
		t.Fatalf("embd_id = %q, want the committed model %q", kb.EmbdID, model)
	}
}

// A transient failure must not reach the client: the second attempt completes
// the store in place and the switch is committed.
func TestUpdateDatasetRetriesCreationBeforeSwitching(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{
		storeMissing: true,
		err:          errors.New("connection reset"),
		failCalls:    1,
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 3 {
		t.Fatalf("chunk store calls = %d, want 3", eng.calls)
	}
	if eng.storeMissing {
		t.Fatal("store still missing after the repair attempt")
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != model {
		t.Fatalf("embd_id = %q, want the committed model %q", kb.EmbdID, model)
	}
}

// A chunk can land between the store creation and the binding switch. The
// conditional switch then leaves the row on the previous model, which is the
// model those chunks were encoded with.
func TestUpdateDatasetKeepsPreviousBindingWhenChunksAppearBeforeSwitch(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	eng.onCreate = func() {
		if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("chunk_num", 2).Error; err != nil {
			t.Errorf("seed concurrent chunk_num: %v", err)
		}
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if !strings.Contains(err.Error(), "the dataset changed while its embedding model was being switched") {
		t.Fatalf("error %q does not report the kept binding", err)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the previous model kept", kb.EmbdID)
	}
	if kb.ChunkNum != 2 {
		t.Fatalf("chunk_num = %d, want the concurrently inserted count 2", kb.ChunkNum)
	}
}

// A chunk can land between the preflight read and the row lock. The dimension
// rule ran against an empty row, so the switch must be rejected and left to a
// retry that evaluates it against the chunks the locked row now holds.
func TestUpdateDatasetRejectsSwitchWhenChunksArriveBeforeTheRowLock(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{}
	eng.onCreate = func() {
		if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("chunk_num", 1).Error; err != nil {
			t.Errorf("seed concurrent chunk_num: %v", err)
		}
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if !strings.Contains(err.Error(), "dataset changed while the embedding model was being prepared") {
		t.Fatalf("error %q does not ask for a retry", err)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the previous model kept", kb.EmbdID)
	}
}

// The recovered tasks are read before the binding moves. When that read fails,
// the row must still name the previous model, so another retry re-enters the
// recovery instead of treating the switch as already done.
func TestUpdateDatasetKeepsBindingWhenPendingTaskReadFails(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	if err := db.Migrator().DropTable(&entity.SyncLogs{}); err != nil {
		t.Fatalf("drop sync_logs: %v", err)
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if !strings.Contains(err.Error(), "the embedding model was not switched") {
		t.Fatalf("error %q does not say the switch failed", err)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the previous model kept", kb.EmbdID)
	}

	if err := db.AutoMigrate(&entity.SyncLogs{}); err != nil {
		t.Fatalf("restore sync_logs: %v", err)
	}
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
	}
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != model {
		t.Fatalf("embd_id = %q, want the committed model %q", kb.EmbdID, model)
	}
}

// A failed embedding probe never reaches CreateChunkStore. The binding was not
// committed either, so a retry after the provider recovers prepares the store
// and switches the model.
func TestUpdateDatasetKeepsPreviousBindingWhenProbeFails(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	probeErr := errors.New("model unavailable")
	svc.embeddingDimension = func(context.Context, string, string) (int, error) {
		return 0, probeErr
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if !strings.Contains(err.Error(), "the embedding model was not switched") {
		t.Fatalf("error %q does not say the switch failed", err)
	}
	if eng.calls != 0 || !eng.storeMissing {
		t.Fatalf("create calls = %d, store missing = %v, want the store untouched", eng.calls, eng.storeMissing)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the previous model kept", kb.EmbdID)
	}

	probeErr = nil
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 2 {
		t.Fatalf("chunk store calls = %d, want 2 on the retry", eng.calls)
	}
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != model {
		t.Fatalf("embd_id = %q, want the committed model %q", kb.EmbdID, model)
	}
}

// A concurrent settings write can name another model while the store is being
// created. The conditional switch is guarded on the previous binding, so it
// must not overwrite that newer selection.
func TestUpdateDatasetKeepsConcurrentBindingWhenSwitchFails(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	eng.onCreate = func() {
		if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("embd_id", "concurrent-model").Error; err != nil {
			t.Errorf("seed concurrent binding: %v", err)
		}
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if !strings.Contains(err.Error(), "the dataset changed while its embedding model was being switched") {
		t.Fatalf("error %q does not report the kept binding", err)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "concurrent-model" {
		t.Fatalf("embd_id = %q, want the concurrent binding kept", kb.EmbdID)
	}
}

// A caller without the update permission reaches the store probes only through
// this embedding-change preflight, so the permission check must run before the
// first probe: otherwise anyone who can read a dataset could tell whether it
// has a chunk store from the response.
func TestUpdateDatasetDeniedCallerCannotProbeChunkStore(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	insertDatasetUpdateTeamMember(t, "member-1", "tenant-1")

	eng := &recordingChunkStoreEngine{}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) {
		t.Fatal("dimension must not be probed for an unauthorized caller")
		return 0, nil
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "member-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	// NormalizeHidden reports a dataset the caller cannot update as missing.
	if err == nil || code != common.CodeNotFound {
		t.Fatalf("UpdateDataset = (%d, %v), want a hidden not-found error", code, err)
	}
	if eng.probeCalls != 0 {
		t.Fatalf("chunk store probes = %d, want 0 for an unauthorized caller", eng.probeCalls)
	}
}

// The syncer wake-ups for newly linked connectors must go out only after the
// chunk store is ready: a task picked up earlier would run against a store
// without the new model's vector column. A failed creation publishes nothing;
// the task rows stay scheduled and the syncer's startup reconciliation runs
// them later.
type recordingSyncTaskPublisher struct {
	engine.MessageQueue
	published    []string
	publishedEar bool
	ready        func() bool
}

func (p *recordingSyncTaskPublisher) PublishSyncerTask(taskID string) error {
	if p.ready != nil && !p.ready() {
		p.publishedEar = true
	}
	p.published = append(p.published, taskID)
	return nil
}

func TestUpdateDatasetPublishesConnectorTasksAfterStoreReady(t *testing.T) {
	cases := []struct {
		name        string
		failCreate  bool
		wantPublish int
	}{
		{name: "creation_fails", failCreate: true, wantPublish: 0},
		{name: "creation_succeeds", failCreate: false, wantPublish: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupDatasetUpdateTestDB(t)
			pushServiceDB(t, db)
			insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
			insertDatasetUpdateConnector(t, "connector-1", "tenant-1")

			ready := false
			eng := &readyTrackingChunkStoreEngine{
				recordingChunkStoreEngine: recordingChunkStoreEngine{storeMissing: true},
				onReady:                   func() { ready = true },
			}
			if tc.failCreate {
				eng.err = errors.New("index creation failed")
			}
			publisher := &recordingSyncTaskPublisher{ready: func() bool { return ready }}
			previous := engine.GetMessageQueueEngine()
			engine.SetMessageQueueEngine(publisher)
			t.Cleanup(func() { engine.SetMessageQueueEngine(previous) })

			svc := testDatasetUpdateService(t)
			svc.docEngine = eng
			svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

			model := "BAAI/bge-m3@Builtin"
			ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
			_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{
				EmbeddingModel: &model,
				Connectors:     &[]service.DatasetConnectorRequest{{ID: "connector-1"}},
			})
			if tc.failCreate {
				if err == nil || code != common.CodeServerError {
					t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
				}
			} else if err != nil || code != common.CodeSuccess {
				t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
			}
			if len(publisher.published) != tc.wantPublish {
				t.Fatalf("published tasks = %v, want %d", publisher.published, tc.wantPublish)
			}
			if publisher.publishedEar {
				t.Fatal("a connector task was published before the chunk store was ready")
			}
		})
	}
}

// readyTrackingChunkStoreEngine marks the store ready only after a creation
// call actually succeeded, which is the point from which syncer wake-ups are
// safe to publish.
type readyTrackingChunkStoreEngine struct {
	recordingChunkStoreEngine
	onReady func()
}

func (e *readyTrackingChunkStoreEngine) CreateChunkStore(ctx context.Context, baseName, datasetID string, vectorSize int, parserID, language string) error {
	err := e.recordingChunkStoreEngine.CreateChunkStore(ctx, baseName, datasetID, vectorSize, parserID, language)
	if err == nil && e.onReady != nil {
		e.onReady()
	}
	return err
}

// A failed post-commit step leaves the connector links and the task rows they
// scheduled committed. The retry re-submits the same links, so it gets no task
// IDs of its own and has to publish the rows the failed attempt left behind.
func TestUpdateDatasetPublishesTasksCommittedByFailedAttempt(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	insertDatasetUpdateConnector(t, "connector-1", "tenant-1")

	// The create path retries once, so both attempts of the first request have
	// to fail for the update to report the error.
	eng := &recordingChunkStoreEngine{
		storeMissing: true,
		err:          errors.New("index creation failed"),
		failCalls:    2,
	}
	publisher := &recordingSyncTaskPublisher{}
	previous := engine.GetMessageQueueEngine()
	engine.SetMessageQueueEngine(publisher)
	t.Cleanup(func() { engine.SetMessageQueueEngine(previous) })

	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	model := "BAAI/bge-m3@Builtin"
	req := service.UpdateDatasetRequest{
		EmbeddingModel: &model,
		Connectors:     &[]service.DatasetConnectorRequest{{ID: "connector-1"}},
	}
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", req); err == nil || code != common.CodeServerError {
		t.Fatalf("first UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if len(publisher.published) != 0 {
		t.Fatalf("published tasks = %v before the store was ready, want none", publisher.published)
	}

	var taskIDs []string
	if err := dao.DB.Model(&entity.SyncLogs{}).Where("kb_id = ?", "kb-1").Pluck("id", &taskIDs).Error; err != nil {
		t.Fatalf("read committed tasks: %v", err)
	}
	if len(taskIDs) != 1 {
		t.Fatalf("committed tasks = %v, want the single task the failed attempt scheduled", taskIDs)
	}

	if _, code, err := svc.UpdateDataset(ctx, "kb-1", req); err != nil || code != common.CodeSuccess {
		t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
	}
	if len(publisher.published) != 1 || publisher.published[0] != taskIDs[0] {
		t.Fatalf("published tasks = %v, want the retry to publish %v", publisher.published, taskIDs)
	}
}

// A retry can find chunks instead of the empty dataset the failed attempt saw.
// Its transaction then commits the switch itself, so no pending binding marks
// the recovery: the rows the earlier attempt left scheduled still need their
// publish, and a later retry that repeats the model never re-enters this path.
func TestUpdateDatasetPublishesTasksWhenRetrySwitchesNonEmptyDataset(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	insertDatasetUpdateConnector(t, "connector-1", "tenant-1")

	eng := &vectorlessEngine{
		recordingChunkStoreEngine: recordingChunkStoreEngine{
			storeMissing: true,
			err:          errors.New("index creation failed"),
			failCalls:    2,
		},
		rows: vectorlessChunks(1),
	}
	publisher := &recordingSyncTaskPublisher{}
	previous := engine.GetMessageQueueEngine()
	engine.SetMessageQueueEngine(publisher)
	t.Cleanup(func() { engine.SetMessageQueueEngine(previous) })

	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }
	stubDimensionProbe(t, 1024, nil)

	model := "BAAI/bge-m3@Builtin"
	req := service.UpdateDatasetRequest{
		EmbeddingModel: &model,
		Connectors:     &[]service.DatasetConnectorRequest{{ID: "connector-1"}},
	}
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", req); err == nil || code != common.CodeServerError {
		t.Fatalf("first UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if len(publisher.published) != 0 {
		t.Fatalf("published tasks = %v before the store was ready, want none", publisher.published)
	}

	var taskIDs []string
	if err := dao.DB.Model(&entity.SyncLogs{}).Where("kb_id = ?", "kb-1").Pluck("id", &taskIDs).Error; err != nil {
		t.Fatalf("read committed tasks: %v", err)
	}
	if len(taskIDs) != 1 {
		t.Fatalf("committed tasks = %v, want the single task the failed attempt scheduled", taskIDs)
	}
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("chunk_num", 1).Error; err != nil {
		t.Fatalf("land a chunk before the retry: %v", err)
	}

	if _, code, err := svc.UpdateDataset(ctx, "kb-1", req); err != nil || code != common.CodeSuccess {
		t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != model {
		t.Fatalf("embd_id = %q, want the in-transaction switch to %q", kb.EmbdID, model)
	}
	if len(publisher.published) != 1 || publisher.published[0] != taskIDs[0] {
		t.Fatalf("published tasks = %v, want the retry to publish %v", publisher.published, taskIDs)
	}
}

// The saved PageRank has to reach the chunk store even when a later step
// fails: a retry re-submits the same value, finds it persisted already, and
// schedules no propagation of its own.
func TestUpdateDatasetPropagatesPagerankWhenPendingTaskReadFails(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &pagerankRecordingEngine{
		recordingChunkStoreEngine: recordingChunkStoreEngine{storeMissing: true},
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	if err := db.Migrator().DropTable(&entity.SyncLogs{}); err != nil {
		t.Fatalf("drop sync_logs: %v", err)
	}

	model := "BAAI/bge-m3@Builtin"
	pagerank := int64(30)
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{
		EmbeddingModel: &model,
		Pagerank:       &pagerank,
	})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want the pending-task read to fail the request", code, err)
	}
	if eng.updateChunksCalls != 1 {
		t.Fatalf("pagerank updates = %d, want the saved value propagated before the failed step", eng.updateChunksCalls)
	}
}

// A connector-only request can fail after its transaction committed the links
// and the task rows. The retry resubmits links that already exist, so no task
// IDs come out of it: the pending rows of the failed attempt still have to be
// published once the propagation that failed first is persisted.
func TestUpdateDatasetPublishesConnectorOnlyTasksAfterPagerankFailure(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	insertDatasetUpdateConnector(t, "connector-1", "tenant-1")

	eng := &pagerankRecordingEngine{
		recordingChunkStoreEngine: recordingChunkStoreEngine{storeMissing: true},
		updateChunksErr:           errors.New("pagerank write failed"),
	}
	publisher := &recordingSyncTaskPublisher{}
	previous := engine.GetMessageQueueEngine()
	engine.SetMessageQueueEngine(publisher)
	t.Cleanup(func() { engine.SetMessageQueueEngine(previous) })
	var publishedAtWrite []int
	eng.onUpdate = func() { publishedAtWrite = append(publishedAtWrite, len(publisher.published)) }

	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	pagerank := int64(30)
	req := service.UpdateDatasetRequest{
		Connectors: &[]service.DatasetConnectorRequest{{ID: "connector-1"}},
		Pagerank:   &pagerank,
	}
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", req); err == nil || code != common.CodeServerError {
		t.Fatalf("first UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if len(publisher.published) != 0 {
		t.Fatalf("published tasks = %v before the propagation failed, want none", publisher.published)
	}

	var taskIDs []string
	if err := dao.DB.Model(&entity.SyncLogs{}).Where("kb_id = ?", "kb-1").Pluck("id", &taskIDs).Error; err != nil {
		t.Fatalf("read committed tasks: %v", err)
	}
	if len(taskIDs) != 1 {
		t.Fatalf("committed tasks = %v, want the single task the failed attempt scheduled", taskIDs)
	}

	eng.updateChunksErr = nil
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", req); err != nil || code != common.CodeSuccess {
		t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.updateChunksCalls != 2 {
		t.Fatalf("propagation writes = %d, want one per attempt so the retry repairs the failed write", eng.updateChunksCalls)
	}
	if len(publishedAtWrite) != 2 || publishedAtWrite[1] != 0 {
		t.Fatalf("tasks published at each write = %v, want the retry's propagation to run before any publish", publishedAtWrite)
	}
	if len(publisher.published) != 1 || publisher.published[0] != taskIDs[0] {
		t.Fatalf("published tasks = %v, want the retry to publish %v", publisher.published, taskIDs)
	}
}

// A save that repeats the stored PageRank and schedules a task of its own is
// not a retry of a failed attempt: the propagation must stay tied to the value
// change instead of rewriting every chunk on each connector attach.
func TestUpdateDatasetKeepsRepeatedPagerankWithoutARetry(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("pagerank", 30).Error; err != nil {
		t.Fatalf("seed pagerank: %v", err)
	}
	insertDatasetUpdateConnector(t, "connector-1", "tenant-1")

	eng := &pagerankRecordingEngine{}
	publisher := &recordingSyncTaskPublisher{}
	previous := engine.GetMessageQueueEngine()
	engine.SetMessageQueueEngine(publisher)
	t.Cleanup(func() { engine.SetMessageQueueEngine(previous) })

	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	pagerank := int64(30)
	req := service.UpdateDatasetRequest{
		Connectors: &[]service.DatasetConnectorRequest{{ID: "connector-1"}},
		Pagerank:   &pagerank,
	}
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", req); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.updateChunksCalls != 0 {
		t.Fatalf("propagation writes = %d, want none for an unchanged PageRank", eng.updateChunksCalls)
	}
	if len(publisher.published) != 1 {
		t.Fatalf("published tasks = %v, want the task of this request", publisher.published)
	}
}

// A retry of a failed connector-only save can also add another connector: the
// new link schedules a task of its own while the row the failed attempt
// committed is still pending. Both publish, so the propagation is repeated too.
func TestUpdateDatasetRepairsPagerankWhenTheRetryAddsAConnector(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	insertDatasetUpdateConnector(t, "connector-1", "tenant-1")
	insertDatasetUpdateConnector(t, "connector-2", "tenant-1")

	eng := &pagerankRecordingEngine{
		recordingChunkStoreEngine: recordingChunkStoreEngine{storeMissing: true},
		updateChunksErr:           errors.New("pagerank write failed"),
	}
	publisher := &recordingSyncTaskPublisher{}
	previous := engine.GetMessageQueueEngine()
	engine.SetMessageQueueEngine(publisher)
	t.Cleanup(func() { engine.SetMessageQueueEngine(previous) })
	var publishedAtWrite []int
	eng.onUpdate = func() { publishedAtWrite = append(publishedAtWrite, len(publisher.published)) }

	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) { return 1024, nil }

	pagerank := int64(30)
	first := service.UpdateDatasetRequest{
		Connectors: &[]service.DatasetConnectorRequest{{ID: "connector-1"}},
		Pagerank:   &pagerank,
	}
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", first); err == nil || code != common.CodeServerError {
		t.Fatalf("first UpdateDataset = (%d, %v), want a server error", code, err)
	}

	eng.updateChunksErr = nil
	retry := service.UpdateDatasetRequest{
		Connectors: &[]service.DatasetConnectorRequest{{ID: "connector-1"}, {ID: "connector-2"}},
		Pagerank:   &pagerank,
	}
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", retry); err != nil || code != common.CodeSuccess {
		t.Fatalf("retry UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.updateChunksCalls != 2 {
		t.Fatalf("propagation writes = %d, want the retry to repeat the failed write", eng.updateChunksCalls)
	}
	if len(publishedAtWrite) != 2 || publishedAtWrite[1] != 0 {
		t.Fatalf("tasks published at each write = %v, want the retry's propagation to run before any publish", publishedAtWrite)
	}
	if len(publisher.published) != 2 {
		t.Fatalf("published tasks = %v, want the scheduled and the recovered task", publisher.published)
	}
}

// A retry re-applies the PageRank against the weight the row currently holds.
// A newer save that moved the row may have failed to propagate its own target,
// so the retry repairs the chunks with the current weight instead of replaying
// the stale one it captured.
func TestUpdateDatasetRetryRepairsWithCurrentPagerankAfterANewerSave(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("pagerank", 10).Error; err != nil {
		t.Fatalf("seed pagerank: %v", err)
	}
	eng := &pagerankRecordingEngine{}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	captured := datasetPagerankUpdate{value: 10, index: "ragflow_tenant-1", datasetID: "kb-1"}
	if err := svc.reapplyRetryPagerank(ctx, "kb-1", captured); err != nil {
		t.Fatalf("reapplyRetryPagerank = %v, want the captured weight re-applied while the row holds it", err)
	}
	if len(eng.written) != 1 || eng.written[0] != int64(10) {
		t.Fatalf("written weights = %v, want the captured 10", eng.written)
	}
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("pagerank", 20).Error; err != nil {
		t.Fatalf("move pagerank: %v", err)
	}
	if err := svc.reapplyRetryPagerank(ctx, "kb-1", captured); err != nil {
		t.Fatalf("reapplyRetryPagerank = %v, want the current weight repaired", err)
	}
	if len(eng.written) != 2 || eng.written[0] != int64(10) || eng.written[1] != int64(20) {
		t.Fatalf("written weights = %v, want 10 then the current 20, never a replay of the captured 10", eng.written)
	}
}

// A read of the row that fails after the write succeeded must not leave the
// chunks on the older weight: the read is retried, sees the weight a concurrent
// save moved the row to, and the repair re-applies that current weight.
func TestUpdateDatasetRetryRetriesAPostWriteReadFailure(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("pagerank", 10).Error; err != nil {
		t.Fatalf("seed pagerank: %v", err)
	}
	eng := &pagerankRecordingEngine{}
	wrote := false
	eng.onUpdate = func() {
		if wrote {
			return
		}
		wrote = true
		if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("pagerank", 20).Error; err != nil {
			t.Errorf("move pagerank: %v", err)
		}
	}
	postWriteReads := 0
	if err := db.Callback().Query().Before("gorm:query").Register("test:fail_post_write_read", func(tx *gorm.DB) {
		if tx.Statement.Table != "knowledgebase" || !wrote || postWriteReads > 0 {
			return
		}
		postWriteReads++
		tx.AddError(errors.New("post-write read failed"))
	}); err != nil {
		t.Fatalf("register query failure: %v", err)
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	captured := datasetPagerankUpdate{value: 10, index: "ragflow_tenant-1", datasetID: "kb-1"}
	if err := svc.reapplyRetryPagerank(ctx, "kb-1", captured); err != nil {
		t.Fatalf("reapplyRetryPagerank = %v, want the retried read to recover and repair the newer weight", err)
	}
	if postWriteReads != 1 {
		t.Fatalf("post-write read failures injected = %d, want 1", postWriteReads)
	}
	if len(eng.written) != 2 || eng.written[0] != int64(10) || eng.written[1] != int64(20) {
		t.Fatalf("written weights = %v, want 10 then the newer 20 after the read recovered", eng.written)
	}
}

// A concurrent save on another instance can commit a new weight between the
// retry's read and its write: the older write then lands after the newer
// propagation, so the retry re-reads the row and re-applies the newer weight.
func TestUpdateDatasetRetryRepairsAPagerankMovedDuringItsWrite(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("pagerank", 10).Error; err != nil {
		t.Fatalf("seed pagerank: %v", err)
	}
	eng := &pagerankRecordingEngine{}
	moved := false
	eng.onUpdate = func() {
		if moved {
			return
		}
		moved = true
		if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("pagerank", 20).Error; err != nil {
			t.Errorf("move pagerank: %v", err)
		}
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	captured := datasetPagerankUpdate{value: 10, index: "ragflow_tenant-1", datasetID: "kb-1"}
	if err := svc.reapplyRetryPagerank(ctx, "kb-1", captured); err != nil {
		t.Fatalf("reapplyRetryPagerank = %v, want the newer weight re-applied", err)
	}
	if len(eng.written) != 2 || eng.written[0] != int64(10) || eng.written[1] != int64(20) {
		t.Fatalf("written weights = %v, want 10 then the newer 20", eng.written)
	}
}

// pagerankRecordingEngine reports PageRank support and records the propagation
// writes the update schedules.
type pagerankRecordingEngine struct {
	recordingChunkStoreEngine
	updateChunksCalls int
	updateChunksErr   error
	// written holds the value each propagation wrote: the weight, or "remove"
	// for a cleared PageRank.
	written []interface{}
	// onUpdate observes each write, e.g. how many tasks had been published
	// when the propagation ran.
	onUpdate func()
}

func (e *pagerankRecordingEngine) SupportsPageRank() bool { return true }

func (e *pagerankRecordingEngine) UpdateChunks(_ context.Context, _ map[string]interface{}, updates map[string]interface{}, _, _ string) error {
	e.updateChunksCalls++
	if value, ok := updates[common.PAGERANK_FLD]; ok {
		e.written = append(e.written, value)
	} else if _, ok := updates["remove"]; ok {
		e.written = append(e.written, "remove")
	}
	if e.onUpdate != nil {
		e.onUpdate()
	}
	return e.updateChunksErr
}

// The transaction accepts the switch only when the plan prepared that model. A
// plan that ran while the dataset still had chunks prepared nothing, so the
// switch it would commit has no vector column behind it.
func TestChunkStorePlanCoversOnlyTheModelItPrepared(t *testing.T) {
	model := "BAAI/bge-m3@Builtin"
	cases := []struct {
		name string
		plan chunkStorePlan
		want bool
	}{
		{name: "nothing_prepared"},
		{name: "existing_store_extended", plan: chunkStorePlan{storeExists: true, preparedEmbdID: model}, want: true},
		{name: "missing_store_scheduled", plan: chunkStorePlan{createEmbdID: model}, want: true},
		{name: "another_model_prepared", plan: chunkStorePlan{storeExists: true, preparedEmbdID: "other@Builtin"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.plan.covers(model); got != tc.want {
				t.Fatalf("covers(%q) = %v, want %v", model, got, tc.want)
			}
		})
	}
}

// A store created for the model being switched to must also accept the
// still-bound model: the switch can fail after the creation, and the row then
// keeps naming the previous model. A table that only declared the new model's
// vector column rejects both the previous model's inserts and its searches.
// The still-bound model's column is declared first, so no insert racing the
// switch reaches a store that lacks the column of the model the row names.
func TestUpdateDatasetCreatesMissingStoreUsableByPreviousModelWhenSwitchFails(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(_ context.Context, _, embdID string) (int, error) {
		if embdID == "BAAI/bge-large-zh-v1.5@Builtin" {
			return 384, nil
		}
		return 1024, nil
	}
	if err := db.Migrator().DropTable(&entity.SyncLogs{}); err != nil {
		t.Fatalf("drop sync_logs: %v", err)
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the previous model kept", kb.EmbdID)
	}
	if len(eng.vectorSizes) != 2 || eng.vectorSizes[0] != 384 || eng.vectorSizes[1] != 1024 {
		t.Fatalf("chunk store vector sizes = %v, want the still-bound model's 384 column then the new model's 1024 column", eng.vectorSizes)
	}
}

// singleDimensionChunkStoreEngine is a store that holds one vector dimension
// at a time, like SereneDB's tenant-wide chunk table.
type singleDimensionChunkStoreEngine struct {
	*recordingChunkStoreEngine
}

func (e *singleDimensionChunkStoreEngine) ChunkStoreSingleDimension() bool { return true }

// A single-dimension store created for the still-bound model would fix that
// dimension and reject the requested one on every retry, so a missing store is
// created for the requested model directly and the switch commits.
func TestUpdateDatasetCreatesSingleDimensionStoreForRequestedModel(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	rec := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = &singleDimensionChunkStoreEngine{recordingChunkStoreEngine: rec}
	svc.embeddingDimension = func(_ context.Context, _, embdID string) (int, error) {
		if embdID == "BAAI/bge-large-zh-v1.5@Builtin" {
			return 384, nil
		}
		return 1024, nil
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != model {
		t.Fatalf("embd_id = %q, want the requested model %q", kb.EmbdID, model)
	}
	if len(rec.vectorSizes) != 1 || rec.vectorSizes[0] != 1024 {
		t.Fatalf("chunk store vector sizes = %v, want only the requested model's 1024 store", rec.vectorSizes)
	}
}

// A failed creation request does not prove the still-bound model lost its
// vector column: the engine can fail before the DDL (a catalog check) as well
// as after it. The error must report the column state as unknown instead of
// asserting that the bound model has no column.
func TestUpdateDatasetSingleDimensionCreationFailureReportsUnknownColumnState(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	rec := &recordingChunkStoreEngine{storeMissing: true, err: errors.New("serenedb: check vector column q_1024_vec: connection reset")}
	svc := testDatasetUpdateService(t)
	svc.docEngine = &singleDimensionChunkStoreEngine{recordingChunkStoreEngine: rec}
	svc.embeddingDimension = func(_ context.Context, _, embdID string) (int, error) {
		if embdID == "BAAI/bge-large-zh-v1.5@Builtin" {
			return 384, nil
		}
		return 1024, nil
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if !strings.Contains(err.Error(), "whether the still-bound model BAAI/bge-large-zh-v1.5@Builtin still has a vector column in it is unknown") {
		t.Fatalf("error %q does not report the bound model's column state as unknown", err)
	}
	if strings.Contains(err.Error(), "has no vector column in it until a retry") {
		t.Fatalf("error %q asserts the bound model lost its vector column without verifying it", err)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the previous model kept", kb.EmbdID)
	}
}

// Creation succeeded but the dataset row check after it failed: the store was
// already written, so the error must not claim it was left untouched and must
// report the vector column state as unknown.
func TestUpdateDatasetSingleDimensionPostCreationReadFailureReportsUnknownColumnState(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	var failReads atomic.Bool
	rec := &recordingChunkStoreEngine{storeMissing: true}
	rec.onCreate = func() { failReads.Store(true) }
	db.Callback().Query().Before("gorm:query").Register("dataset:fail_kb_read_after_create", func(tx *gorm.DB) {
		if failReads.Load() && tx.Statement != nil && tx.Statement.Table == "knowledgebase" {
			tx.AddError(errors.New("injected read failure"))
		}
	})

	svc := testDatasetUpdateService(t)
	svc.docEngine = &singleDimensionChunkStoreEngine{recordingChunkStoreEngine: rec}
	svc.embeddingDimension = func(_ context.Context, _, embdID string) (int, error) {
		if embdID == "BAAI/bge-large-zh-v1.5@Builtin" {
			return 384, nil
		}
		return 1024, nil
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if !strings.Contains(err.Error(), "could not be created or verified") ||
		!strings.Contains(err.Error(), "whether the still-bound model BAAI/bge-large-zh-v1.5@Builtin still has a vector column in it is unknown") {
		t.Fatalf("error %q does not report the unverified store state", err)
	}
	if strings.Contains(err.Error(), "left untouched") {
		t.Fatalf("error %q claims the store was untouched after creation succeeded", err)
	}
}

// A failure before any DDL ran (an unprobeable requested model) leaves a
// single-dimension store untouched. The error must not claim the still-bound
// model lost its vector column, while still warning that settings were saved.
func TestUpdateDatasetSingleDimensionPreDDLFailureDoesNotClaimMissingColumn(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	rec := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = &singleDimensionChunkStoreEngine{recordingChunkStoreEngine: rec}
	svc.embeddingDimension = func(_ context.Context, _, embdID string) (int, error) {
		if embdID == "BAAI/bge-large-zh-v1.5@Builtin" {
			return 384, nil
		}
		return 0, errors.New("embedding provider unreachable")
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if strings.Contains(err.Error(), "has no vector column") {
		t.Fatalf("error %q claims the bound model lost its vector column before any DDL ran", err)
	}
	if !strings.Contains(err.Error(), "dataset settings were saved") || !strings.Contains(err.Error(), "left untouched") {
		t.Fatalf("error %q does not report the partial save and the untouched store", err)
	}
	if len(rec.vectorSizes) != 0 {
		t.Fatalf("CreateChunkStore calls = %v, want none before the probe succeeded", rec.vectorSizes)
	}
}

// A still-bound model whose dimension cannot be probed cannot encode a chunk
// anyway, so it must not block switching away from it: the switch proceeds and
// the store is created for the new model alone.
func TestUpdateDatasetSkipsUnprobeablePreviousModelColumn(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(_ context.Context, _, embdID string) (int, error) {
		if embdID == "BAAI/bge-large-zh-v1.5@Builtin" {
			return 0, errors.New("previous provider is gone")
		}
		return 1024, nil
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != model {
		t.Fatalf("embd_id = %q, want the committed model %q", kb.EmbdID, model)
	}
	if len(eng.vectorSizes) != 1 || eng.vectorSizes[0] != 1024 {
		t.Fatalf("chunk store vector sizes = %v, want only the new model's 1024 column", eng.vectorSizes)
	}
}

// A creation failure after the still-bound model's dimension was probed aborts
// the switch before the new model's store is created: the row keeps the old
// model, and the retry repeats the same preparation instead of committing a
// switch that leaves the bound model without its vector column.
func TestUpdateDatasetAbortsSwitchWhenPreviousModelPreparationFails(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{
		storeMissing: true,
		err:          errors.New("column creation failed"),
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(_ context.Context, _, embdID string) (int, error) {
		if embdID == "BAAI/bge-large-zh-v1.5@Builtin" {
			return 384, nil
		}
		return 1024, nil
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a server error", code, err)
	}
	if !strings.Contains(err.Error(), "still-bound embedding model") {
		t.Fatalf("error %q does not name the still-bound model", err)
	}
	if eng.calls != 2 {
		t.Fatalf("chunk store calls = %d, want the two attempts for the still-bound model only", eng.calls)
	}
	for i, size := range eng.vectorSizes {
		if size != 384 {
			t.Fatalf("chunk store vector sizes = %v (call %d = %d), want only the still-bound model's 384 column", eng.vectorSizes, i, size)
		}
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the previous model kept", kb.EmbdID)
	}
}

// A language edit committed between this request's transaction and the store
// creation must reach the analyzer the store is created with: engines fix it
// at creation, and the row already names the new language.
func TestUpdateDatasetCreatesMissingStoreWithALanguageEditCommittedDuringTheProbe(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")

	eng := &recordingChunkStoreEngine{storeMissing: true}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	probed := false
	svc.embeddingDimension = func(context.Context, string, string) (int, error) {
		if !probed {
			probed = true
			if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("language", "Chinese").Error; err != nil {
				t.Errorf("commit concurrent language edit: %v", err)
			}
		}
		return 1024, nil
	}

	model := "BAAI/bge-m3@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	if len(eng.languages) == 0 || eng.languages[0] != "Chinese" {
		t.Fatalf("chunk store languages = %v, want the committed Chinese analyzer", eng.languages)
	}
}

// A tenant model alias is persisted as its resolved model id. Resubmitting
// that alias for a rename is not a model change: it must neither probe the
// provider nor prepare the chunk store.
func TestUpdateDatasetSkipsStoreWhenResubmittedAliasResolvesToTheStoredModel(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Original")
	insertDatasetUpdateModelProvider(t, "provider-1", "tenant-1", "ZHIPU-AI")
	insertDatasetUpdateModelInstance(t, "instance-1", "provider-1", "test")
	insertDatasetUpdateTenantModel(t, "aabbccdd11223344aabbccdd11223344", "provider-1", "instance-1", "embedding-2", int(entity.ModelTypeEmbedding))
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").
		Update("embd_id", "aabbccdd11223344aabbccdd11223344").Error; err != nil {
		t.Fatalf("seed stored model id: %v", err)
	}

	eng := &recordingChunkStoreEngine{}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	svc.embeddingDimension = func(context.Context, string, string) (int, error) {
		t.Fatal("dimension must not be probed when the alias resolves to the stored model")
		return 0, nil
	}

	model := "embedding-2@test@ZHIPU-AI"
	name := "Renamed"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{Name: &name, EmbeddingModel: &model}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset = (%d, %v), want success", code, err)
	}
	if eng.calls != 0 {
		t.Fatalf("chunk store calls = %d, want 0 for an alias of the stored model", eng.calls)
	}
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").Take(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.Name != name {
		t.Fatalf("name = %q, want %q", kb.Name, name)
	}
}

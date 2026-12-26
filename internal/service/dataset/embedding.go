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

package dataset

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/task"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"

	enginetypes "ragflow/internal/engine/types"

	"go.uber.org/zap"
)

// embeddingCheckSample is one sampled chunk with its stored vector, used by the
// embedding availability check.
type embeddingCheckSample struct {
	ChunkID     string
	DocID       string
	DocName     string
	VectorField string
	Vector      []float64
	Content     string
	Title       string
	TitleWeight float64
}

var errNoEmbeddingCheckSamples = errors.New("No embedded chunks are available to compare.")

// CheckEmbedding verifies that a candidate embedding model is compatible with a
// dataset's existing vectors (the standard "switch embedding model" validation).
// It is independent of the retired RunIndex/graph_rag_queue scheduling path.
func (d *DatasetService) CheckEmbedding(ctx context.Context, datasetID string, req *service.CheckEmbeddingRequest) (*service.EmbeddingCheckResponse, common.ErrorCode, error) {
	if datasetID == "" {
		return nil, common.CodeDataError, errors.New(`lack of "Dataset ID"`)
	}
	if err := service.CheckDatasetRole(ctx, permission.ActionWrite); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationUse); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	kb, err := d.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, common.CodeDataError, errors.New("invalid Dataset ID")
		}
		return nil, common.CodeServerError, fmt.Errorf("failed to get dataset %s: %w", datasetID, err)
	}

	if req == nil || strings.TrimSpace(req.EmbeddingID) == "" {
		return nil, common.CodeDataError, errors.New("`embd_id` is required")
	}
	embeddingID := strings.TrimSpace(req.EmbeddingID)
	if d.docEngine == nil {
		return nil, common.CodeServerError, errors.New("doc engine not initialized")
	}

	checkNum := defaultEmbeddingCheckNum
	if req.CheckNum != nil {
		checkNum = *req.CheckNum
	}
	if checkNum <= 0 {
		checkNum = defaultEmbeddingCheckNum
	}

	samples, err := d.sampleRandomChunksWithVectors(ctx, kb.TenantID, datasetID, checkNum)
	if err != nil {
		if errors.Is(err, errNoEmbeddingCheckSamples) {
			return &service.EmbeddingCheckResponse{
				Summary: service.EmbeddingCheckSummaryFromSimilarity(datasetID, embeddingID, service.EmbeddingSimilarity{}),
			}, common.CodeDataError, err
		}
		return nil, common.CodeServerError, err
	}
	if len(samples) == 0 {
		return &service.EmbeddingCheckResponse{
			Summary: service.EmbeddingCheckSummaryFromSimilarity(datasetID, embeddingID, service.EmbeddingSimilarity{}),
			Results: nil,
		}, common.CodeSuccess, nil
	}

	// The same stored text and vector are used for every model group attempt.
	type embeddingCheckRun struct {
		results            []service.EmbeddingCheckResult
		pairs              []service.EmbeddingVectorPair
		sawTitleAndContent bool
		currentDimension   int
		candidateDimension int
	}
	runCheck := func(ctx context.Context, embeddingModel *modelModule.EmbeddingModel) (embeddingCheckRun, common.ErrorCode, error) {
		run := embeddingCheckRun{
			results: make([]service.EmbeddingCheckResult, 0, len(samples)),
			pairs:   make([]service.EmbeddingVectorPair, 0, len(samples)),
		}
		encoder := task.NewEmbeddingEncoder(embeddingModel)
		for _, sample := range samples {
			// EmbedChunkText reproduces the ingestion-time text, truncation and
			// title weighting, so the candidate vector is directly comparable
			// with the stored one.
			_, vector, err := component.EmbedChunkText(ctx, encoder, sample.Title, sample.Content, sample.TitleWeight)
			if err != nil {
				return run, common.CodeServerError, err
			}
			if len(vector) == 0 {
				continue
			}
			if sample.TitleWeight != 0 && strings.TrimSpace(sample.Title) != "" {
				run.sawTitleAndContent = true
			}

			pair := service.EmbeddingVectorPair{CandidateContent: vector, Reference: sample.Vector}
			sim, _, invErr := pair.Similarity()
			if invErr != nil {
				var mismatch *service.EmbeddingDimensionMismatchError
				if errors.As(invErr, &mismatch) {
					run.currentDimension = mismatch.Current
					run.candidateDimension = mismatch.Candidate
					return run, common.CodeDataError, invErr
				}
				return run, common.CodeServerError, invErr
			}
			run.pairs = append(run.pairs, pair)
			run.results = append(run.results, service.EmbeddingCheckResult{
				ChunkID:     sample.ChunkID,
				DocID:       sample.DocID,
				DocName:     sample.DocName,
				VectorField: sample.VectorField,
				VectorDim:   len(sample.Vector),
				CosSim:      sim,
			})
		}
		return run, common.CodeSuccess, nil
	}

	// Group failover: a gp- reference whose member fails the check flips
	// inactive and the whole check replays once on the next member.
	var (
		run      embeddingCheckRun
		lastCode common.ErrorCode
	)
	err = dao.InvokeWithGroupFailover(ctx, dao.DB, kb.TenantID, entity.ModelTypeEmbedding, embeddingID,
		func(ctx context.Context) (*modelModule.EmbeddingModel, error) {
			return service.NewModelFactory().NewEmbeddingModel(permission.WithTenantID(ctx, kb.TenantID), embeddingID)
		}, nil,
		func(ctx context.Context, embeddingModel *modelModule.EmbeddingModel) error {
			r, code, invErr := runCheck(ctx, embeddingModel)
			run = r
			lastCode = code
			if invErr != nil {
				return invErr
			}
			return nil
		},
		func(m *modelModule.EmbeddingModel) string { return m.ModelID },
		func(error) bool {
			// A model with a different dimension is a compatibility verdict.
			return lastCode == common.CodeServerError
		})
	if err != nil {
		if run.currentDimension > 0 {
			return &service.EmbeddingCheckResponse{
				Summary:          service.EmbeddingCheckSummaryFromSimilarity(datasetID, embeddingID, service.EmbeddingSimilarity{Sampled: len(samples)}),
				CurrentDimension: run.currentDimension, CandidateDimension: run.candidateDimension,
			}, lastCode, err
		}
		if lastCode == 0 {
			// Resolution failed — same mapping as before failover existed.
			return nil, common.CodeDataError, err
		}
		return nil, lastCode, err
	}

	similarity, simErr := service.CompareEmbeddingVectorPairs(run.pairs)
	if simErr != nil {
		return nil, common.CodeDataError, simErr
	}
	similarity.Sampled = len(samples)
	if run.sawTitleAndContent {
		similarity.MatchMode = "title_and_content"
	}
	summary := service.EmbeddingCheckSummaryFromSimilarity(datasetID, embeddingID, similarity)
	response := &service.EmbeddingCheckResponse{Summary: summary, Results: run.results}
	if similarity.Valid == 0 {
		return response, common.CodeDataError, errNoEmbeddingCheckSamples
	}
	if summary.AvgCosSim >= service.EmbeddingModelSimilarityThreshold {
		return response, common.CodeSuccess, nil
	}
	return response, common.CodeNotEffective, fmt.Errorf("Embedding model switch failed: the average similarity between old and new vectors must be above %.1f.", service.EmbeddingModelSimilarityThreshold)
}

// embeddingSwitchProbeText is the input the switch check encodes to learn the
// candidate model's dimension. Only a non-empty string is required: the vector
// length is a property of the model, not of the text.
const embeddingSwitchProbeText = "dimension probe"

// embeddingDimensionProbe measures the vector a candidate model produces. It is
// a package variable so a test can answer without reaching a provider; the
// production implementation resolves the tenant's model the same way
// CheckEmbedding does.
var embeddingDimensionProbe = probeEmbeddingDimension

func probeEmbeddingDimension(ctx context.Context, tenantID, embeddingID string) (int, error) {
	// Group failover: a gp- reference whose member fails the probe call
	// flips inactive and retries once on the next member.
	var dimension int
	err := dao.InvokeWithGroupFailover(ctx, dao.DB, tenantID, entity.ModelTypeEmbedding, embeddingID,
		func(ctx context.Context) (*modelModule.EmbeddingModel, error) {
			return service.NewModelFactory().NewEmbeddingModel(permission.WithTenantID(ctx, tenantID), embeddingID)
		}, nil,
		func(ctx context.Context, embeddingModel *modelModule.EmbeddingModel) error {
			vectors, invErr := service.EncodeEmbeddingTexts(ctx, embeddingModel, []string{embeddingSwitchProbeText})
			if invErr != nil {
				return invErr
			}
			if len(vectors) == 0 || len(vectors[0]) == 0 {
				return fmt.Errorf("embedding model %q returned no vector", embeddingID)
			}
			dimension = len(vectors[0])
			return nil
		}, func(m *modelModule.EmbeddingModel) string { return m.ModelID }, nil)
	if err != nil {
		return 0, err
	}
	return dimension, nil
}

// embeddingSwitchNeedsCheck reports whether a request replaces the embedding
// model of a dataset that already holds chunks, i.e. whether a switch could
// strand stored vectors.
func embeddingSwitchNeedsCheck(kb *entity.Knowledgebase, candidateID string) bool {
	return kb != nil && kb.ChunkNum > 0 && candidateID != "" && candidateID != kb.EmbdID
}

// validateEmbeddingSwitch rejects a model switch that would strand the vectors
// a dataset already stores.
//
// The chunk vector is keyed by its dimension (q_<dim>_vec), so switching to a
// model with a different dimension does not migrate anything: later writes land
// in a column of their own while every existing chunk stays reachable only
// through the old one, and retrieval — which builds the column name from the
// current model — silently stops matching them. The console already asks the
// user to run CheckEmbedding before switching; this repeats the dimension half
// of that check inside the write path, where an API client cannot skip it.
//
// Only the dimension is compared here: the sample costs one engine round trip
// and one provider call, which is affordable on every model change, while the
// similarity half costs tens of provider calls and stays an explicit action.
//
// The guard is skipped, deliberately, when there is nothing at risk:
//   - the dataset holds no chunk yet (its vectors do not exist);
//   - the request repeats the model the dataset already uses;
//   - no sampled chunk carries a vector, so no stored dimension can be lost.
func (d *DatasetService) validateEmbeddingSwitch(ctx context.Context, kb *entity.Knowledgebase, candidateID string) (common.ErrorCode, error) {
	if kb == nil || kb.ChunkNum <= 0 {
		return common.CodeSuccess, nil
	}
	if candidateID == "" || candidateID == kb.EmbdID {
		return common.CodeSuccess, nil
	}
	if kb.EmbdID == "" {
		// No model was ever bound to the dataset, so no vector was written and
		// none can be stranded. This is the only state in which a chunk without
		// a vector proves that the dataset holds no vectors.
		return common.CodeSuccess, nil
	}
	if d.docEngine == nil {
		// Nothing to check against. The switch itself still succeeds; a
		// deployment without a document engine holds no chunk vectors.
		common.Warn("Dataset update: skipping the embedding dimension check, the document engine is not initialized",
			zap.String("dataset_id", kb.ID))
		return common.CodeSuccess, nil
	}

	storedDim, storedField, err := d.storedVectorDimension(ctx, kb.TenantID, kb.ID, kb.ChunkNum)
	if err != nil {
		if errors.Is(err, errVectorsNotProven) {
			// A sample that never met a vector is not proof that the dataset
			// holds none: approving the switch here is how a vector-bearing
			// chunk gets stranded in a column retrieval no longer reads.
			return common.CodeDataError, fmt.Errorf(
				"embedding model switch rejected: the dataset holds %d chunks but none of the %d scanned chunks carries a vector, "+
					"so the switch cannot be proven safe. Run the embedding check and rebuild the dataset's vectors before switching in place",
				kb.ChunkNum, vectorScanRows)
		}
		// Fail closed: an unreadable sample means the switch cannot be proven
		// safe, and letting it through is exactly the silent breakage this
		// check exists to stop.
		return common.CodeServerError, fmt.Errorf("failed to read a stored chunk vector of dataset %s: %w", kb.ID, err)
	}
	if storedDim == 0 {
		return common.CodeSuccess, nil
	}

	candidateDim, err := embeddingDimensionProbe(ctx, kb.TenantID, candidateID)
	if err != nil {
		return common.CodeDataError, err
	}
	if candidateDim == storedDim {
		return common.CodeSuccess, nil
	}
	return common.CodeDataError, fmt.Errorf(
		"embedding model switch rejected: the dataset stores %d-dimensional vectors in %s from %s, "+
			"but the candidate model %s produces %d-dimensional vectors. The existing chunks would no longer be "+
			"reachable by vector search; rebuild the dataset's vectors with the new model instead of switching in place",
		storedDim, storedField, kb.EmbdID, candidateID, candidateDim,
	)
}

// errVectorsNotProven reports that the scan could not establish that the
// dataset holds no vector. The switch is refused rather than approved on a
// sample that merely failed to find one.
var errVectorsNotProven = errors.New("could not prove the dataset holds no vectors")

const (
	// vectorScanPageSize is one engine page while the scan looks for a chunk
	// that carries a vector.
	vectorScanPageSize = 50
	// vectorScanRows bounds the whole scan. A model switch is a rare, explicit
	// action, but it must not walk a multi-million-row dataset.
	vectorScanRows = 500
)

// storedVectorDimension returns the dimension of the vector a stored chunk of
// the dataset carries, together with the column it lives in. A dimension of 0
// with a nil error means the dataset provably holds no vector.
//
// The scan reads pages until it meets a chunk with a vector or exhausts the
// dataset. A bounded sample is not enough: a chunk the pipeline skipped
// embedding for would let the check pass while its neighbours still hold
// vectors in the old space, and a dataset whose first page happens to be
// vectorless would pass the same way. Reaching vectorScanRows without a vector
// returns errVectorsNotProven instead of reporting the dataset as vectorless.
//
// A chunk can carry several vector columns once a model switch left an empty
// column next to a populated one. Every column is inspected before the row
// counts as vectorless, because Go does not fix map iteration order and an
// empty column must not hide its neighbour. The answer names the first
// populated column: such columns can only disagree after a switch this check
// let through, and any of them still tells whether the candidate lands in the
// space the dataset is indexed in.
//
// The scan reads disabled chunks as well. They are out of the retrieval path,
// but their vectors are still stored: re-enabling one through SwitchChunks
// puts it back without re-embedding, which would serve old-space vectors under
// the new model. Only an empty dataset, disabled rows included, proves absence.
//
// A row the scan listed but the engine cannot return aborts the scan instead of
// counting as vectorless. Infinity answers a failed table read with an empty
// result rather than an error, so the two states are indistinguishable here and
// the check has to fail closed on both.
func (d *DatasetService) storedVectorDimension(ctx context.Context, tenantID, datasetID string, expectedChunks int64) (int, string, error) {
	indexName := fmt.Sprintf("ragflow_%s", tenantID)
	// Offset paging cannot prove absence without a total order: a filter-only
	// request carries none, so a replica serving a later page with a different
	// tie order can return a row the previous page already handed back and skip
	// the vector-bearing row behind it. WalkRows uses a scroll cursor where the
	// engine offers one (Elasticsearch, Infinity), which enumerates the set
	// without an offset or a sort; the offset fallback (OpenSearch and the SQL
	// engines) needs a unique key, so the request sorts by the chunk id. Cursor
	// walks ignore OrderBy.
	req := &enginetypes.SearchRequest{
		IndexNames: []string{indexName},
		KbIDs:      []string{datasetID},
		Limit:      vectorScanPageSize,
		OrderBy:    (&enginetypes.OrderByExpr{}).Asc("id"),
		// A disabled chunk keeps its vector. SwitchChunks re-enables chunks
		// without re-embedding them, so a vector that only sits in a disabled
		// row returns to the index in the old space once that row is enabled
		// again. The proof of absence must therefore cover every row, not just
		// the retrievable ones.
		IncludeUnavailable: true,
		Filter: map[string]interface{}{
			"kb_id": datasetID,
		},
	}

	// errScanDone ends the walk once the answer is known. It is a local
	// sentinel rather than types.ErrStopWalk because the offset fallback in
	// engine.WalkRows propagates visitor errors unchanged.
	errScanDone := errors.New("vector scan finished")
	scanned := 0
	truncated := false
	dim, field := 0, ""
	visit := func(page []map[string]interface{}) error {
		for _, row := range page {
			if scanned >= vectorScanRows {
				// The bound is reached without a vector: the dataset is not
				// proven vectorless, and the walk stops here rather than read
				// a multi-million-row set.
				truncated = true
				return errScanDone
			}
			scanned++

			// The search returns the projected fields only, so the vector
			// column is read from the chunk itself.
			chunkID := datasetChunkID(row)
			if chunkID == "" {
				continue
			}
			raw, err := d.docEngine.GetChunk(ctx, indexName, chunkID, []string{datasetID})
			if err != nil {
				return fmt.Errorf("failed to load chunk %s: %w", chunkID, err)
			}
			if raw == nil {
				// Some engines answer a failed read with an empty result instead
				// of an error, so a missing row here does not mean the chunk is
				// gone. Reading it as vectorless would let a vector-bearing
				// chunk pass the absence proof and be stranded by the switch.
				return fmt.Errorf(
					"failed to load chunk %s: the engine returned no row for a chunk the scan just listed", chunkID)
			}
			chunk := datasetMap(raw)
			if chunk == nil {
				return fmt.Errorf("failed to load chunk %s: unexpected stored row type %T", chunkID, raw)
			}
			if foundDim, foundField := datasetFirstStoredVector(chunk); foundDim > 0 {
				dim, field = foundDim, foundField
				return errScanDone
			}
		}
		return nil
	}
	var err error
	if _, isWalker := d.docEngine.(enginetypes.RowWalker); isWalker {
		err = engine.WalkRows(ctx, d.docEngine, req, visit)
	} else {
		err = d.walkVectorScanPages(ctx, req, visit)
	}
	if err != nil && !errors.Is(err, errScanDone) {
		if errors.Is(err, errVectorsNotProven) {
			return 0, "", errVectorsNotProven
		}
		return 0, "", fmt.Errorf("failed to sample a chunk: %w", err)
	}
	if dim > 0 {
		return dim, field, nil
	}
	if truncated {
		return 0, "", errVectorsNotProven
	}
	// A walk over an unchanged set reads every row, so fewer inspected rows
	// than the dataset's chunk count means the set moved underneath the scan
	// and the absence is unproven; the switch must not commit on it.
	if int64(scanned) < expectedChunks {
		return 0, "", errVectorsNotProven
	}
	// The walk exhausted the set without a vector: proven vectorless.
	return 0, "", nil
}

// walkVectorScanPages reads the scan's rows through offset paging for engines
// without a cursor and refuses a walk whose result set changes underneath it.
// A row deleted between two pages shifts every later offset back by one, so
// the next page starts past a row the walk never read; the engine's reported
// total moves with the set, and a changed total turns that silent skip into an
// unproven scan. The total stays stable across the pages of an unchanged set,
// which is what lets a completed walk count as the whole set.
func (d *DatasetService) walkVectorScanPages(ctx context.Context, req *enginetypes.SearchRequest, visit func([]map[string]interface{}) error) error {
	page := *req
	offset := 0
	total := int64(-1)
	for {
		page.Offset = offset
		res, err := d.docEngine.Search(ctx, &page)
		if err != nil {
			return err
		}
		if res == nil {
			return nil
		}
		// Compare the reported total before anything else: a shrinking set
		// can answer the next page with no rows, and that empty page is the
		// shift this check exists to catch, not the end of the walk.
		if res.Total > 0 {
			if total < 0 {
				total = res.Total
			} else if res.Total != total {
				return errVectorsNotProven
			}
		} else if total >= 0 {
			// The engine reported a total on an earlier page and none now: the
			// walk can no longer tell a shrinking set from a short page.
			return errVectorsNotProven
		}
		if len(res.Chunks) == 0 {
			if total >= 0 {
				// A page reported a total and this page is empty before that
				// total was reached: a deletion between the count and the page
				// query keeps the total unchanged while the page comes back
				// empty. The absence is unproven, not the end of the walk.
				return errVectorsNotProven
			}
			return nil
		}
		if err := visit(res.Chunks); err != nil {
			return err
		}
		offset += len(res.Chunks)
		// Total is authoritative when the engine reports one; a short page is
		// the only end-of-result signal the others give.
		if res.Total > 0 {
			if int64(offset) >= res.Total {
				return nil
			}
			continue
		}
		if len(res.Chunks) < page.Limit {
			return nil
		}
	}
}

func (d *DatasetService) sampleRandomChunksWithVectors(ctx context.Context, tenantID, datasetID string, n int) ([]embeddingCheckSample, error) {
	const maxEmbeddingSamples = 32
	const maxCandidateRows = 100
	if n < 0 {
		return nil, fmt.Errorf("invalid sample size: %d", n)
	}
	n = min(n, maxEmbeddingSamples)

	indexName := fmt.Sprintf("ragflow_%s", tenantID)
	filter := knowledgeCompilationFilter(new(false), "")
	filter["kb_id"] = datasetID
	filter["available_int"] = 1
	candidates, err := d.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   []string{indexName},
		KbIDs:        []string{datasetID},
		Limit:        maxCandidateRows,
		SelectFields: []string{"id"},
		Filter:       filter,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to find source chunks for dataset %s: %w", datasetID, err)
	}
	if candidates == nil {
		return nil, fmt.Errorf("chunk search returned no result for dataset %s", datasetID)
	}
	if candidates.Total <= 0 {
		all, err := d.docEngine.Search(ctx, &enginetypes.SearchRequest{
			IndexNames: []string{indexName}, KbIDs: []string{datasetID}, Limit: 1,
			Filter: map[string]any{"kb_id": datasetID}, IncludeUnavailable: true,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to count all chunks for dataset %s: %w", datasetID, err)
		}
		if all == nil {
			return nil, fmt.Errorf("chunk search returned no result for dataset %s", datasetID)
		}
		if all.Total > 0 {
			return nil, errNoEmbeddingCheckSamples
		}
		return nil, nil
	}

	// Check candidates in random order and stop before making provider calls
	// for more than the requested number of comparable chunks.
	candidateCount := min(len(candidates.Chunks), maxCandidateRows)
	n = min(n, candidateCount)
	samples := make([]embeddingCheckSample, 0, n)
	var lastSampleErr error
	for _, offset := range rand.Perm(candidateCount) {
		if len(samples) == n {
			break
		}
		chunkID := datasetChunkID(candidates.Chunks[offset])
		if chunkID == "" {
			lastSampleErr = fmt.Errorf("sampled chunk at offset %d for dataset %s is missing an ID", offset, datasetID)
			continue
		}
		fullChunk, err := d.docEngine.GetChunk(ctx, indexName, chunkID, []string{datasetID})
		if err != nil {
			return nil, fmt.Errorf("failed to get sampled chunk %s: %w", chunkID, err)
		}
		chunkMap := datasetMap(fullChunk)
		if len(chunkMap) == 0 {
			lastSampleErr = fmt.Errorf("sampled chunk %s was not found in dataset %s", chunkID, datasetID)
			continue
		}
		if enginetypes.IsCompilationRow(chunkMap) {
			continue
		}
		vectorField := datasetGuessVecField(chunkMap)
		vector := datasetAsFloatVec(chunkMap[vectorField])
		if len(vector) == 0 {
			continue
		}
		input, err := enginetypes.ReadChunkEmbeddingInput(chunkMap["extra"])
		if err != nil {
			return nil, fmt.Errorf("failed to read embedding input for chunk %s: %w", chunkID, err)
		}
		// Older chunks lack recorded inputs. Compare their stored body text.
		fields := []string{"text"}
		var title string
		var titleWeight float64
		if input != nil {
			fields, title, titleWeight = input.Fields, input.Title, input.TitleWeight
		}
		content, ok := component.GetStoredChunkEmbeddingText(schema.ChunkDoc{
			Text:      datasetString(chunkMap["content_with_weight"]),
			Questions: datasetStringSlice(chunkMap["question_kwd"]),
			Keywords:  datasetStringSlice(chunkMap["important_kwd"]),
		}, fields)
		if !ok {
			continue
		}
		samples = append(samples, embeddingCheckSample{
			ChunkID:     chunkID,
			DocID:       datasetString(chunkMap["doc_id"]),
			DocName:     datasetString(chunkMap["docnm_kwd"]),
			VectorField: vectorField,
			Vector:      vector,
			Content:     content,
			Title:       title,
			TitleWeight: titleWeight,
		})
	}

	if len(samples) == 0 {
		if lastSampleErr != nil {
			return nil, lastSampleErr
		}
		return nil, errNoEmbeddingCheckSamples
	}
	return samples, nil
}

func (d *DatasetService) verifyEmbeddingAvailability(ctx context.Context, embdID, tenantID string) (bool, string) {
	_, err := service.NewModelFactory().ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeEmbedding, embdID)
	if err != nil {
		return false, err.Error()
	}
	return true, ""
}

// canonicalEmbeddingModelRef resolves a requested embedding reference to the
// identity the dataset row stores. A tenant model alias persists as its model
// row id, so resubmitting that alias must compare equal to the stored id
// instead of looking like a model change that probes the provider again. Group
// references stay intact: resolving one would pin the dataset to a single
// member and drop failover. An unresolvable reference is returned unchanged so
// the caller's own availability check reports the error.
func canonicalEmbeddingModelRef(ctx context.Context, tenantID, modelRef string) string {
	if modelRef == "" || tenantID == "" {
		return modelRef
	}
	if _, isGroup := common.ParseGroupModelRef(modelRef); isGroup {
		return modelRef
	}
	modelCtx := permission.WithIdentity(ctx, permission.UserIDFromContext(ctx), tenantID)
	info, err := service.NewModelFactory().ResolveInfo(modelCtx, entity.ModelTypeEmbedding, modelRef)
	if err != nil || info == nil {
		return modelRef
	}
	return service.ModelWriteRef(modelRef, info.ID)
}

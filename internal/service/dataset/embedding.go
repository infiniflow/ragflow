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
	if d.docEngine == nil {
		// Nothing to check against. The switch itself still succeeds; a
		// deployment without a document engine holds no chunk vectors.
		common.Warn("Dataset update: skipping the embedding dimension check, the document engine is not initialized",
			zap.String("dataset_id", kb.ID))
		return common.CodeSuccess, nil
	}

	storedDim, storedField, err := d.storedVectorDimension(ctx, kb.TenantID, kb.ID)
	if err != nil {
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

// storedVectorDimension returns the dimension of the vector one stored chunk of
// the dataset carries, together with the column it lives in. A dimension of 0
// means no chunk of the dataset holds a vector.
//
// A dataset that somehow carries several vector columns answers with whichever
// column the engine enumerates first: the columns can only disagree after a
// switch this check let through, and any of them still tells whether the
// candidate lands in the space the dataset is indexed in.
func (d *DatasetService) storedVectorDimension(ctx context.Context, tenantID, datasetID string) (int, string, error) {
	indexName := fmt.Sprintf("ragflow_%s", tenantID)
	found, err := d.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames: []string{indexName},
		KbIDs:      []string{datasetID},
		Offset:     0,
		Limit:      1,
		Filter: map[string]interface{}{
			"kb_id":         datasetID,
			"available_int": 1,
		},
	})
	if err != nil {
		return 0, "", fmt.Errorf("failed to sample a chunk: %w", err)
	}
	if found == nil || len(found.Chunks) == 0 {
		return 0, "", nil
	}
	chunkID := datasetChunkID(found.Chunks[0])
	if chunkID == "" {
		return 0, "", nil
	}

	// The search returns the projected fields only, so the vector column is
	// read from the chunk itself.
	raw, err := d.docEngine.GetChunk(ctx, indexName, chunkID, []string{datasetID})
	if err != nil {
		return 0, "", fmt.Errorf("failed to load chunk %s: %w", chunkID, err)
	}
	chunk := datasetMap(raw)
	field := datasetGuessVecField(chunk)
	if field == "" {
		return 0, "", nil
	}
	vector := datasetAsFloatVec(chunk[field])
	if len(vector) == 0 {
		return 0, "", nil
	}
	return len(vector), field, nil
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
		input, err := sampleEmbeddingInput(chunkMap["extra"], datasetString(chunkMap["docnm_kwd"]))
		if err != nil {
			return nil, fmt.Errorf("failed to read embedding input for chunk %s: %w", chunkID, err)
		}
		content, ok := component.GetStoredChunkEmbeddingText(schema.ChunkDoc{
			Text:      datasetString(chunkMap["content_with_weight"]),
			Questions: datasetStringSlice(chunkMap["question_kwd"]),
			Keywords:  datasetStringSlice(chunkMap["important_kwd"]),
		}, input.Fields)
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
			Title:       input.Title,
			TitleWeight: input.TitleWeight,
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

func sampleEmbeddingInput(value any, title string) (*enginetypes.ChunkEmbeddingInput, error) {
	extra, err := entity.ChunkExtraObject(value)
	if err != nil {
		return nil, err
	}
	input, err := enginetypes.ReadChunkEmbeddingInput(extra)
	if err != nil || input != nil {
		return input, err
	}
	defaults := schema.TokenizerParam{}.Defaults()
	return &enginetypes.ChunkEmbeddingInput{
		Title: title, Fields: defaults.Fields, TitleWeight: defaults.FilenameEmbdWeight,
	}, nil
}

func (d *DatasetService) verifyEmbeddingAvailability(ctx context.Context, embdID, tenantID string) (bool, string) {
	_, err := service.NewModelFactory().ResolveInfo(permission.WithTenantID(ctx, tenantID), entity.ModelTypeEmbedding, embdID)
	if err != nil {
		return false, err.Error()
	}
	return true, ""
}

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

package document

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"sort"
	"time"

	"ragflow/internal/permission"
	"ragflow/internal/service"
	"strconv"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	componentpkg "ragflow/internal/ingestion/component"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service/datasetversion"
	"ragflow/internal/tokenizer"
	"ragflow/internal/utility"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// ErrDocumentNameTaken is returned when a restore cannot put a document back
// under its recorded name because another document of the dataset holds it.
var ErrDocumentNameTaken = errors.New("another document of the dataset already holds that name")

func (s *DocumentService) BatchUpdateDocumentStatus(ctx context.Context, datasetID, status string, documentIDs []string) (map[string]interface{}, common.ErrorCode, error) {
	statusInt, convErr := strconv.Atoi(status)
	if convErr != nil {
		return nil, common.CodeArgumentError, fmt.Errorf("invalid status: %s", status)
	}
	// A request may name a document twice. The switch list, its locks and its row
	// writes are all keyed by document, so a duplicate would take the same lock
	// twice in one call - waiting on itself until the context expires - and write
	// the row twice, which the guarded update reads as a row another switch moved.
	// One entry per document keeps both true.
	documentIDs = uniqueDocumentIDs(documentIDs)

	result := make(map[string]interface{}, len(documentIDs))
	hasError := false

	documents, err := s.documentDAO.GetByIDs(ctx, dao.DB, documentIDs)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("failed to fetch documents: %w", err)
	}
	documentByID := make(map[string]*entity.Document, len(documents))
	for _, doc := range documents {
		documentByID[doc.ID] = doc
	}
	inDataset := make([]string, 0, len(documentIDs))
	for _, id := range documentIDs {
		if doc := documentByID[id]; doc != nil && doc.KbID == datasetID {
			inDataset = append(inDataset, id)
		}
	}
	checkWrite := service.PrepareDocumentWriteCheck(ctx, datasetID, inDataset, permission.OperationUpdate, permission.OperationUpdate)
	accessibleDocuments := make(map[string]*entity.Document, len(documentIDs))
	var permissionDenied error
	otherFailures := 0
	for _, docID := range documentIDs {
		doc, ok := documentByID[docID]
		if !ok || doc.KbID != datasetID {
			result[docID] = map[string]string{"error": "Document not found in this dataset."}
			otherFailures++
			hasError = true
			continue
		}
		if err := checkWrite(doc.ID); err != nil {
			_, normalizedErr := permissionresponse.Normalize(err)
			result[docID] = map[string]string{"error": normalizedErr.Error()}
			if permissionresponse.IsPermissionError(err) {
				permissionDenied = err
			} else {
				otherFailures++
			}
			hasError = true
			continue
		}
		accessibleDocuments[docID] = doc
	}
	if len(accessibleDocuments) == 0 {
		if hasError {
			if permissionDenied != nil && otherFailures == 0 {
				code, normalizedErr := permissionresponse.Normalize(permissionDenied)
				return result, code, normalizedErr
			}
			return result, common.CodeServerError, fmt.Errorf("partial failure: %v", result)
		}
		return result, common.CodeSuccess, nil
	}
	kb, err := s.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if err != nil {
		return result, common.CodeDataError, fmt.Errorf("dataset not found")
	}

	// switched collects the documents this call actually moves, so the dataset
	// timeline records one version for the switch instead of one per document. A
	// toggle into the status a document already holds is not a change and does not
	// appear here.
	switched := make([]DocumentStatusChange, 0, len(accessibleDocuments))
	for _, docID := range documentIDs {
		doc, ok := accessibleDocuments[docID]
		if !ok {
			continue
		}
		currentStatus := ""
		if doc.Status != nil {
			currentStatus = *doc.Status
		}
		if currentStatus == status {
			result[docID] = map[string]string{"status": status}
			continue
		}
		switched = append(switched, DocumentStatusChange{
			DocumentID: docID,
			DatasetID:  datasetID,
			Name:       documentNameOf(doc),
			Status:     status,
			// The row write only lands while the row still holds this, so a switch
			// that raced another one fails instead of overwriting it.
			PreviousStatus: projectionRowValue(doc, entity.ProjectionKindAvailability),
		})
	}

	if len(switched) == 0 {
		if hasError {
			return result, common.CodeServerError, fmt.Errorf("partial failure: %v", result)
		}
		return result, common.CodeSuccess, nil
	}

	// The switch is written engine first, rows second: retrieval visibility and the
	// status that owns it cannot commit together, and this order is the one that
	// lets a failure be reported without a half-applied switch behind it. An error
	// from this point leaves the rows untouched, so the caller's dataset and its
	// history both still describe the state before the request.
	writes := make([]projectionWrite, 0, len(switched))
	docIDs := make([]string, 0, len(switched))
	for _, change := range switched {
		writes = append(writes, projectionWrite{
			docID:  change.DocumentID,
			before: projectionRowValue(accessibleDocuments[change.DocumentID], entity.ProjectionKindAvailability),
			after:  change.Status,
		})
		docIDs = append(docIDs, change.DocumentID)
	}

	// Repair what an earlier switch of these documents left behind, before this one
	// writes the value it is about to replace. Best effort: a row it cannot repair
	// is superseded by the intent written below.
	s.sweepProjectionIntentsForDocuments(ctx, docIDs)

	intents, intentErr := s.beginProjectionIntents(ctx, datasetID, kb.TenantID, entity.ProjectionKindAvailability, writes)
	if intentErr != nil {
		for _, change := range switched {
			result[change.DocumentID] = map[string]string{"error": "the status switch could not be recorded"}
		}
		return result, common.CodeServerError,
			fmt.Errorf("the status switch was not recorded: %w", intentErr)
	}

	// The engine is written under the documents' projection lock, held until the
	// rows commit: the sweep repairs by reading the row, so it must not run between
	// this write and the transaction that makes it visible.
	unlock, lockErr := lockDocumentProjections(ctx, docIDs)
	if lockErr != nil {
		return result, common.CodeServerError, lockErr
	}
	defer unlock()

	written := make([]projectionWrite, 0, len(writes))
	writtenIntents := make([]string, 0, len(intents))
	for i, write := range writes {
		// A document with no chunks has nothing in retrieval to move, and searching
		// the store for rows it cannot have is a write's worth of work for nothing.
		if accessibleDocuments[write.docID].ChunkNum == 0 {
			continue
		}
		if engineErr := s.refreshDocumentAvailability(ctx, kb.TenantID, datasetID, write.docID, statusInt); engineErr != nil {
			// The store refused, and a refusal is not a promise that nothing moved:
			// the availability write goes out in batches, so the failing document may
			// hold a prefix of the new value. It is put back with the rest - an error
			// from a switch has to mean a switch that did not happen, engine included.
			undoWrites := append(append([]projectionWrite{}, written...), write)
			undoIntents := append(append([]string{}, writtenIntents...), intentAt(intents, i))
			failures := s.undoProjectionWrites(ctx, kb.TenantID, datasetID,
				entity.ProjectionKindAvailability, undoWrites, undoIntents)
			s.discardProjectionIntents(ctx, projectionIntentsExcept(intents, writtenIntents))
			for _, change := range switched {
				result[change.DocumentID] = map[string]string{"error": "the status switch could not be written to the document store"}
			}
			cause := fmt.Errorf("the status switch was not applied: %w", engineErr)
			if len(failures) > 0 {
				return result, common.CodeServerError,
					fmt.Errorf("%w; %d documents could not be put back: %v", cause, len(failures), failures)
			}
			return result, common.CodeServerError, cause
		}
		written = append(written, write)
		writtenIntents = append(writtenIntents, intentAt(intents, i))
	}

	// The rows that say which status each document holds and the version that says
	// when they moved are one write: a document hidden without a timeline entry is
	// a state no restore can reach. The engine write above is marked recorded here,
	// so the pair can never be left half-described.
	if recordErr := ApplyDocumentStatusChangesEE(ctx, dao.DB, datasetID, switched, intents); recordErr != nil {
		failures := s.undoProjectionWrites(ctx, kb.TenantID, datasetID,
			entity.ProjectionKindAvailability, written, writtenIntents)
		s.discardProjectionIntents(ctx, projectionIntentsExcept(intents, writtenIntents))
		for _, change := range switched {
			result[change.DocumentID] = map[string]string{"error": "the status switch could not be recorded"}
		}
		cause := fmt.Errorf("the status switch was not applied: %w", recordErr)
		if len(failures) > 0 {
			return result, common.CodeServerError,
				fmt.Errorf("%w; %d documents could not be put back: %v", cause, len(failures), failures)
		}
		return result, common.CodeServerError, cause
	}

	for _, change := range switched {
		doc := accessibleDocuments[change.DocumentID]
		result[change.DocumentID] = map[string]string{"status": status}
		// A status transition changes document availability, not its parsed
		// content. The status event handles dataset-level retraction/re-enable;
		// scheduling a delayed Wiki recompilation here creates duplicate events
		// and a visible 20-second oscillation.
		s.publishKnowledgeCompileStatusChange(ctx, kb.TenantID, doc.KbID, change.DocumentID, statusInt)
	}

	if hasError {
		return result, common.CodeServerError, fmt.Errorf("partial failure: %v", result)
	}
	return result, common.CodeSuccess, nil
}

// intentAt is the intent of the i-th write, or "" when the write carried none - a
// build whose metadata database is not reachable writes no notes, and the caller
// still has to put the engine back.
func intentAt(intents []string, i int) string {
	if i < 0 || i >= len(intents) {
		return ""
	}
	return intents[i]
}

// projectionIntentsExcept returns the intents that do not belong to the writes a
// caller is putting back.
func projectionIntentsExcept(all, except []string) []string {
	if len(except) == 0 {
		return all
	}
	kept := make([]string, 0, len(all))
	skip := make(map[string]struct{}, len(except))
	for _, id := range except {
		skip[id] = struct{}{}
	}
	for _, id := range all {
		if _, ok := skip[id]; ok {
			continue
		}
		kept = append(kept, id)
	}
	return kept
}

// lockDocumentProjections takes the projection locks of a batch, in document order
// so two batches can never take them in opposite orders.
// uniqueDocumentIDs drops repeated ids, keeping the caller's order.
func uniqueDocumentIDs(documentIDs []string) []string {
	unique := make([]string, 0, len(documentIDs))
	seen := make(map[string]struct{}, len(documentIDs))
	for _, documentID := range documentIDs {
		if _, duplicate := seen[documentID]; duplicate {
			continue
		}
		seen[documentID] = struct{}{}
		unique = append(unique, documentID)
	}
	return unique
}

func lockDocumentProjections(ctx context.Context, documentIDs []string) (func(), error) {
	// The locks are taken in id order so two batches cannot hold halves of each
	// other's set, and a repeated id is dropped: a second wait on a lock this call
	// already holds never returns.
	ordered := uniqueDocumentIDs(documentIDs)
	sort.Strings(ordered)
	unlocks := make([]func(), 0, len(ordered))
	for _, documentID := range ordered {
		unlock, err := lockDocumentProjection(ctx, documentID)
		if err != nil {
			for i := len(unlocks) - 1; i >= 0; i-- {
				unlocks[i]()
			}
			return nil, err
		}
		unlocks = append(unlocks, unlock)
	}
	return func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}, nil
}

// orderedStatusChanges copies a batch into the order the state rows are written:
// by document id, so the same switch produces the same rows in the same order
// whatever order the caller listed its documents in.
func orderedStatusChanges(changes []DocumentStatusChange) []DocumentStatusChange {
	ordered := make([]DocumentStatusChange, len(changes))
	copy(ordered, changes)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].DocumentID < ordered[j].DocumentID })
	return ordered
}

// writeDocumentStatusColumns writes the status each document now holds, in the
// caller's transaction.
//
// The writes are grouped by the pair they move a row between, so a switch of a
// hundred documents is one statement. Each statement carries the status the row
// held, so a concurrent switch of the same document cannot be overwritten: the
// row no longer matches, the statement moves fewer rows than it was given, and the
// transaction fails - which is what lets the caller put the engine back from a
// value that is still the row's.
func writeDocumentStatusColumns(ctx context.Context, tx *gorm.DB, changes []DocumentStatusChange) error {
	if tx == nil || len(changes) == 0 {
		return nil
	}
	type statusMove struct{ status, previous string }
	byMove := make(map[statusMove][]string, 2)
	moves := make([]statusMove, 0, 2)
	for _, change := range changes {
		move := statusMove{status: change.Status, previous: change.PreviousStatus}
		if _, seen := byMove[move]; !seen {
			moves = append(moves, move)
		}
		byMove[move] = append(byMove[move], change.DocumentID)
	}
	sort.Slice(moves, func(i, j int) bool {
		if moves[i].status != moves[j].status {
			return moves[i].status < moves[j].status
		}
		return moves[i].previous < moves[j].previous
	})
	for _, move := range moves {
		ids := byMove[move]
		query := tx.WithContext(ctx).Model(&entity.Document{}).Where("id IN ?", ids)
		switch move.previous {
		case "":
			// No guard asked for.
		case string(entity.StatusValid):
			// A row with no status is an enabled one everywhere else (see
			// projectionRowValue), so the guard has to read it the same way.
			query = query.Where("(status = ? OR status IS NULL OR status = '')", move.previous)
		default:
			query = query.Where("status = ?", move.previous)
		}
		result := query.Updates(map[string]interface{}{"status": move.status})
		if result.Error != nil {
			return fmt.Errorf("document: failed to write the status of %d documents: %w", len(ids), result.Error)
		}
		if int(result.RowsAffected) != len(ids) {
			return fmt.Errorf("document: %d of %d documents were moved by another switch; the batch is refused",
				len(ids)-int(result.RowsAffected), len(ids))
		}
	}
	return nil
}

// applyDocumentStatusWithVersion toggles one document's visibility and records the
// version that says when it moved, in one transaction (see
// ApplyDocumentStatusChangesEE - the batch endpoint goes through the same write).
//
// The single-document path used to toggle and record nothing: the batch endpoint
// wrote a timeline entry, this one left the switch invisible to a restore, which
// made a hidden document a state no version could put back.
//
// Retrieval visibility is written before the row, not after it: that order is what
// lets the switch report a failure without a half-applied state behind it (see
// refreshDocumentAvailability and document_projection_intent.go).
func (s *DocumentService) applyDocumentStatusWithVersion(ctx context.Context, datasetID string, doc *entity.Document, kb *entity.Knowledgebase, status int) error {
	previous := ""
	if doc.Status != nil {
		previous = *doc.Status
	}
	if previous == strconv.Itoa(status) {
		// The status does not move, but this is still the document's next touch: a
		// switch an earlier request could not finish is repaired here.
		s.sweepProjectionIntentsForDocuments(ctx, []string{doc.ID})
		return nil
	}
	write := projectionWrite{
		docID:  doc.ID,
		before: projectionRowValue(doc, entity.ProjectionKindAvailability),
		after:  strconv.Itoa(status),
	}
	s.sweepProjectionIntentsForDocuments(ctx, []string{doc.ID})
	intents, intentErr := s.beginProjectionIntents(ctx, datasetID, kb.TenantID,
		entity.ProjectionKindAvailability, []projectionWrite{write})
	if intentErr != nil {
		return fmt.Errorf("the status switch was not recorded: %w", intentErr)
	}

	unlock, lockErr := lockDocumentProjection(ctx, doc.ID)
	if lockErr != nil {
		return lockErr
	}
	defer unlock()

	if doc.ChunkNum > 0 {
		if err := s.refreshDocumentAvailability(ctx, kb.TenantID, doc.KbID, doc.ID, status); err != nil {
			// The availability write goes out in batches, so a refusal can still leave
			// a prefix of the chunks switched. The document is put back with the same
			// write that would have done it before the switch existed, and its intent
			// stays until that succeeds.
			cause := fmt.Errorf("the status switch was not applied: %w", err)
			if failures := s.undoProjectionWrites(ctx, kb.TenantID, datasetID,
				entity.ProjectionKindAvailability, []projectionWrite{write}, intents); len(failures) > 0 {
				return fmt.Errorf("%w; the document store also refused to put it back: %v", cause, failures)
			}
			return cause
		}
	}
	change := DocumentStatusChange{
		DocumentID:     doc.ID,
		DatasetID:      datasetID,
		Name:           documentNameOf(doc),
		Status:         strconv.Itoa(status),
		PreviousStatus: write.before,
	}
	if err := ApplyDocumentStatusChangesEE(ctx, dao.DB, datasetID, []DocumentStatusChange{change}, intents); err != nil {
		cause := fmt.Errorf("the status switch was not applied: %w", err)
		if doc.ChunkNum == 0 {
			s.discardProjectionIntents(ctx, intents)
			return cause
		}
		if failures := s.undoProjectionWrites(ctx, kb.TenantID, datasetID,
			entity.ProjectionKindAvailability, []projectionWrite{write}, intents); len(failures) > 0 {
			return fmt.Errorf("%w; the document store also refused to put it back: %v", cause, failures)
		}
		return cause
	}
	// A status transition changes document availability, not its parsed content.
	// The status event handles dataset-level retraction/re-enable; scheduling a
	// delayed Wiki recompilation here creates duplicate events and a visible
	// 20-second oscillation.
	s.publishKnowledgeCompileStatusChange(ctx, kb.TenantID, doc.KbID, doc.ID, status)
	return nil
}

func (s *DocumentService) UpdateDatasetDocument(ctx context.Context, datasetID, documentID string, req *UpdateDatasetDocumentRequest, present map[string]bool) (*UpdateDatasetDocumentResponse, common.ErrorCode, error) {
	if err := service.CheckDatasetRole(ctx, permission.ActionWrite); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	kb, err := s.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, common.CodeNotFound, permission.ErrResourceNotFound
		}
		return nil, common.CodeDataError, errors.New("can't find this dataset")
	}

	doc, err := s.documentDAO.GetByDocumentIDAndDatasetID(ctx, dao.DB, documentID, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, common.CodeDataError, errors.New("can't find this document")
		}
		return nil, common.CodeServerError, err
	}
	if err := service.CheckDocumentManage(ctx, documentID, datasetID, permission.OperationUpdate, permission.OperationUpdate); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}
	if code, err := s.validateDatasetDocumentUpdate(ctx, datasetID, documentID, doc, req, present); err != nil {
		return nil, code, err
	}

	parseType, parserID := req.ParseType, req.ParserID
	hasSelection := parseType != nil ||
		(parserID != nil && strings.TrimSpace(*parserID) != "") ||
		(req.PipelineID != nil && strings.TrimSpace(*req.PipelineID) != "")
	if !hasSelection && present["chunk_method"] {
		builtin := int(service.ParseModeBuiltIn)
		parseType, parserID = &builtin, req.ChunkMethod
	}
	sel, selErr := service.FromRequest(parseType, parserID, req.PipelineID)
	if selErr != nil {
		return nil, common.CodeDataError, selErr
	}
	current := service.CurrentSelection(doc.ParserID, doc.PipelineID)
	eff, _ := service.Resolve(current, sel)
	isPipeline, effParserID, effPipelineID := eff.Effective()
	selectionChanged := current.Mode != eff.Mode ||
		(isPipeline && current.PipelineID != eff.PipelineID) ||
		(!isPipeline && current.ParserID != effParserID)
	if selectionChanged && current.IsBuiltIn() && eff.IsBuiltIn() {
		registry, err := pipelinepkg.DefaultRegistry()
		if err != nil {
			return nil, common.CodeDataError, fmt.Errorf("builtin pipeline registry: %w", err)
		}
		previous, previousOK := registry.Get(current.ParserID)
		target, targetOK := registry.Get(effParserID)
		selectionChanged = !previousOK || !targetOK || previous.ParserID != target.ParserID
	}
	hasConfig := present["parser_config"] && req.ParserConfig != nil

	effectiveVersionID := doc.PipelineVersionID
	repointVersion := false
	if isPipeline && effPipelineID != nil && strings.TrimSpace(*effPipelineID) != "" && present["pipeline_version_id"] {
		canvasID := strings.TrimSpace(*effPipelineID)
		if req.PipelineVersionID != nil && strings.TrimSpace(*req.PipelineVersionID) != "" {
			requested := strings.TrimSpace(*req.PipelineVersionID)
			v, verr := dao.NewUserCanvasVersionDAO().GetByID(ctx, dao.DB, requested)
			if verr != nil {
				if errors.Is(verr, dao.ErrUserCanvasVersionNotFound) {
					return nil, common.CodeDataError, fmt.Errorf("pipeline version %s not found: %w", requested, service.ErrPipelineVersionMissing)
				}
				return nil, common.CodeServerError, fmt.Errorf("load pipeline version %s: %w", requested, verr)
			}
			if v.UserCanvasID != canvasID {
				return nil, common.CodeDataError, fmt.Errorf("pipeline version %s does not belong to canvas %s: %w", requested, canvasID, service.ErrPipelineVersionMissing)
			}
			effectiveVersionID = &requested
		} else {
			if isPipeline && effPipelineID != nil && strings.TrimSpace(*effPipelineID) != "" {
				return nil, common.CodeBadRequest, service.ErrPipelineVersionEmpty
			}
			effectiveVersionID = nil
		}
		repointVersion = true
	}

	if !present["pipeline_version_id"] && effPipelineID != nil && strings.TrimSpace(*effPipelineID) != "" {
		// C5/G3: a canvas-to-canvas switch without supplying a version is a
		// missing-version Save and is rejected, so the document cannot silently
		// track the new canvas latest. A builtin-to-canvas switch is allowed: it
		// tracks the new canvas latest, and any broken-DSL error surfaces below.
		docOnCanvas := doc.PipelineID != nil && strings.TrimSpace(*doc.PipelineID) != ""
		pipelineChanged := doc.PipelineID == nil || strings.TrimSpace(*doc.PipelineID) != strings.TrimSpace(*effPipelineID)
		if docOnCanvas && pipelineChanged {
			return nil, common.CodeBadRequest, service.ErrPipelineVersionEmpty
		}
	}

	versionChanged := false
	if repointVersion {
		oldV := ""
		if doc.PipelineVersionID != nil {
			oldV = strings.TrimSpace(*doc.PipelineVersionID)
		}
		newV := ""
		if effectiveVersionID != nil {
			newV = strings.TrimSpace(*effectiveVersionID)
		}
		versionChanged = newV != oldV
	}

	if (sel != nil || present["parser_config"]) && isPipeline && effPipelineID != nil && strings.TrimSpace(*effPipelineID) != "" {
		accessErr := permission.NewDatabaseChecker(dao.DB).CheckDependencies(
			ctx,
			permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: doc.ID},
			[]permission.ResourceRef{{Kind: permission.ResourceKindCanvas, ID: strings.TrimSpace(*effPipelineID)}},
			permission.OperationUpdate,
			permission.OperationUse,
		)
		if accessErr != nil {
			code, permissionErr := permissionresponse.Normalize(accessErr)
			return nil, code, permissionErr
		}
	}

	configPatch := req.ParserConfig
	parserUpdates := map[string]interface{}{}
	if sel != nil || hasConfig {
		dslJSON, err := service.LoadPipelineDSL(ctx, isPipeline, effParserID, effPipelineID, effectiveVersionID)
		if err != nil {
			return nil, common.CodeDataError, err
		}
		rawConfig := req.ParserConfig
		if !selectionChanged {
			configPatch = normalizeDocumentParserPatch(doc.ParserConfig, configPatch)
			rawConfig = common.DeepMergeMaps(doc.ParserConfig, configPatch)
		}
		cleaned, err := pipelinepkg.BuildParserConfig(dslJSON, rawConfig)
		if err != nil {
			return nil, common.CodeDataError, fmt.Errorf("invalid pipeline DSL: %w", err)
		}
		// File-family compatibility is only declared by builtin parser DSLs. Canvas
		// pipelines do not declare supported file families, so skip the check there.
		if !isPipeline && doc.Name != nil {
			family := componentpkg.ParserFileFamily(utility.GetFileExtension(*doc.Name))
			if family != "" {
				if declared, found := configDeclaredFamily(cleaned, family); found && !declared && !isImplicitGeneralParserFamily(effParserID, family) {
					return nil, common.CodeDataError, fmt.Errorf("selected pipeline does not support file type %q", family)
				}
			}
		}
		if selectionChanged || hasConfig {
			parentChildOverrides := maps.Clone(rawConfig)
			for componentID, raw := range req.ParserConfig {
				if requested, ok := raw.(map[string]any); ok {
					if _, provided := requested["parent_child"]; provided {
						parentChildOverrides[componentID] = requested
					}
				}
			}
			pipelinepkg.ApplyParentChildChunkerConfig(cleaned, parentChildOverrides)
			llmID := ""
			if modelInfo, modelErr := service.NewModelFactory().DefaultModelRefPreservingGroup(permission.WithTenantID(ctx, kb.TenantID), entity.ModelTypeChat); modelErr == nil {
				llmID = modelInfo
			}
			cleaned = service.ApplyComponentScopedParserConfig(cleaned, llmID)
			parserUpdates["parser_config"] = cleaned
		}
	}

	// C3 / A3: a pipeline (canvas) switch OR a version switch resets
	// parser_config to the new DSL defaults — but only when the request carried
	// no parser_config of its own. A submitted config has already been
	// reconciled against the new version's DSL by BuildParserConfig above
	// (unknown operators dropped, missing params defaulted), and the settings
	// form resets itself to the new defaults on a switch before the user
	// edits — so a submitted config is authoritative and must not be
	// discarded. This mirrors the dataset-layer behavior so the two layers
	// stay consistent.
	//
	// pipelineChanged tracks a genuine canvas change (incl. builtin→canvas);
	// versionChanged tracks a pinned-version change. Builtin→builtin switches are
	// not pipelineID changes and stay outside this reset (they are handled by the
	// first block as a normal selection rebuild).
	pipelineChanged := isPipeline && req.PipelineID != nil &&
		(doc.PipelineID == nil || strings.TrimSpace(*req.PipelineID) != strings.TrimSpace(*doc.PipelineID))
	if (pipelineChanged || versionChanged) && !hasConfig {
		cpDefaults, cpErr := service.ResolveComponentParamsDefaults(ctx, effParserID, effPipelineID, effectiveVersionID)
		if cpErr != nil {
			common.Warn("document pipeline/version switch: failed to resolve component params defaults, keeping prior parser_config",
				zap.String("parserID", effParserID), zap.Error(cpErr))
		} else {
			llmID := ""
			if modelInfo, llmErr := service.NewModelFactory().DefaultModelRefPreservingGroup(permission.WithTenantID(ctx, kb.TenantID), entity.ModelTypeChat); llmErr == nil {
				llmID = modelInfo
			} else if !errors.Is(llmErr, service.ErrNoDefaultModel) {
				common.Warn("document pipeline/version switch: failed to resolve default chat model, falling back to no llm binding",
					zap.String("tenant_id", kb.TenantID), zap.Error(llmErr))
			}
			cleaned := service.ApplyComponentScopedParserConfig(cpDefaults, llmID)
			parserUpdates["parser_config"] = cleaned
		}
	}

	if sel != nil {
		if isPipeline {
			parserUpdates["pipeline_id"] = *effPipelineID
		} else {
			parserUpdates["parser_id"] = effParserID
			parserUpdates["pipeline_id"] = ""
			// The pin names a version of the canvas the document just left: it is
			// dropped with the pipeline, so the row does not keep naming a version
			// it no longer runs under (the history reads the pair as one change).
			if doc.PipelineVersionID != nil {
				parserUpdates["pipeline_version_id"] = nil
			}
		}
	}

	if repointVersion {
		var colValue interface{}
		if effectiveVersionID != nil {
			colValue = *effectiveVersionID
		}
		parserUpdates["pipeline_version_id"] = colValue
	}

	if present["meta_fields"] {
		// A write a dead process left unfinished is part of what the document holds,
		// so it is repaired before the values are read: otherwise the pre-image would
		// carry a change nobody recorded, and this edit would write it back for good.
		s.sweepMetadataIntentsForDocuments(ctx, []string{doc.ID})
		// A field has one type per dataset, so the submitted values are first
		// normalized to the type the dataset declares (or already stores).
		if err = s.coerceDocumentMetadataValues(ctx, doc.KbID, req.MetaFields); err != nil {
			if isMetadataDataError(err) {
				return nil, common.CodeDataError, err
			}
			return nil, common.CodeServerError, err
		}
		// The metadata values live in the metadata store, not on the document row, so
		// the state being replaced is read from there - and an edit that cannot read
		// it is refused rather than written over: the values read here are the only
		// way back, so a write on top of "unknown" is a change no version can undo.
		beforeMetadata, tracked, readErr := s.documentMetadataBeforeWrite(ctx, doc.ID)
		if readErr != nil {
			return nil, common.CodeServerError, fmt.Errorf("failed to read the current metadata: %w", readErr)
		}
		// The intent goes in before the values leave the metadata database: the
		// compensation below runs in this process, and the row is what a process
		// that dies instead leaves for the sweep. A deployment whose store is not
		// wired keeps no version either, so it opens none.
		var intents []string
		if tracked {
			tenantID, tenantErr := s.metadataSvc.GetTenantIDByKBID(ctx, datasetID)
			if tenantErr != nil {
				return nil, common.CodeServerError, fmt.Errorf("failed to resolve the metadata tenant: %w", tenantErr)
			}
			intents, tenantErr = s.beginMetadataIntents(ctx, datasetID, tenantID, []metadataWrite{{
				docID:  documentID,
				before: beforeMetadata,
				after:  cloneDocumentMetadata(req.MetaFields),
			}})
			if tenantErr != nil {
				return nil, common.CodeServerError, fmt.Errorf("failed to record the metadata write intent: %w", tenantErr)
			}
		}
		if err = s.replaceDocumentMetadata(ctx, documentID, req.MetaFields); err != nil {
			// The write clears the store and rewrites it, both in the document engine,
			// so a failure can leave the document with fewer values than it had. There
			// is no transaction to roll back: the values read before the write are
			// what puts them back.
			return nil, common.CodeDataError, s.failDocumentMetadataWrite(ctx, documentID, beforeMetadata, intents, err)
		}
		// A field the save removed holds no value in this document any more, so
		// its recorded type goes with it once no other document of the dataset
		// still holds the field. The scan inside decides that: a stale contract
		// is recoverable, dropping a live one is not.
		if cleared := clearedMetadataKeys(beforeMetadata, req.MetaFields); len(cleared) > 0 {
			s.dropClearedMetadataFieldTypes(ctx, doc.KbID, cleared)
		}
		// An edit of the values is a version of its own: the store is not rebuilt by a
		// restore, so the timeline is what says whose metadata moved and when. The
		// intent is retired by the same commit; an edit that moved nothing owes no
		// version, so its intent is simply dropped.
		if configValueChanged(beforeMetadata, req.MetaFields) && kb != nil {
			// The version is part of the edit: a change the timeline cannot name
			// fails the request instead of leaving values no restore can reach - and
			// the values it just wrote go back to what they replaced.
			if err := recordDocumentMetadataEditEE(ctx, kb.ID, doc, beforeMetadata, req.MetaFields, intents); err != nil {
				cause := fmt.Errorf("failed to record the metadata history: %w", err)
				return nil, common.CodeServerError, s.failDocumentMetadataWrite(ctx, documentID, beforeMetadata, intents, cause)
			}
		} else {
			s.discardMetadataIntents(ctx, intents)
		}
	}
	if present["name"] && req.Name != nil && (doc.Name == nil || *req.Name != *doc.Name) {
		if err = s.updateDocumentNameOnly(ctx, doc, kb, *req.Name); err != nil {
			return nil, common.CodeDataError, err
		}
	}
	// A save resends the settings form, so parserUpdates is filled even when
	// nothing moved. The write stays - it also reconciles the row with the current
	// pipeline template - but the version and the settings history below do not: a
	// timeline entry for an edit the user never made would fill the history with
	// no-ops, each one restorable to the state it already holds.
	//
	// What counts as a change is the request's own selection, its pinned pipeline
	// version, and the parameters it submitted. A parameter the request omits is
	// the rebuild's business, not the user's: the template fills it in.
	parserSettingsChanged := len(parserUpdates) > 0 &&
		(selectionChanged || versionChanged ||
			(hasConfig && parserConfigSubmittedChanged(doc.ParserConfig, configPatch)))
	if len(parserUpdates) > 0 {
		// The settings and the version that records them commit together: what the
		// document parses under next and the history entry saying when it changed
		// cannot disagree, so a version that cannot be written leaves the settings
		// as they were.
		if code, writeErr := s.applyParserUpdatesWithVersion(ctx, datasetID, doc.ID, parserUpdates, parserSettingsChanged, req.ParserConfigDefaults); writeErr != nil {
			return nil, code, writeErr
		}
	}

	statusSaved := present["enabled"] && req.Enabled != nil
	if statusSaved {
		if err = s.applyDocumentStatusWithVersion(ctx, datasetID, doc, kb, *req.Enabled); err != nil {
			return nil, common.CodeServerError, err
		}
	}

	updatedDoc, err := s.documentDAO.GetByID(ctx, dao.DB, doc.ID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, common.CodeDataError, fmt.Errorf("can not get document by id:%s", doc.ID)
		}
		return nil, common.CodeDataError, fmt.Errorf("database operation failed: %w", err)
	}

	// A save that did not touch the status is the document's next chance to settle a
	// switch an earlier request left unfinished: the sweep puts the engine back from
	// the row, so the repair is the same one a startup would do. A save that did move
	// the status has just written it in the branch above.
	if !statusSaved {
		s.sweepProjectionIntentsForDocuments(ctx, []string{updatedDoc.ID})
	}

	// Every save is a chance to bring the title mirror back in line. It is a
	// projection of the row and mirroring it is idempotent, so a mirror an earlier
	// request could not write - or a rename whose retries were exhausted - is
	// repaired by the next edit. A request that renamed the document has just
	// mirrored it and does not repeat the write.
	//
	// The projection lock keeps that repair from stamping an old name over a rename:
	// the name is re-read while the lock is held, so what is mirrored is the name the
	// row holds at that moment, not the copy this request started from.
	if s.docEngine != nil && kb != nil && !present["name"] {
		unlock, lockErr := lockDocumentProjection(ctx, updatedDoc.ID)
		if lockErr != nil {
			return nil, common.CodeServerError, lockErr
		}
		if current, getErr := s.documentDAO.GetByID(ctx, dao.DB, updatedDoc.ID); getErr == nil && current != nil {
			updatedDoc = current
		}
		if name := documentNameOf(updatedDoc); name != "" {
			if mirrorErr := s.mirrorDocumentTitleWithRetry(ctx, updatedDoc, kb, name); mirrorErr != nil {
				common.Warn("document: the title mirror is still behind after the retries; the next save mirrors it again",
					zap.String("docID", updatedDoc.ID), zap.Error(mirrorErr))
			}
		}
		unlock()
	}

	metaFields := map[string]interface{}{}
	if s.docEngine != nil && s.metadataSvc != nil {
		metaFields, _ = s.GetDocumentMetadataByID(ctx, updatedDoc.ID)
	}

	resp, err := s.toUpdateDatasetDocumentResponse(ctx, updatedDoc, metaFields)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	return resp, common.CodeSuccess, nil
}

func activeTaskStatusLabel(status string) string {
	switch status {
	case common.CREATED, common.SCHEDULED:
		return "Queued"
	case common.RUNNING, common.STOPPING:
		return "Parsing"
	default:
		return status
	}
}

// validateDocumentModifiable rejects configuration edits while the document is
// actively parsing or scheduled.
func (s *DocumentService) validateDocumentModifiable(ctx context.Context, doc *entity.Document) (common.ErrorCode, error) {
	if s.ingestionTaskDAO == nil {
		return common.CodeServerError, errors.New("ingestion task DAO not initialized")
	}
	if doc == nil || doc.ID == "" {
		return common.CodeDataError, errors.New("document is nil or has empty ID")
	}
	task, err := s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, doc.ID)
	if err != nil {
		return common.CodeServerError, fmt.Errorf("failed to get ingestion task for document %s: %w", doc.ID, err)
	}
	if task == nil {
		return common.CodeSuccess, nil
	}
	switch {
	case common.IsActiveTaskStatus(task.Status):
		return common.CodeDataError, fmt.Errorf(
			"document is currently %q and cannot be modified; stop parsing or wait for it to finish before updating its configuration", activeTaskStatusLabel(task.Status))
	case common.IsTerminalTaskStatus(task.Status):
		return common.CodeSuccess, nil
	default:
		return common.CodeDataError, fmt.Errorf("document has unrecognized task status %q", task.Status)
	}
}

func (s *DocumentService) validateDatasetDocumentUpdate(ctx context.Context, datasetID, documentID string, doc *entity.Document, req *UpdateDatasetDocumentRequest, present map[string]bool) (common.ErrorCode, error) {
	if req == nil {
		return common.CodeDataError, errors.New("invalid request payload")
	}

	if len(present) > 0 {
		if code, err := s.validateDocumentModifiable(ctx, doc); err != nil {
			return code, err
		}
	}
	if present["progress"] && req.Progress != nil {
		if *req.Progress > 1 {
			return common.CodeDataError, fmt.Errorf("Field: <progress> - Message: <Input should be less than or equal to 1> - Value: <%s>", pythonFloatRepr(*req.Progress))
		}
	}
	if err := validateImmutableDocumentFields(doc, immutableDocumentFields{
		chunkNum:            requestField(req.ChunkCount, present["chunk_count"]),
		chunkNumRequestName: "chunk_count",
		tokenNum:            requestField(req.TokenCount, present["token_count"]),
		tokenNumRequestName: "token_count",
		progress:            requestField(req.Progress, present["progress"]),
	}); err != nil {
		return common.CodeDataError, err
	}

	if present["enabled"] {
		if req.Enabled == nil || (*req.Enabled != 0 && *req.Enabled != 1) {
			return common.CodeDataError, errors.New("`enabled` value invalid, only accept 0 or 1")
		}
	}

	if present["chunk_method"] {
		if req.ChunkMethod == nil || strings.TrimSpace(*req.ChunkMethod) == "" {
			return common.CodeDataError, errors.New("`chunk_method` (empty string) is not valid")
		}
		if err := validateDatasetParserID(*req.ChunkMethod); err != nil {
			return common.CodeDataError, err
		}
	}

	if present["parse_type"] || present["parser_id"] || present["pipeline_id"] {
		if _, err := service.FromRequest(req.ParseType, req.ParserID, req.PipelineID); err != nil {
			return common.CodeDataError, err
		}
		// The explicit selection block names the same thing chunk_method does,
		// so it must clear the same bar: a document parses with a dataset
		// pipeline, never with a memory pipeline that declares no file family.
		if req.ParseType != nil && *req.ParseType == int(service.ParseModeBuiltIn) && req.ParserID != nil {
			if err := validateDatasetParserID(*req.ParserID); err != nil {
				return common.CodeDataError, err
			}
		}
	}
	if present["name"] {
		if req.Name == nil {
			return common.CodeDataError, errors.New("Field: <name> - Message: <Input should be a valid string> - Value: <None>")
		}
		if code, err := s.validateDocumentName(ctx, doc, *req.Name); err != nil {
			return code, err
		}
	}

	if present["meta_fields"] {
		if err := validateMetaFields(req.MetaFields); err != nil {
			return common.CodeDataError, err
		}
	}
	if present["parser_config"] && req.ParserConfig != nil {
		if err := pipelinepkg.NormalizeParserConfigPages(req.ParserConfig); err != nil {
			return common.CodeDataError, err
		}
	}

	return common.CodeSuccess, nil
}

// validateDatasetParserID rejects a parser_id that does not name a dataset
// parsing pipeline. Memory pipelines register as builtin templates too, but they
// consume memory messages and declare no file family, so a document bound to one
// never parses; the file-family check cannot catch it because a pipeline that
// declares no family at all has nothing to fail against.
func validateDatasetParserID(parserID string) error {
	registry, err := pipelinepkg.DefaultRegistry()
	if err != nil {
		return fmt.Errorf("builtin pipeline registry: %w", err)
	}
	if _, ok := registry.DatasetTemplate(parserID); !ok {
		return fmt.Errorf("unknown builtin parser_id: %s", strings.TrimSpace(parserID))
	}
	return nil
}

func requestField[T any](value *T, present bool) *T {
	if !present {
		return nil
	}
	return value
}

// validateDocumentName checks the new document name in order: length check
// (101), extension check (101), then duplicate check (102).
func (s *DocumentService) validateDocumentName(ctx context.Context, doc *entity.Document, newName string) (common.ErrorCode, error) {
	if err := common.ValidateNameRunes(newName, common.NameLimit255); err != nil {
		return common.CodeArgumentError, err
	}

	oldName := ""
	if doc.Name != nil {
		oldName = *doc.Name
	}

	if strings.ToLower(filepath.Ext(newName)) != strings.ToLower(filepath.Ext(oldName)) {
		return common.CodeArgumentError, errors.New("the extension of file can't be changed")
	}

	available, err := common.NameAvailable(oldName, newName, func(candidate string) (bool, error) {
		return s.documentDAO.NameExistsInKB(ctx, dao.DB, doc.KbID, candidate)
	})
	if err != nil {
		return common.CodeServerError, err
	}
	if !available {
		return common.CodeDataError, errors.New("duplicated document name in the same dataset")
	}

	return common.CodeSuccess, nil
}

func isPresentationFile(name *string) bool {
	if name == nil {
		return false
	}
	ext := strings.ToLower(filepath.Ext(*name))
	return ext == ".ppt" || ext == ".pptx" || ext == ".pages"
}

// validateMetaFields rejects the shapes no metadata field can hold: an object, or
// a list that is not a list of values. The wording is the one this check has
// always used; which shapes are accepted is common.IsMetadataValueShape, so a
// whole-document save and an incremental update take exactly the same values.
func validateMetaFields(meta map[string]any) error {
	if meta == nil {
		return nil
	}

	for _, v := range meta {
		if common.IsMetadataValueShape(v) {
			continue
		}
		if list, ok := v.([]any); ok {
			return fmt.Errorf("Field: <meta_fields> - Message: <The type is not supported in list: %s> - Value: <%s>", pyRepr(list), pyRepr(map[string]interface{}(meta)))
		}
		return fmt.Errorf("Field: <meta_fields> - Message: <The type is not supported: %s> - Value: <%s>", pyRepr(v), pyRepr(map[string]interface{}(meta)))
	}

	return nil
}

// updateDocumentNameOnly renames a document and records the rename as a version
// of its own: a name is metadata, not content, so the timeline says who renamed
// which file while the document set is left alone (it is keyed on ids, and the
// names it carries are a snapshot of the moment it was taken).
//
// The title mirror is written before the row, not after it. The mirror is the
// engine's copy of `documents.name`, and the two cannot commit together; writing
// the engine first is what lets a refusal be reported as a rename that did not
// happen - the row, the version and the caller's view all stay as they were, and
// there is no half-renamed document to explain. The intent written first is what
// puts the mirror back if the process dies between the two steps (see
// document_projection_intent.go).
func (s *DocumentService) updateDocumentNameOnly(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase, newName string) error {
	// Captured before the row moves: a version older than this rename has no
	// rename of its own to answer with, so this entry carries the name it replaced
	// and is what that older version reads (see datasetVersionDocumentNames).
	previousName := ""
	if doc.Name != nil {
		previousName = *doc.Name
	}
	renameRows := func(tx *gorm.DB) error {
		return s.renameDocumentRows(ctx, tx, doc, newName, previousName)
	}
	if kb == nil {
		// No dataset to version the rename under, and no language to mirror with:
		// the row is the whole record.
		return dao.DB.WithContext(ctx).Transaction(renameRows)
	}

	// Settle what an earlier rename of this document left behind, before writing the
	// mirror this one replaces. Best effort: a row it cannot repair is superseded by
	// the intent below.
	s.sweepProjectionIntentsForDocuments(ctx, []string{doc.ID})

	intents, intentErr := s.beginProjectionIntents(ctx, kb.ID, kb.TenantID, entity.ProjectionKindTitle,
		[]projectionWrite{{docID: doc.ID, before: previousName, after: newName}})
	if intentErr != nil {
		return fmt.Errorf("the rename could not be recorded: %w", intentErr)
	}

	// The mirror is written under the document's projection lock, held until the
	// row commits: the sweep repairs by reading the row, so it must not run between
	// the mirror and the transaction that makes it visible.
	unlock, lockErr := lockDocumentProjection(ctx, doc.ID)
	if lockErr != nil {
		return lockErr
	}
	defer unlock()

	if s.docEngine != nil {
		if err := s.mirrorDocumentTitleWithRetry(ctx, doc, kb, newName); err != nil {
			// A refused write is not proof the mirror did not move, so the old title is
			// written back rather than assumed: the row still holds it, and the intent
			// stays until the mirror agrees.
			cause := fmt.Errorf("the document store refused the new title: %w", err)
			if undoErr := s.mirrorDocumentTitle(ctx, doc, kb, previousName); undoErr != nil {
				return fmt.Errorf("%w; the document store also refused to put the old title back: %w", cause, undoErr)
			}
			s.discardProjectionIntents(ctx, intents)
			return cause
		}
	}

	err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock KB before document/file rows, matching removal and counter writers.
		if err := dao.LockDatasetRow(ctx, tx, kb.ID); err != nil {
			return err
		}
		if err := renameRows(tx); err != nil {
			return err
		}
		recorded, err := datasetversion.RecordContentVersionChanges(
			ctx, tx, kb.ID, entity.DatasetVersionKindDocumentRename,
			[]entity.DatasetVersionChange{{
				DocID:        doc.ID,
				Entity:       entity.DatasetVersionChangeEntityDocument,
				Action:       entity.DatasetVersionChangeActionRename,
				Name:         newName,
				PreviousName: previousName,
			}})
		if err != nil {
			return err
		}
		return markProjectionIntentsRecorded(ctx, tx, intents, recorded)
	})
	if err != nil {
		cause := fmt.Errorf("the rename was not applied: %w", err)
		if s.docEngine == nil {
			s.discardProjectionIntents(ctx, intents)
			return cause
		}
		// The mirror is already the new name; the row still holds the old one, so put
		// the mirror back. A mirror that cannot be put back keeps its intent, and the
		// sweep finishes the job when the row agrees.
		if undoErr := s.mirrorDocumentTitle(ctx, doc, kb, previousName); undoErr != nil {
			return fmt.Errorf("%w; the document store also refused to put the old title back: %w", cause, undoErr)
		}
		s.discardProjectionIntents(ctx, intents)
		return cause
	}
	return nil
}

// applyParserUpdatesWithVersion writes a document's new parse settings and, when
// they moved, the version that records them - in one transaction.
//
// The settings the document will parse under next and the history entry that says
// when they changed cannot disagree: a version that cannot be written leaves the
// settings as they were, and a settings write that fails leaves no history. The
// caller keeps the two failures distinguishable, so a storage error still reports
// as data and a history error as server.
func (s *DocumentService) applyParserUpdatesWithVersion(ctx context.Context, datasetID, docID string, updates map[string]interface{}, changed bool, panelDefaults map[string]any) (common.ErrorCode, error) {
	code := common.CodeSuccess
	err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock KB before the document write to match settings/removal lock order.
		if err := dao.LockDatasetRow(ctx, tx, datasetID); err != nil {
			return err
		}
		if err := s.documentDAO.UpdateByID(ctx, tx, docID, updates); err != nil {
			code = common.CodeDataError
			return err
		}
		if !changed {
			return nil
		}
		// The state rows are built from the settings the row now carries, so the
		// document is read back inside the transaction rather than reused from
		// before the write.
		updated, err := s.documentDAO.GetByID(ctx, tx, docID)
		if err != nil {
			code = common.CodeDataError
			return fmt.Errorf("failed to reload document %s for its settings version: %w", docID, err)
		}
		if err := recordDocumentVersionSettingsTx(ctx, tx, datasetID,
			[]entity.DatasetVersionChange{documentVersionChange(entity.DatasetVersionChangeActionUpdate, updated)},
			[]*entity.Document{updated}, entity.JSONMap(panelDefaults)); err != nil {
			code = common.CodeServerError
			return fmt.Errorf("failed to record the settings history: %w", err)
		}
		return nil
	})
	return code, err
}

// RenameDocumentForRestore puts a document back under the name it carried at the
// version being restored, and reports whether it moved.
//
// No version is recorded here: the restore that calls this records one version for
// the whole operation, and a rename version written mid-restore would describe a
// state the restore itself is undoing. A name another document of the dataset
// already holds is refused with ErrDocumentNameTaken - the caller keeps the current
// name rather than failing, because the content still came back.
func (s *DocumentService) RenameDocumentForRestore(ctx context.Context, datasetID, docID, name string) (bool, error) {
	name = strings.TrimSpace(name)
	if datasetID == "" || docID == "" || name == "" || dao.DB == nil {
		return false, nil
	}
	doc, err := s.documentDAO.GetByID(ctx, dao.DB, docID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// The document did not come back (its row was gone), so there is no
			// row to rename.
			return false, nil
		}
		return false, fmt.Errorf("load document %s for its restore: %w", docID, err)
	}
	if doc == nil || doc.KbID != datasetID {
		return false, nil
	}
	if doc.Name != nil && *doc.Name == name {
		return false, nil
	}
	taken, err := s.documentDAO.NameExistsInKB(ctx, dao.DB, datasetID, name)
	if err != nil {
		return false, fmt.Errorf("check the restored name of %s: %w", docID, err)
	}
	if taken {
		return false, ErrDocumentNameTaken
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, dao.DB, datasetID)
	if err != nil {
		return false, fmt.Errorf("load dataset %s for a document rename: %w", datasetID, err)
	}
	if kb == nil {
		return false, nil
	}
	return true, s.renameDocumentRow(ctx, doc, kb, name)
}

// renameDocumentRow writes the name onto the document row, the file row it came
// from and the title fields of its chunks. It records nothing: a user rename wraps
// it with a version, a restore does not (it has one of its own).
//
// The title mirror is written before the row, like a user rename does: the two
// cannot commit together, and this order is the one that lets a refusal leave
// nothing half-renamed behind. The intent written first is what puts the mirror
// back if the process dies between the steps (see document_projection_intent.go).
// The intent is retired in the row's transaction rather than under a version of
// its own: the restore that called this records one number for the whole
// operation, and this rename is part of it.
func (s *DocumentService) renameDocumentRow(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase, newName string) error {
	if s.docEngine == nil || kb == nil {
		// No engine to mirror with: the row is the whole record.
		return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return s.renameDocumentRows(ctx, tx, doc, newName, "")
		})
	}

	previousName := ""
	if doc.Name != nil {
		previousName = *doc.Name
	}

	// Settle what an earlier rename of this document left behind, before writing
	// the mirror this one replaces. Best effort: a row it cannot repair is
	// superseded by the intent below.
	s.sweepProjectionIntentsForDocuments(ctx, []string{doc.ID})

	intents, intentErr := s.beginProjectionIntents(ctx, kb.ID, kb.TenantID, entity.ProjectionKindTitle,
		[]projectionWrite{{docID: doc.ID, before: previousName, after: newName}})
	if intentErr != nil {
		return fmt.Errorf("the restore rename could not be recorded: %w", intentErr)
	}

	// The mirror is written under the document's projection lock, held until the
	// row commits: the sweep repairs by reading the row, so it must not run
	// between the mirror and the transaction that makes it visible.
	unlock, lockErr := lockDocumentProjection(ctx, doc.ID)
	if lockErr != nil {
		return lockErr
	}
	defer unlock()

	if err := s.mirrorDocumentTitleWithRetry(ctx, doc, kb, newName); err != nil {
		// A refused write is not proof the mirror did not move, so the old title is
		// written back rather than assumed.
		cause := fmt.Errorf("the document store refused the new title: %w", err)
		if undoErr := s.mirrorDocumentTitle(ctx, doc, kb, previousName); undoErr != nil {
			return fmt.Errorf("%w; the document store also refused to put the old title back: %w", cause, undoErr)
		}
		s.discardProjectionIntents(ctx, intents)
		return cause
	}

	err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.renameDocumentRows(ctx, tx, doc, newName, ""); err != nil {
			return err
		}
		// Version zero: the restore that called this records the number the rename
		// is described by, so the intent is retired as "recorded by its flow".
		return markProjectionIntentsRecorded(ctx, tx, intents, 0)
	})
	if err != nil {
		// The mirror already holds the new name while the row still holds the old
		// one, so the mirror is put back. A mirror that cannot be put back keeps its
		// intent, and the sweep finishes the job when the row agrees.
		cause := fmt.Errorf("the restore rename was not applied: %w", err)
		if undoErr := s.mirrorDocumentTitle(ctx, doc, kb, previousName); undoErr != nil {
			return fmt.Errorf("%w; the document store also refused to put the old title back: %w", cause, undoErr)
		}
		s.discardProjectionIntents(ctx, intents)
		return cause
	}
	return nil
}

// renameDocumentRows writes the name onto the document row and the file row it
// came from, inside the caller's transaction. It records nothing and touches no
// engine: the request path commits a version with it, and the search mirror is
// written before that commit.
//
// A non-empty previousName guards the row write: it only lands while the row still
// holds that name, so a rename that raced another one fails instead of overwriting
// it - the mirror this request already wrote is then put back from a name that is
// still the row's.
func (s *DocumentService) renameDocumentRows(ctx context.Context, tx *gorm.DB, doc *entity.Document, newName, previousName string) error {
	if previousName != "" {
		result := tx.WithContext(ctx).Model(&entity.Document{}).
			Where("id = ? AND name = ?", doc.ID, previousName).
			Updates(map[string]interface{}{"name": newName})
		if result.Error != nil {
			return fmt.Errorf("database error (Document rename): %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("document: %s was renamed by another request; this one is refused", doc.ID)
		}
	} else if err := s.documentDAO.UpdateByID(ctx, tx, doc.ID, map[string]interface{}{"name": newName}); err != nil {
		return fmt.Errorf("database error (Document rename): %w", err)
	}

	mappings, err := s.file2DocumentDAO.GetByDocumentID(ctx, tx, doc.ID)
	if err == nil && len(mappings) > 0 && mappings[0].FileID != nil && s.fileDAO != nil {
		if err = s.fileDAO.UpdateByID(ctx, tx, *mappings[0].FileID, map[string]interface{}{"name": newName}); err != nil {
			return fmt.Errorf("file rename failed after document rename: %w", err)
		}
	}
	return nil
}

const (
	// titleMirrorAttempts is how many times a title mirror is tried before the
	// failure is reported. The engine refusing twice in a row is not a blip, and the
	// request should not pay for a fourth try.
	titleMirrorAttempts = 3
	// titleMirrorRetryDelay is the pause between those attempts: long enough for a
	// dropped connection to be re-established, short enough that a rename still feels
	// immediate.
	titleMirrorRetryDelay = 50 * time.Millisecond
)

// mirrorDocumentTitleWithRetry mirrors the title, retrying a refusal a couple of
// times before reporting it.
//
// The engine title is a projection of the row, and the row is already committed, so
// there is nothing to undo when the mirror fails - only something to try again. The
// retries cover the failure that is worth covering (a connection that dropped or an
// engine that was busy for a moment); a longer outage is left to the next save of the
// document, which mirrors the title again (see UpdateDatasetDocument).
func (s *DocumentService) mirrorDocumentTitleWithRetry(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase, newName string) error {
	var err error
	for attempt := 1; attempt <= titleMirrorAttempts; attempt++ {
		if err = s.mirrorDocumentTitle(ctx, doc, kb, newName); err == nil {
			return nil
		}
		if attempt == titleMirrorAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(titleMirrorRetryDelay):
		}
	}
	return err
}

// mirrorDocumentTitle rewrites the document name on the chunks: docnm_kwd and the
// title tokens are a projection of the document row, which is what the rename
// itself commits.
func (s *DocumentService) mirrorDocumentTitle(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase, newName string) error {
	language := ""
	if kb.Language != nil {
		language = *kb.Language
	}
	tok := tokenizer.New(language)
	titleTks, _ := tok.Tokenize(newName)
	titleSmTks, _ := tok.FineGrainedTokenize(titleTks)
	indexName := fmt.Sprintf("ragflow_%s", kb.TenantID)
	docEngineType := engine.Type(s.docEngine)
	if doc.ChunkNum == 0 && (docEngineType == engine.EngineElasticsearch || docEngineType == engine.EngineOpenSearch) {
		exists, err := s.docEngine.ChunkStoreExists(ctx, indexName, doc.KbID)
		if err != nil {
			return err
		}
		if !exists {
			return nil
		}
	}
	return s.docEngine.UpdateChunks(
		ctx,
		map[string]interface{}{"doc_id": doc.ID},
		map[string]interface{}{
			"docnm_kwd":    newName,
			"title_tks":    titleTks,
			"title_sm_tks": titleSmTks,
		},
		indexName,
		doc.KbID,
	)
}

func (s *DocumentService) toUpdateDatasetDocumentResponse(ctx context.Context, doc *entity.Document, metaFields map[string]interface{}) (*UpdateDatasetDocumentResponse, error) {
	if metaFields == nil {
		metaFields = map[string]interface{}{}
	}
	ingestionStatus := "UNSTART"
	var task *entity.IngestionTask
	if s.ingestionTaskDAO != nil && doc != nil && doc.ID != "" {
		var err error
		task, err = s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, doc.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get ingestion task for document %s: %w", doc.ID, err)
		}
		if task != nil && task.Status != "" {
			ingestionStatus = task.Status
		}
	}
	latestEventsByDocument, err := s.latestIngestionEventsByDocument(ctx, map[string]*entity.IngestionTask{doc.ID: task})
	if err != nil {
		common.Warn(fmt.Sprintf("get latest ingestion event for document %s: %v", doc.ID, err))
		latestEventsByDocument = make(map[string]*service.IngestionEventItem)
	}
	return &UpdateDatasetDocumentResponse{
		ID:                   doc.ID,
		Thumbnail:            doc.Thumbnail,
		DatasetID:            doc.KbID,
		ParserID:             doc.ParserID,
		PipelineID:           doc.PipelineID,
		PipelineVersionID:    doc.PipelineVersionID,
		ParserConfig:         pipelinepkg.NormalizeBuiltinParserConfig(doc.ParserID, doc.PipelineID, doc.ParserConfig),
		SourceType:           doc.SourceType,
		Type:                 doc.Type,
		CreatedBy:            doc.CreatedBy,
		Name:                 doc.Name,
		Location:             doc.Location,
		Size:                 doc.Size,
		TokenCount:           doc.TokenNum,
		ChunkCount:           doc.ChunkNum,
		Progress:             doc.Progress,
		ProgressMsg:          doc.ProgressMsg,
		LatestIngestionEvent: latestEventsByDocument[doc.ID],
		ProcessBeginAt:       doc.ProcessBeginAt,
		ProcessDuration:      doc.ProcessDuration,
		ContentHash:          doc.ContentHash,
		MetaFields:           metaFields,
		Suffix:               doc.Suffix,
		IngestionStatus:      ingestionStatus,
		Status:               doc.Status,
		CreateTime:           doc.CreateTime,
		CreateDate:           doc.CreateDate,
		UpdateTime:           doc.UpdateTime,
		UpdateDate:           doc.UpdateDate,
	}, nil
}

// validDocumentChunkMethods lists the allowed chunk_method values for document updates.
var validDocumentChunkMethods = map[string]bool{
	"naive": true, "manual": true, "qa": true, "table": true, "paper": true,
	"book": true, "laws": true, "presentation": true, "picture": true,
	"one": true, "knowledge_graph": true, "email": true, "tag": true,
}

// pythonFloatRepr formats a float so integral values keep a trailing ".0"
// (e.g. 1.0) and non-integral values use compact general notation.
func pythonFloatRepr(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.1f", v)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// pyRepr renders a decoded JSON value (None, True/False, single-quoted
// strings) for "Field: <f> - Message: <m> - Value: <v>" validation error
// messages.
func pyRepr(v interface{}) string {
	switch typed := v.(type) {
	case nil:
		return "None"
	case string:
		return "'" + strings.ReplaceAll(typed, "'", "\\'") + "'"
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case float64:
		if typed == math.Trunc(typed) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'g', -1, 64)
	case float32:
		return pyRepr(float64(typed))
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case []interface{}:
		parts := make([]string, len(typed))
		for i, item := range typed {
			parts[i] = pyRepr(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]interface{}:
		parts := make([]string, 0, len(typed))
		for k, item := range typed {
			parts = append(parts, pyRepr(k)+": "+pyRepr(item))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprintf("%v", v)
}

// documentMetadataBeforeWrite reads the metadata values a save is about to replace,
// and reports whether this deployment keeps them in a store at all.
//
// The two answers used to be one: "no values" and "cannot tell" both came back as
// nil, and the caller wrote over both. They are not the same. No store means the
// deployment keeps no metadata history, so there is nothing a version could put
// back and the edit proceeds on its own. A store that is wired but unreadable is a
// refusal: the values nobody read are the only copy of what the write replaces, so
// writing over them is the one change no restore can undo.
func (s *DocumentService) documentMetadataBeforeWrite(ctx context.Context, docID string) (map[string]interface{}, bool, error) {
	if s.docEngine == nil || s.metadataSvc == nil || !s.metadataSvc.Available() || docID == "" {
		return nil, false, nil
	}
	meta, err := s.GetDocumentMetadataByID(ctx, docID)
	if err != nil {
		return nil, true, err
	}
	// A store that holds nothing reads as an empty map, which is what makes
	// "nothing moved" detectable.
	if meta == nil {
		meta = map[string]interface{}{}
	}
	// The copy is what the pre-image means: an engine may hand back the map it
	// stores, and a write that deletes keys from it in place would leave the
	// pre-image equal to the values it replaced - so the change would look like
	// no change, and the version that describes it would never be recorded.
	return cloneDocumentMetadata(meta), true, nil
}

// documentNameOf is a document's display name, empty when the row carries none.
func documentNameOf(doc *entity.Document) string {
	if doc == nil || doc.Name == nil {
		return ""
	}
	return *doc.Name
}

// Lift setups before merging so a saved flat field cannot shadow a new value.
func normalizeDocumentParserPatch(stored entity.JSONMap, patch map[string]any) map[string]any {
	normalized := pipelinepkg.NormalizeParserConfigSetups(patch)
	for id, raw := range normalized {
		if !common.IsParserComponentID(id) {
			continue
		}
		params, _ := raw.(map[string]any)
		pdf, _ := params["pdf"].(map[string]any)
		method, hasMethod := pdf["parse_method"]
		_, hasLayout := pdf["layout_recognizer"]
		if hasMethod == hasLayout {
			// Both fields were supplied explicitly, or neither was edited.
			continue
		}

		submitted, _ := method.(string)
		submitted = strings.TrimSpace(submitted)
		byID := common.IsUUID(submitted)
		ref := submitted
		if hasLayout || byID {
			prev, _ := stored[id].(map[string]any)
			prevPDF, _ := prev["pdf"].(map[string]any)
			savedMethod, _ := prevPDF["parse_method"].(string)
			ref = strings.TrimSpace(savedMethod)
		}
		at := strings.LastIndexByte(ref, '@')
		engine := strings.ToLower(ref[at+1:])
		if engine != "monkeyocr" && engine != "monkeyocrv2" {
			continue
		}
		if !byID && at < 0 {
			continue
		}

		params, pdf = maps.Clone(params), maps.Clone(pdf)
		if byID {
			// Let dispatch resolve the new ID's provider and access. The saved
			// layout would otherwise take precedence over the new ID.
			pdf["parse_method"], pdf["layout_recognizer"] = submitted, ""
		} else {
			// A layout-only edit must not fall back to an inherited composite
			// when the caller clears the instance.
			pdf["parse_method"] = engine
			if !hasLayout {
				pdf["layout_recognizer"] = ref
			}
		}
		params["pdf"] = pdf
		normalized[id] = params
	}
	return normalized
}

// parserConfigSubmittedChanged reports whether the configuration a save carries
// differs from the one the document holds.
//
// Only the parameters the request names are compared. The settings form resends
// the values it shows and omits the rest, and the rebuild that follows fills every
// omitted parameter from the pipeline template; a template default arriving is not
// an edit the user made, so it must not append a version to the timeline.
//
// Values compare through their JSON form, so a number read back from storage as
// float64 equals the int the request carried, and an unset parameter (absent,
// null or empty) equals another unset one - the form renders all three as one
// empty field.
func parserConfigSubmittedChanged(stored entity.JSONMap, submitted map[string]any) bool {
	if len(submitted) == 0 {
		return false
	}
	return configValueChanged(stored, submitted)
}

// configValueChanged descends into the objects a parameter is nested in. A
// component the stored row does not carry reads as an empty one, so a component
// whose submitted values are all unset is not a change either.
func configValueChanged(stored any, submitted any) bool {
	submittedObject, submittedIsObject := submitted.(map[string]any)
	if !submittedIsObject {
		return configValueKey(stored) != configValueKey(submitted)
	}
	storedObject, storedIsObject := stored.(map[string]any)
	if !storedIsObject {
		if jsonMap, ok := stored.(entity.JSONMap); ok {
			storedObject, storedIsObject = jsonMap, true
		}
	}
	if !storedIsObject {
		storedObject = map[string]any{}
	}
	for key, value := range submittedObject {
		if configValueChanged(storedObject[key], value) {
			return true
		}
	}
	return false
}

// configValueKey renders one parameter for comparison: an unset value
// answers the empty key, everything else answers its JSON form.
func configValueKey(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok && text == "" {
		return ""
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(encoded)
}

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
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/server"
	"ragflow/internal/service"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const datasetPagerankUpdateTimeout = 30 * time.Second

type datasetPagerankUpdate struct {
	value     int64
	index     string
	datasetID string
}

func (d *DatasetService) UpdateDataset(ctx context.Context, datasetID string, req service.UpdateDatasetRequest) (map[string]interface{}, common.ErrorCode, error) {
	datasetID = strings.TrimSpace(datasetID)
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	// The row read here also feeds the embedding-switch guard below, which
	// costs an engine round trip and a provider call: it has to run before the
	// transaction opens rather than under the row lock.
	kb, err := d.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			code, permissionErr := permissionresponse.NormalizeHidden(permission.ErrResourceNotFound)
			return nil, code, permissionErr
		}
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}

	connectorsProvided := req.Connectors != nil
	connectors := make([]service.DatasetConnectorRequest, 0)
	if req.Connectors != nil {
		connectors = *req.Connectors
	}

	connectorLinks := make([]dao.DatasetConnectorLink, 0, len(connectors))
	if connectorsProvided {
		for _, connector := range connectors {
			connectorID := strings.TrimSpace(connector.ID)
			if connectorID == "" {
				return nil, common.CodeDataError, errors.New("connector id is required")
			}
			connectorLinks = append(connectorLinks, dao.DatasetConnectorLink{
				ID:        connectorID,
				AutoParse: connector.AutoParse,
			})
		}
	}

	simpleUpdates := make(map[string]interface{})

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, common.CodeDataError, errors.New("String should have at least 1 character")
		}
		if utf8.RuneCountInString(name) > entity.DatasetNameLimit {
			return nil, common.CodeDataError, fmt.Errorf("String should have at most %d characters", entity.DatasetNameLimit)
		}
		simpleUpdates["name"] = name
	}
	if req.Avatar != nil {
		if len(*req.Avatar) > 65535 {
			return nil, common.CodeDataError, errors.New("String should have at most 65535 characters")
		}
		if err := validateDatasetAvatar(*req.Avatar); err != nil {
			return nil, common.CodeDataError, err
		}
		simpleUpdates["avatar"] = *req.Avatar
	}
	if req.Description != nil {
		if len(*req.Description) > 65535 {
			return nil, common.CodeDataError, errors.New("String should have at most 65535 characters")
		}
		simpleUpdates["description"] = *req.Description
	}
	if req.Language != nil {
		language, err := normalizeDatasetLanguage(*req.Language)
		if err != nil {
			return nil, common.CodeDataError, err
		}
		simpleUpdates["language"] = language
	}
	if req.Permission != nil {
		permission := strings.TrimSpace(*req.Permission)
		if permission != "me" && permission != "team" {
			return nil, common.CodeDataError, errors.New("Input should be 'me' or 'team'")
		}
		simpleUpdates["permission"] = permission
	}

	// Validate the parse_type/parser_id/pipeline_id triple. FromRequest rejects
	// any partial or contradictory combination (e.g. an id without parse_type,
	// or both ids). A fully-absent block is allowed on update and means "keep
	// current" — handled below via Resolve.
	sel, modeErr := service.FromRequest(req.ParseType, req.ParserID, req.PipelineID)
	if modeErr != nil {
		return nil, common.CodeDataError, modeErr
	}
	if sel != nil {
		if sel.IsBuiltIn() && req.PipelineID != nil {
			req.PipelineID = nil
		}
		if sel.IsPipeline() && req.ParserID != nil {
			req.ParserID = nil
		}
	}

	var pipelineID *string
	if req.PipelineID != nil {
		normalizedPipelineID, err := normalizeDatasetPipelineID(*req.PipelineID)
		if err != nil {
			return nil, common.CodeDataError, err
		}
		pipelineID = normalizedPipelineID
	}

	parserID, parserIDProvided, err := datasetUpdateParserID(req)
	if err != nil {
		return nil, common.CodeDataError, err
	}

	embdID, embdIDProvided, err := datasetUpdateEmbeddingID(req)
	if err != nil {
		return nil, common.CodeDataError, err
	}

	if req.ParserConfig != nil {
		dropped, err := ValidateParserConfig(req.ParserConfig)
		if len(dropped) > 0 {
			common.Warn("dropping unscoped (flat) parser_config keys; keys must be component-scoped (contain ':')",
				zap.Strings("keys", dropped),
				zap.String("dataset_id", datasetID),
				zap.String("user_id", userID),
			)
		}
		if err != nil {
			return nil, common.CodeArgumentError, err
		}
		if err = pipelinepkg.NormalizeParserConfigPages(req.ParserConfig); err != nil {
			return nil, common.CodeDataError, err
		}
	}

	var requestedPagerank int64
	pagerankRequested := req.Pagerank != nil
	if pagerankRequested {
		requestedPagerank = *req.Pagerank
		if *req.Pagerank < 0 {
			return nil, common.CodeDataError, errors.New("input should be greater than or equal to 0")
		}
		if *req.Pagerank > 100 {
			return nil, common.CodeDataError, errors.New("input should be less than or equal to 100")
		}
		if d.docEngine == nil {
			return nil, common.CodeServerError, errors.New("document engine is not initialized")
		}
	}

	requestedAnyUpdate := len(simpleUpdates) > 0 || connectorsProvided || parserIDProvided ||
		pipelineID != nil || embdIDProvided || pagerankRequested || req.ParserConfig != nil || req.ParserConfigProvided || req.PipelineVersionID != nil
	if !requestedAnyUpdate {
		return nil, common.CodeDataError, errors.New("no properties were modified")
	}
	if err := service.CheckDatasetRole(ctx, permission.ActionWrite); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	// A switch to a model with a different dimension leaves every stored vector
	// in a column retrieval no longer queries. The console refuses it before
	// submitting; repeat the dimension half of that check here so an API client
	// cannot skip it. Authorize before engine and provider work; the update is
	// authorized again under the row lock, which stays the authority.
	if embdIDProvided && embeddingSwitchNeedsCheck(kb, embdID) {
		if accessErr := permission.NewDatabaseChecker(dao.DB).CheckResource(
			ctx,
			permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID},
			permission.OperationShare,
		); accessErr != nil {
			code, permissionErr := permissionresponse.NormalizeHidden(accessErr)
			return nil, code, permissionErr
		}
		if code, switchErr := d.validateEmbeddingSwitch(ctx, kb, embdID); switchErr != nil {
			return nil, code, switchErr
		}
	}

	txCode := common.CodeSuccess
	var updatedKB *entity.Knowledgebase
	var linkedConnectors []*dao.ConnectorDatasetListItem
	var scheduledTaskIDs []string
	var pagerankUpdate *datasetPagerankUpdate
	err = dao.DB.Transaction(func(tx *gorm.DB) error {
		lockedKB, code, authErr := d.lockAccessibleDatasetForUpdate(ctx, tx, datasetID)
		if authErr != nil {
			txCode = code
			return authErr
		}
		if sel != nil || pipelineID != nil || req.ParserConfig != nil || req.ParserConfigProvided {
			current := service.CurrentSelection(lockedKB.ParserID, lockedKB.PipelineID)
			effective, resolveErr := service.Resolve(current, sel)
			if resolveErr != nil {
				txCode = common.CodeDataError
				return resolveErr
			}
			isPipeline, _, effectivePipelineID := effective.Effective()
			if isPipeline && effectivePipelineID != nil && strings.TrimSpace(*effectivePipelineID) != "" {
				accessErr := permission.NewDatabaseChecker(tx).CheckDependencies(
					ctx,
					permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: lockedKB.ID},
					[]permission.ResourceRef{{Kind: permission.ResourceKindCanvas, ID: strings.TrimSpace(*effectivePipelineID)}},
					permission.OperationUpdate,
					permission.OperationUse,
				)
				if accessErr != nil {
					txCode, accessErr = permissionresponse.Normalize(accessErr)
					return accessErr
				}
			}
		}

		updates := make(map[string]interface{}, len(simpleUpdates)+6)
		for key, value := range simpleUpdates {
			updates[key] = value
		}
		if permissionValue, ok := updates["permission"].(string); ok {
			if permissionValue != lockedKB.Permission {
				accessErr := permission.NewDatabaseChecker(tx).CheckResource(
					ctx,
					permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID},
					permission.OperationShare,
				)
				if accessErr != nil {
					txCode, accessErr = permissionresponse.Normalize(accessErr)
					return accessErr
				}
			}
			if permissionValue == lockedKB.Permission {
				delete(updates, "permission")
			}
		}

		if nameValue, ok := updates["name"].(string); ok {
			available, nameErr := common.NameAvailable(lockedKB.Name, nameValue, func(candidate string) (bool, error) {
				var existing entity.Knowledgebase
				lookupErr := tx.Where("LOWER(name) = LOWER(?) AND tenant_id = ? AND status = ?", candidate, lockedKB.TenantID, string(entity.StatusValid)).First(&existing).Error
				if lookupErr != nil {
					if dao.IsNotFoundErr(lookupErr) {
						return false, nil
					}
					return false, lookupErr
				}
				return true, nil
			})
			if nameErr != nil {
				txCode = common.CodeServerError
				return fmt.Errorf("database operation failed: %w", nameErr)
			}
			if !available {
				txCode = common.CodeDataError
				return fmt.Errorf("Dataset name '%s' already exists", nameValue)
			}
			if nameValue != lockedKB.Name {
				code, renameErr := renameDatasetFolder(ctx, tx, lockedKB, nameValue)
				if renameErr != nil {
					txCode = code
					if code == common.CodeServerError {
						common.Warn("dataset folder rename failed",
							zap.String("dataset_id", lockedKB.ID), zap.Error(renameErr))
						return fmt.Errorf("database operation failed: %w", renameErr)
					}
					return renameErr
				}
			}
		}

		if pipelineID != nil {
			updates["pipeline_id"] = *pipelineID
		}
		if parserIDProvided {
			updates["parser_id"] = parserID
		}
		if embdIDProvided {
			if embdID != "" && embdID != lockedKB.EmbdID {
				if guardErr := service.CheckDatasetReembedding(ctx, tx, datasetID); guardErr != nil {
					txCode = common.CodeConflict
					return guardErr
				}
				if kb.EmbdID != lockedKB.EmbdID {
					txCode = common.CodeConflict
					return errors.New("the dataset's embedding model changed. Reopen settings and try again")
				}
			}
			effectiveEmbdID := embdID
			tenantEmbdID := ptrStringValue(lockedKB.TenantEmbdID)
			if effectiveEmbdID == "" {
				effectiveEmbdID = lockedKB.EmbdID
			} else {
				tenantEmbdID = ""
			}
			// Resolve the model in the dataset tenant without changing the caller.
			modelCtx := permission.WithIdentity(ctx, permission.UserIDFromContext(ctx), lockedKB.TenantID)
			ok, message := d.verifyEmbeddingAvailability(modelCtx, effectiveEmbdID, lockedKB.TenantID)
			if !ok {
				txCode = common.CodeDataError
				return errors.New(message)
			}
			if effectiveEmbdID != "" && tenantEmbdID == "" {
				if _, isGroup := common.ParseGroupModelRef(effectiveEmbdID); isGroup {
					// Keep the gp- reference so retrieval keeps failing over across
					// the group; resolving it would pin one picked member.
					tenantEmbdID = effectiveEmbdID
				} else {
					target, err := service.NewModelFactory().ResolveInfo(modelCtx, entity.ModelTypeEmbedding, effectiveEmbdID)
					if err == nil {
						tenantEmbdID = target.ID
					}
				}
			}
			// embd_id is authoritative: persist the resolved row id / gp-
			// reference there too, keeping tenant_embd_id in sync.
			authoritativeEmbdID := service.ModelWriteRef(effectiveEmbdID, tenantEmbdID)
			updates["embd_id"] = authoritativeEmbdID
			updates["tenant_embd_id"] = stringPtrIfNotEmpty(tenantEmbdID)
		}

		// Fallback chain: when the request omits a field, fall back to the
		// persisted (locked) binding rather than resetting to latest/nil. This
		// preserves sticky version pins, pinned-DSL parser_config rebuilds, and
		// single-field PATCH semantics.
		canvasCtx := pipelineID
		if canvasCtx == nil {
			canvasCtx = lockedKB.PipelineID
		}
		pipelineChanged := pipelineID != nil && (lockedKB.PipelineID == nil || *pipelineID != *lockedKB.PipelineID)
		requestedVersion := req.PipelineVersionID
		if requestedVersion == nil && !pipelineChanged {
			requestedVersion = lockedKB.PipelineVersionID
		}

		// A save that does not touch parsing must not rewrite parser_config. The
		// settings form submits its whole parser_config on every save, and the
		// form's own round trip re-serialises it (retired params dropped, current
		// defaults filled in), so "parser_config was sent" is not evidence that the
		// user edited it: rebuilding on presence is what turned a language-only
		// edit into a parser_config change in the dataset's history. Rebuild only
		// when the parse selection moves, or when the submitted config is not a
		// verbatim copy of the stored one.
		parseSelectionChanged := parserIDProvided && parserID != lockedKB.ParserID
		// C3 (T26/V5): an explicit, non-empty version that differs from the
		// currently pinned version is a version switch even when the pipeline
		// canvas is unchanged. Such a switch must reset the component params to
		// the new version defaults (below), not only a pipeline_id change.
		versionChanged := false
		if req.PipelineVersionID != nil && strings.TrimSpace(*req.PipelineVersionID) != "" {
			if lockedKB.PipelineVersionID == nil || strings.TrimSpace(*req.PipelineVersionID) != strings.TrimSpace(*lockedKB.PipelineVersionID) {
				versionChanged = true
			}
		}
		parseSelectionChanged = parseSelectionChanged || pipelineChanged || versionChanged
		parserConfigSubmitted := req.ParserConfig != nil && len(req.ParserConfig) > 0 &&
			(parseSelectionChanged || !datasetJSONEqual(req.ParserConfig, lockedKB.ParserConfig))

		if parserConfigSubmitted {
			// Resolve the effective mode/IDs once. sel is the request selection
			// (nil when the whole selection block was omitted); current is the
			// persisted selection. Resolve applies PATCH semantics: an omitted
			// block keeps the current mode so only parser_config changes still
			// load the correct DSL.
			current := service.CurrentSelection(lockedKB.ParserID, lockedKB.PipelineID)
			eff, resolveErr := service.Resolve(current, sel)
			if resolveErr != nil {
				return resolveErr
			}
			isPipeline, effParserID, effPipelineID := eff.Effective()
			// Thread the effective pipeline version (explicit pin when supplied,
			// else the persisted pinned version) so a parser_config-only PATCH
			// rebuilds from the pinned DSL rather than the canvas latest. The
			// binding block below re-resolves the same value (and surfaces any
			// ownership error); a load
			// failure here is best-effort for parser_config rebuild only.
			effVersionID, _ := resolvePipelineVersionID(ctx, tx, effPipelineID, requestedVersion)
			dslJSON, dslErr := service.LoadPipelineDSL(ctx, isPipeline, effParserID, effPipelineID, effVersionID)
			if dslErr != nil {
				common.Warn("failed to load pipeline DSL for building parser_config",
					zap.String("parserID", effParserID), zap.Error(dslErr))
			}
			if dslJSON != nil {
				parserConfig, buildErr := pipelinepkg.BuildParserConfig(dslJSON, map[string]interface{}(req.ParserConfig))
				if buildErr != nil {
					txCode = common.CodeDataError
					return buildErr
				}
				rebuilt := preserveDatasetParserConfigState(parserConfig, lockedKB.ParserConfig, req.ParserConfig)
				// The rebuild lands on the state the dataset already holds when the
				// submission described the same settings in another shape: the form
				// re-serialises the whole parser_config on every save, and its round
				// trip drops retired params and fills in the current defaults. Only a
				// rebuilt state that differs from the stored one is a change, so a
				// save that edits something else cannot rewrite - and version - the
				// parsing settings the user never touched.
				//
				// The comparison is against the current state, not the history: a
				// configuration that also appears in an older version and differs
				// from the head is still a change, and is recorded as one.
				if !datasetJSONEqual(rebuilt, lockedKB.ParserConfig) {
					updates["parser_config"] = rebuilt
				}
			}
		}
		if pagerankRequested {
			changed := requestedPagerank != lockedKB.Pagerank
			// A retry of the same value is not a change, but it still has to
			// refresh the chunks when an earlier attempt left its debt open: the
			// row already holds the value, so nothing else would ever repair it.
			retry := !changed && pagerankIntentPending(ctx, tx, lockedKB.ID)
			if changed || retry {
				if !d.docEngine.SupportsPageRank() {
					txCode = common.CodeDataError
					return errors.New("'pagerank' can only be set when doc_engine is elasticsearch")
				}
				pagerankUpdate = &datasetPagerankUpdate{
					value:     requestedPagerank,
					index:     fmt.Sprintf("ragflow_%s", lockedKB.TenantID),
					datasetID: lockedKB.ID,
				}
				if changed {
					updates["pagerank"] = requestedPagerank
				}
				// The debt is opened in this transaction, so a row that promises a
				// weight the chunks may not carry is never left without a record
				// of it.
				if intentErr := beginPagerankIntent(ctx, tx, lockedKB.ID, lockedKB.TenantID, requestedPagerank); intentErr != nil {
					txCode = common.CodeServerError
					return intentErr
				}
			}
		}
		if parserIDProvided && parserID != lockedKB.ParserID {
			if _, ok := updates["parser_config"]; !ok {
				if resolved, cpErr := service.ResolveComponentParamsDefaults(ctx, parserID, nil, nil); cpErr != nil {
					common.Warn("failed to resolve component params defaults on parser_id switch",
						zap.String("parserID", parserID), zap.Error(cpErr))
				} else if resolved != nil {
					updates["parser_config"] = preserveDatasetParserConfigState(resolved, lockedKB.ParserConfig, req.ParserConfig)
				}
			}
		}
		if lockedKB.PipelineID != nil && parserIDProvided {
			if _, ok := updates["pipeline_id"]; !ok {
				updates["pipeline_id"] = nil
			}
			// The pin belongs to the canvas it was made on: leaving the pipeline
			// drops it with the pipeline. A row that kept the id would name a
			// version of a canvas it no longer binds, and the history would read
			// the switch as "tracking the latest version" instead of naming the
			// version it stopped using.
			if _, ok := updates["pipeline_version_id"]; !ok && lockedKB.PipelineVersionID != nil {
				updates["pipeline_version_id"] = nil
			}
		}

		// pipelineChanged and versionChanged were computed with the parser_config
		// decision above: both are "the parse selection moved" signals.
		// Design C5/G3: an empty pipeline_version_id in Pipeline mode is REJECTED
		// (no longer silently cleared or auto-backfilled to the canvas latest).
		// The Save fails with ErrPipelineVersionEmpty so the UI can show the red
		// Missing badge and the "mission version info" error. BuiltIn mode (no canvas
		// bound) is exempt and may carry an empty version.
		isEffPipeline := canvasCtx != nil && strings.TrimSpace(*canvasCtx) != ""
		if req.PipelineVersionID != nil {
			if strings.TrimSpace(*req.PipelineVersionID) != "" {
				bound, perr := resolvePipelineVersionID(ctx, tx, canvasCtx, req.PipelineVersionID)
				if perr != nil {
					txCode = common.CodeBadRequest
					return perr
				}
				updates["pipeline_version_id"] = bound
			} else if isEffPipeline {
				// Explicit empty version in Pipeline mode: reject (do not clear the
				// pin). Only BuiltIn-mode explicit empties are allowed to clear.
				txCode = common.CodeBadRequest
				return service.ErrPipelineVersionEmpty
			} else {
				// BuiltIn mode explicit empty: clear the pin (no canvas to pin to).
				updates["pipeline_version_id"] = nil
			}
		} else if pipelineChanged && pipelineID != nil && strings.TrimSpace(*pipelineID) != "" {
			// Switching to a Pipeline canvas without an explicit version is a
			// missing-version Save (design C5/G3): reject rather than silently
			// locking the new canvas's latest version.
			txCode = common.CodeBadRequest
			return service.ErrPipelineVersionEmpty
		}
		// C3 / A3: a pipeline (canvas) switch or a version switch resets
		// parser_config to the new DSL defaults — but only when the request
		// carried no parser_config of its own. A submitted config has already
		// been reconciled against the new version's DSL by BuildParserConfig
		// above (unknown operators dropped, missing params defaulted), and the
		// settings form itself resets to the new defaults on a switch before
		// the user edits — so a submitted config is authoritative and must not
		// be discarded.
		if pipelineChanged || versionChanged {
			if _, submitted := updates["parser_config"]; !submitted {
				cfgParserID := lockedKB.ParserID
				if parserIDProvided {
					cfgParserID = parserID
				}
				effVersionID, _ := resolvePipelineVersionID(ctx, tx, canvasCtx, requestedVersion)
				cpDefaults, cpErr := service.ResolveComponentParamsDefaults(ctx, cfgParserID, canvasCtx, effVersionID)
				if cpErr != nil {
					common.Warn("failed to resolve component params defaults on pipeline/version change",
						zap.String("parserID", cfgParserID), zap.Error(cpErr))
				}
				if cpErr == nil {
					updates["parser_config"] = cpDefaults
				}
			}
		}

		effectiveParserConfig := parserConfigJSONMap(updates["parser_config"])
		if effectiveParserConfig == nil && embdIDProvided {
			effectiveParserConfig = cloneJSONMap(lockedKB.ParserConfig)
		}
		if effectiveParserConfig != nil {
			llmID := ""
			var membership entity.UserTenant
			if tenantErr := tx.Where("user_id = ? AND tenant_id = ? AND status = ?", userID, lockedKB.TenantID, entity.TenantMembershipStatusJoined).Take(&membership).Error; tenantErr == nil {
				llmID = membership.LLMID
			}
			effectiveParserConfig = service.ApplyComponentScopedParserConfig(
				effectiveParserConfig,
				llmID,
			)
			// Scoping the config rewrites the submitted shape a second time: it
			// replaces every Extractor's metadata with the dataset-level one and
			// drops the legacy flat keys. A state that differed from the stored one
			// before this step can therefore land back on it here, and a state
			// copied from the stored config (the embedding-only path above) starts
			// out equal. Compare once more and leave the column alone when the
			// result is the state it already holds: an unchanged configuration must
			// not be rewritten, because the write is also the only thing a version
			// could record for a save the user made elsewhere on the form.
			if datasetJSONEqual(effectiveParserConfig, lockedKB.ParserConfig) {
				delete(updates, "parser_config")
			} else {
				updates["parser_config"] = effectiveParserConfig
			}
		}

		// The settings form submits the whole parser_config, so this path can
		// redeclare a field too: a declaration that disagrees with the type the
		// dataset already recorded for it is refused here as well, not only on
		// the metadata config endpoint.
		if declaredConfig := parserConfigJSONMap(updates["parser_config"]); declaredConfig != nil {
			if err = validateDeclaredMetadataTypeChanges(
				ctx, tx, lockedKB.ID, common.DeclaredMetadataTypes(map[string]interface{}(declaredConfig)),
			); err != nil {
				txCode = common.CodeDataError
				return err
			}
			if err = validateBuiltInMetadataTypes(map[string]interface{}(declaredConfig)); err != nil {
				txCode = common.CodeDataError
				return err
			}
		}

		connectorsChanged := connectorsProvided
		if connectorsProvided && !server.EnableDataSourceSync() {
			existingLinks, err := d.connectorDAO.ListByDatasetIDTx(ctx, tx, lockedKB.ID)
			if err != nil {
				txCode = common.CodeServerError
				return fmt.Errorf("database operation failed: %w", err)
			}
			if !datasetConnectorLinksUnchanged(existingLinks, connectorLinks) {
				txCode = common.CodeForbidden
				return service.ErrDataSourceSyncDisabled
			}
			connectorsChanged = false
		}

		if len(updates) > 0 {
			if err = tx.Model(&entity.Knowledgebase{}).Where("id = ?", lockedKB.ID).Updates(updates).Error; err != nil {
				if dao.IsDuplicateKeyErr(err) {
					if nameValue, ok := updates["name"].(string); ok {
						txCode = common.CodeDataError
						return fmt.Errorf("Dataset name '%s' already exists", nameValue)
					}
					txCode = common.CodeDataError
					return errors.New("dataset name already exists")
				}
				txCode = common.CodeServerError
				return fmt.Errorf("dataset update error. (database error): %w", err)
			}
			// This path writes parser_config inside its own transaction rather
			// than through the knowledgebase DAO, so the ontology-model
			// references the config implies are refreshed here too. Leaving
			// them to the DAO would skip every edit made through this path, and
			// the model library would keep counting datasets that no longer
			// compile against the model.
			if config, writesConfig := updates["parser_config"]; writesConfig {
				if err = dao.ReplaceDatasetModelRefs(ctx, tx, lockedKB.ID, lockedKB.TenantID, config); err != nil {
					txCode = common.CodeServerError
					return fmt.Errorf("failed to index dataset compilation models: %w", err)
				}
			}
		}

		// A relink overwrites the bindings the version writer has to record as
		// the state this change replaced, so read them first. Only a request that
		// touches the bindings needs it; any other change leaves the table alone,
		// and the writer reads it there.
		var previousBindings []entity.JSONMap
		if connectorsChanged {
			previousBindings, err = d.datasetConfigBindingsEE(ctx, tx, lockedKB)
			if err != nil {
				txCode = common.CodeServerError
				return errors.New("database operation failed")
			}
			scheduledTaskIDs, err = d.connectorDAO.LinkDatasetConnectorsTx(ctx, tx, lockedKB.ID, lockedKB.TenantID, connectorLinks)
			if err != nil {
				if dao.IsConnectorNotAccessibleErr(err) {
					txCode = common.CodeDataError
					return err
				}
				txCode = common.CodeServerError
				return fmt.Errorf("database operation failed: %w", err)
			}
		}

		updatedKB = &entity.Knowledgebase{}
		if err = tx.Where("id = ? AND status = ?", lockedKB.ID, string(entity.StatusValid)).First(updatedKB).Error; err != nil {
			txCode = common.CodeDataError
			return fmt.Errorf("dataset updated failed: %w", err)
		}

		// Version the change: the row the transaction locked is the state it
		// started from (version 0 is seeded from it when the dataset has no
		// history yet) and updatedKB is the state it produced. A failure fails the
		// whole update, because a committed configuration change without a version
		// would be invisible to the history.
		if len(updates) > 0 || connectorsChanged {
			// The version computes its own diff from the two states this
			// transaction holds, and stores it, so the history reads it back
			// instead of diffing again.
			if _, versionErr := d.recordDatasetConfigVersionTxEE(ctx, tx, lockedKB, updatedKB, previousBindings, entity.DatasetVersionKindDatasetConfig, userID, 0, entity.JSONMap(req.ParserConfigDefaults)); versionErr != nil {
				txCode = common.CodeServerError
				return versionErr
			}
		}

		linkedConnectors, err = d.connectorDAO.ListByDatasetIDTx(ctx, tx, lockedKB.ID)
		if err != nil {
			txCode = common.CodeServerError
			return fmt.Errorf("database operation failed: %w", err)
		}

		return nil
	})
	if err != nil {
		if txCode == common.CodeSuccess {
			txCode = common.CodeServerError
		}
		return nil, txCode, err
	}
	publishDatasetSyncerTasks(scheduledTaskIDs)

	if pagerankUpdate != nil {
		if err = d.updateDatasetPagerankChunks(ctx, *pagerankUpdate); err != nil {
			// The debt written in the transaction stays open: the next request for
			// this dataset, or the startup sweep, refreshes the chunks from the row.
			return nil, common.CodeServerError, err
		}
		recordPagerankIntent(ctx, pagerankUpdate.datasetID)
	} else if datasetEngineIntentsEnabled && pagerankIntentPending(ctx, dao.DB, datasetID) {
		// A change of another field on this dataset: repair the debt an earlier
		// change left, without waiting for a restart.
		if _, sweepErr := sweepDatasetEngineIntents(ctx, d, datasetID, time.Now().UnixMilli(), 10); sweepErr != nil {
			common.Warn("dataset update: failed to repair a pending engine debt",
				zap.String("dataset_id", datasetID), zap.Error(sweepErr))
		}
	}

	data := datasetToMap(ctx, updatedKB)
	data["connectors"] = datasetConnectorsOrEmpty(linkedConnectors)
	return data, common.CodeSuccess, nil
}

// renameDatasetFolder updates an existing dataset folder in the caller's
// transaction. Datasets without a folder do not create one during a rename.
func renameDatasetFolder(ctx context.Context, tx *gorm.DB, kb *entity.Knowledgebase, newName string) (common.ErrorCode, error) {
	fileDAO := dao.NewFileDAO()
	root, err := fileDAO.FindRootFolder(ctx, tx, kb.TenantID)
	if dao.IsNotFoundErr(err) {
		return common.CodeSuccess, nil
	}
	if err != nil {
		return common.CodeServerError, err
	}
	if root.Type != "folder" {
		return common.CodeSuccess, nil
	}

	var kbRoot entity.File
	err = tx.WithContext(ctx).
		Where("tenant_id = ? AND parent_id = ? AND dataset_id = ?",
			kb.TenantID, root.ID, "").
		Take(&kbRoot).Error
	if dao.IsNotFoundErr(err) {
		return common.CodeSuccess, nil
	}
	if err != nil {
		return common.CodeServerError, err
	}
	if kbRoot.Type != "folder" {
		return common.CodeDataError, errors.New("Knowledgebase root is not a folder")
	}

	entries := func() *gorm.DB {
		return tx.WithContext(ctx).Model(&entity.File{}).
			Where("tenant_id = ? AND parent_id = ?", kb.TenantID, kbRoot.ID)
	}
	var original entity.File
	// Generated folders retain their dataset identity across renames.
	err = entries().Where("dataset_id = ?", kb.ID).
		Take(&original).Error
	if err != nil && !dao.IsNotFoundErr(err) {
		return common.CodeServerError, err
	}
	if original.ID != "" && original.Type != "folder" {
		return common.CodeDataError, errors.New("Dataset path is not a folder")
	}

	exists, err := fileDAO.NameExists(ctx, tx, newName, kbRoot.ID, kb.TenantID, original.ID)
	if err != nil {
		return common.CodeServerError, err
	}
	if exists {
		return common.CodeDataError, fmt.Errorf("Dataset folder name '%s' already exists", newName)
	}
	if original.ID == "" {
		return common.CodeSuccess, nil
	}
	if err = entries().Where("id = ? AND type = ?", original.ID, "folder").Update("name", newName).Error; err != nil {
		return common.CodeServerError, err
	}
	return common.CodeSuccess, nil
}

func (d *DatasetService) updateDatasetPagerankChunks(ctx context.Context, update datasetPagerankUpdate) error {
	newCtx, cancel := context.WithTimeout(ctx, datasetPagerankUpdateTimeout)
	defer cancel()
	var err error
	if update.value > 0 {
		err = d.docEngine.UpdateChunks(newCtx, map[string]interface{}{"kb_id": update.datasetID}, map[string]interface{}{common.PAGERANK_FLD: update.value}, update.index, update.datasetID)
	} else {
		err = d.docEngine.UpdateChunks(newCtx, map[string]interface{}{"exists": common.PAGERANK_FLD}, map[string]interface{}{"remove": common.PAGERANK_FLD}, update.index, update.datasetID)
	}
	if errors.Is(err, types.ErrIndexNotFound) {
		// Tolerate a missing index on dataset-level pagerank updates (e.g., before
		// any document has been indexed for this dataset).
		return nil
	}
	return err
}

func publishDatasetSyncerTasks(taskIDs []string) {
	service.PublishSyncerTasks(taskIDs)
}

func (d *DatasetService) lockAccessibleDatasetForUpdate(ctx context.Context, tx *gorm.DB, datasetID string) (*entity.Knowledgebase, common.ErrorCode, error) {
	var kb entity.Knowledgebase
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND status = ?", datasetID, string(entity.StatusValid)).
		First(&kb).Error
	if err != nil {
		if dao.IsNotFoundErr(err) {
			code, permissionErr := permissionresponse.NormalizeHidden(permission.ErrResourceNotFound)
			return nil, code, permissionErr
		}
		return nil, common.CodeServerError, fmt.Errorf("database operation failed: %w", err)
	}

	err = permission.NewDatabaseChecker(tx).CheckResource(
		ctx,
		permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID},
		permission.OperationShare,
	)
	if err != nil {
		code, permissionErr := permissionresponse.NormalizeHidden(err)
		return nil, code, permissionErr
	}

	return &kb, common.CodeSuccess, nil
}

func normalizeConnectorAutoParse(v string) string {
	if strings.TrimSpace(v) == "0" {
		return "0"
	}
	return "1"
}

// datasetConnectorLinksUnchanged reports whether requested links represent the
// exact same connector set and auto_parse settings as the currently bound rows.
func datasetConnectorLinksUnchanged(existing []*dao.ConnectorDatasetListItem, requested []dao.DatasetConnectorLink) bool {
	existingByID := make(map[string]string, len(existing))
	for _, item := range existing {
		if item == nil {
			continue
		}
		existingByID[item.ID] = normalizeConnectorAutoParse(item.AutoParse)
	}
	requestedByID := make(map[string]string, len(requested))
	for _, item := range requested {
		requestedByID[item.ID] = normalizeConnectorAutoParse(item.AutoParse)
	}
	if len(existingByID) != len(requestedByID) {
		return false
	}
	for id, autoParse := range existingByID {
		if reqAutoParse, ok := requestedByID[id]; !ok || reqAutoParse != autoParse {
			return false
		}
	}
	return true
}

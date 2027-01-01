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

package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

const (
	// metadataCheckInterval is how long a queued check waits at most. The queue
	// holds one row per dataset, so requests that arrive in between share a scan.
	metadataCheckInterval = time.Minute
	metadataCheckBatch    = 100
	// metadataKeyMaxLength is the size of dataset_metadata_field.metadata_key.
	metadataKeyMaxLength = 128
)

// EffectiveMetadataContract returns the contract one dataset holds a field to:
// its declaration, or else what the registry recorded for the key.
func EffectiveMetadataContract(declared map[string]common.MetadataFieldContract, row *entity.DatasetMetadataField, key string) (common.MetadataFieldContract, bool) {
	if contract, ok := declared[key]; ok {
		return contract, true
	}
	if row == nil || row.Type == "" {
		return common.MetadataFieldContract{}, false
	}
	return common.MetadataFieldContract{Type: row.Type, TimePrecision: row.TimePrecision}, true
}

// markMetContracts fills in the precision and the check results of the merged
// fields. A field meets its contract only when that is proven in every dataset
// that may hold it: a dataset without a row holds no value of the key, unless its
// stored values still wait to be checked.
func markMetContracts(kbIDs []string, pending map[string]bool, declared map[string]map[string]common.MetadataFieldContract, rows []entity.DatasetMetadataField, fields map[string]MetadataFieldType) {
	rowOf := make(map[[2]string]*entity.DatasetMetadataField, len(rows))
	for i := range rows {
		rowOf[[2]string{rows[i].KBID, rows[i].Key}] = &rows[i]
	}
	for key, field := range fields {
		var merged *common.MetadataFieldContract
		same, met, held := true, true, false
		for _, kbID := range kbIDs {
			row := rowOf[[2]string{kbID, key}]
			contract, known := EffectiveMetadataContract(declared[kbID], row, key)
			if row == nil && pending[kbID] {
				met = false
			}
			if !known {
				continue
			}
			if merged == nil {
				merged = &contract
			} else if merged.Type != contract.Type || merged.TimePrecision != contract.TimePrecision {
				same = false
			}
			if row != nil {
				held = true
				met = met && row.VerifiedContract == contract.Fingerprint()
			}
		}
		if merged == nil || !same {
			continue
		}
		field.TimePrecision = merged.TimePrecision
		field.ContractMet = held && met
		field.RangeFilterable = field.ContractMet && merged.SupportsRange()
		fields[key] = field
	}
}

// StartMetadataContractChecks runs the queued checks now and then once per
// interval, until the returned function is called. That function waits for a
// running check to stop, so the caller can close the stores after it.
func StartMetadataContractChecks(ctx context.Context) func() {
	ctx, cancel := context.WithCancel(ctx)
	svc := NewMetadataService()
	var wg sync.WaitGroup
	wg.Go(func() {
		ticker := time.NewTicker(metadataCheckInterval)
		defer ticker.Stop()
		for {
			svc.RunQueuedMetadataChecks(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	return func() {
		cancel()
		wg.Wait()
	}
}

// RunQueuedMetadataChecks checks every dataset in the queue once. A dataset whose
// values cannot be read stays queued for the next run and does not hold up the
// others.
func (s *MetadataService) RunQueuedMetadataChecks(ctx context.Context) {
	if s == nil || s.metadataFieldDAO == nil || !s.Available() {
		return
	}
	after := ""
	for ctx.Err() == nil {
		checks, err := s.metadataFieldDAO.ListChecks(ctx, dao.DB, after, metadataCheckBatch)
		if err != nil {
			if ctx.Err() == nil {
				common.Warn("metadata contract: read the queued checks failed", zap.Error(err))
			}
			return
		}
		for _, check := range checks {
			if err := s.checkDatasetMetadata(ctx, check); err != nil && ctx.Err() == nil {
				common.Warn("metadata contract: check failed, it stays queued",
					zap.String("datasetID", check.KBID), zap.Error(err))
			}
			after = check.KBID
		}
		if len(checks) < metadataCheckBatch {
			return
		}
	}
}

// checkDatasetMetadata reads every stored metadata value of one dataset. It
// records the fields that have no row yet, and marks each field whose values all
// meet its contract. It never rewrites a stored value: that would be a bulk edit
// of user data outside the document history.
func (s *MetadataService) checkDatasetMetadata(ctx context.Context, check entity.DatasetMetadataCheck) error {
	kbs, err := s.kbDAO.GetByIDs(ctx, dao.DB, []string{check.KBID})
	if err != nil {
		return fmt.Errorf("read the dataset: %w", err)
	}
	if len(kbs) == 0 || kbs[0] == nil {
		_, err := s.metadataFieldDAO.FinishCheck(ctx, dao.DB, check, nil, nil)
		return err
	}
	kb := kbs[0]
	rows, err := s.metadataFieldDAO.ListByKBs(ctx, dao.DB, []string{kb.ID}, nil)
	if err != nil {
		return fmt.Errorf("read the recorded fields: %w", err)
	}

	scan := newMetadataContractScan(common.DeclaredMetadataContracts(kb.ParserConfig), rows)
	exists, err := s.docEngine.MetadataStoreExists(ctx, kb.TenantID)
	if err != nil {
		return fmt.Errorf("check the metadata store: %w", err)
	}
	if exists {
		if err := s.scanDatasetMetadata(ctx, kb, scan); err != nil {
			return err
		}
	}

	missing, changed, skipped := scan.result(kb.ID, kb.TenantID)
	finished, err := s.metadataFieldDAO.FinishCheck(ctx, dao.DB, check, missing, changed)
	if err != nil {
		return fmt.Errorf("record the result: %w", err)
	}
	if finished {
		common.Info("metadata contract: dataset checked",
			zap.String("datasetID", kb.ID),
			zap.Int("fieldsRecorded", len(missing)),
			zap.Int("fieldsNotMeetingContract", scan.violating()),
			zap.Int("keysTooLongToRecord", skipped))
	}
	return nil
}

// scanDatasetMetadata adds the stored metadata of every document of the dataset
// to the scan. It asks for the documents by id and not by offset: a document that
// is deleted while an offset is paged moves the later rows, and a row that is
// skipped would let a bad value count as checked. A document added after the ids
// are read is compared with the contract by its own write.
func (s *MetadataService) scanDatasetMetadata(ctx context.Context, kb *entity.Knowledgebase, scan *metadataContractScan) error {
	documents, err := dao.NewDocumentDAO().GetAllDocIDsByKBIDs(ctx, dao.DB, []string{kb.ID})
	if err != nil {
		return fmt.Errorf("read the documents: %w", err)
	}
	ids := make([]string, len(documents))
	for i, document := range documents {
		ids[i] = document["id"]
	}
	for batch := range slices.Chunk(ids, metadataScanPageSize) {
		if err := ctx.Err(); err != nil {
			return err
		}
		result, err := s.docEngine.SearchMetadata(ctx, &types.SearchMetadataRequest{
			TenantID: kb.TenantID,
			Limit:    len(batch),
			Filter:   map[string]interface{}{"kb_id": kb.ID, "id": batch},
		})
		if err != nil {
			return fmt.Errorf("read the stored metadata: %w", err)
		}
		if result == nil {
			continue
		}
		if result.Incomplete {
			return errors.New("the document engine returned an incomplete result")
		}
		for _, record := range result.MetadataRecords {
			for _, document := range metadataDocumentsOf(record) {
				scan.add(document)
			}
		}
	}
	return nil
}

// metadataDocumentsOf returns the metadata of each document a record carries.
// Infinity can answer several documents in one length-prefixed value. They are
// kept apart here: ExtractMetaFields merges them, and a merged scalar field would
// look like a list.
func metadataDocumentsOf(record map[string]interface{}) []map[string]interface{} {
	if raw, ok := record["meta_fields"].([]byte); ok {
		if documents := ParseAllLengthPrefixedJSON(raw); len(documents) > 0 {
			return documents
		}
	}
	fields, err := ExtractMetaFields(record)
	if err != nil {
		return nil
	}
	return []map[string]interface{}{fields}
}

// metadataContractScan compares stored values with the field contracts.
type metadataContractScan struct {
	declared map[string]common.MetadataFieldContract
	rows     map[string]*entity.DatasetMetadataField
	// violated holds the fields with a known contract that some value breaks.
	violated map[string]bool
	// unrecorded holds the stored keys without a row. Their type is known only
	// after the last value.
	unrecorded map[string]*unrecordedMetadataField
}

type unrecordedMetadataField struct {
	tally metadataTypeTally
	// irregular reports a value that has no type or that its own type cannot
	// store, such as an object or a list of objects.
	irregular bool
}

func newMetadataContractScan(declared map[string]common.MetadataFieldContract, rows []entity.DatasetMetadataField) *metadataContractScan {
	scan := &metadataContractScan{
		declared:   declared,
		rows:       make(map[string]*entity.DatasetMetadataField, len(rows)),
		violated:   map[string]bool{},
		unrecorded: map[string]*unrecordedMetadataField{},
	}
	for i := range rows {
		scan.rows[rows[i].Key] = &rows[i]
	}
	return scan
}

func (s *metadataContractScan) add(document map[string]interface{}) {
	for key, value := range document {
		key = strings.TrimSpace(key)
		if key == "" || common.IsBlankMetadataValue(value) {
			continue
		}
		row := s.rows[key]
		if row == nil && s.unrecorded[key] == nil {
			s.unrecorded[key] = &unrecordedMetadataField{}
		}
		if contract, ok := EffectiveMetadataContract(s.declared, row, key); ok {
			if !contract.Holds(value) {
				s.violated[key] = true
			}
			continue
		}
		field := s.unrecorded[key]
		field.tally.add(value)
		observed := common.MetadataFieldContract{Type: common.InferMetadataValueType(value)}
		if observed.Type == "" || !observed.Holds(value) {
			field.irregular = true
		}
	}
}

// result returns the rows to add, the rows whose precision or check result
// changed, and how many keys are too long to have a row.
func (s *metadataContractScan) result(kbID, tenantID string) (missing []*entity.DatasetMetadataField, changed []entity.DatasetMetadataField, skipped int) {
	for key, row := range s.rows {
		contract, ok := EffectiveMetadataContract(s.declared, row, key)
		if !ok {
			continue
		}
		next := *row
		if row.Type == common.MetadataTypeTime {
			next.TimePrecision = contract.TimePrecision
		}
		next.VerifiedContract = s.verified(key, contract)
		if next != *row {
			changed = append(changed, next)
		}
	}
	for key, field := range s.unrecorded {
		contract, declared := s.declared[key]
		if !declared {
			contract = common.MetadataFieldContract{Type: field.tally.fieldType()}
			mixed := len(field.tally.scalars) > 1 || (field.tally.list && len(field.tally.scalars) > 0)
			if field.irregular || mixed {
				s.violated[key] = true
			}
		}
		if contract.Type == "" {
			continue
		}
		if utf8.RuneCountInString(key) > metadataKeyMaxLength {
			skipped++
			continue
		}
		missing = append(missing, &entity.DatasetMetadataField{
			KBID:             kbID,
			TenantID:         tenantID,
			Key:              key,
			Type:             contract.Type,
			TimePrecision:    contract.TimePrecision,
			VerifiedContract: s.verified(key, contract),
		})
	}
	return missing, changed, skipped
}

func (s *metadataContractScan) verified(key string, contract common.MetadataFieldContract) string {
	if s.violated[key] {
		return ""
	}
	return contract.Fingerprint()
}

func (s *metadataContractScan) violating() int { return len(s.violated) }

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

package admin

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	servicepkg "ragflow/internal/service"
	"ragflow/internal/storage"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UserResourceUsage struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
	Bytes int64  `json:"bytes"`
}

type UserResourceTotals struct {
	Count         int64               `json:"count"`
	Bytes         int64               `json:"bytes"`
	ResourceCount int                 `json:"resource_count"`
	Resources     []UserResourceUsage `json:"resources"`
}

func (t *UserResourceTotals) add(name string, count, bytes int64) {
	t.ResourceCount++
	t.Count += count
	t.Bytes += bytes
	t.Resources = append(t.Resources, UserResourceUsage{Name: name, Count: count, Bytes: bytes})
}

type UserDeletionScan struct {
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	Email            string             `json:"email"`
	LastLoginTime    *time.Time         `json:"last_login_time"`
	SQL              UserResourceTotals `json:"sql"`
	S3               UserResourceTotals `json:"s3"`
	ES               UserResourceTotals `json:"es"`
	RetainedSQLBytes int64              `json:"retained_sql_bytes"`
	Engine           string             `json:"engine"`
}

func (s *Service) ScanUserDeletion(ctx context.Context, identifier string) (*UserDeletionScan, error) {
	user, err := s.getUserForMutation(ctx, identifier)
	if err != nil {
		return nil, err
	}
	if user.IsSuperuser != nil && *user.IsSuperuser {
		return nil, fmt.Errorf("admin accounts cannot be deleted")
	}
	sizes, err := userDeletionTableSizes(dao.DB.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	return (userDeletionService{}).scan(ctx, dao.DB, user, sizes)
}

// SQL sizes use the database's table-level estimates. The matching row counts
// are exact and are evaluated with the same predicates as confirmed deletion.
func userDeletionTableSizes(db *gorm.DB) (map[string]int64, error) {
	var rows []struct {
		Name  string
		Bytes int64
	}
	switch db.Dialector.Name() {
	case "mysql":
		if err := db.Raw("SELECT table_name AS name, COALESCE(ROUND((data_length + index_length) / NULLIF(table_rows, 0)), 0) AS bytes FROM information_schema.tables WHERE table_schema = DATABASE()").Scan(&rows).Error; err != nil {
			return nil, err
		}
	case "postgres":
		if err := db.Raw("SELECT relname AS name, CASE WHEN n_live_tup > 0 THEN pg_total_relation_size(relid) / n_live_tup ELSE 0 END AS bytes FROM pg_stat_user_tables WHERE schemaname = current_schema()").Scan(&rows).Error; err != nil {
			return nil, err
		}
	}
	result := make(map[string]int64, len(rows))
	for _, row := range rows {
		result[row.Name] = row.Bytes
	}
	return result, nil
}

// SQLite lacks a table-level size estimate. Sum the stored column lengths
// for the matching rows; this is an approximation of their disk footprint.
func (p *userDeletionPlan) scanRows(db *gorm.DB, row *userDeletionRows, sizes map[string]int64) (int64, int64, error) {
	average, known := sizes[row.table]
	if db.Dialector.Name() != "sqlite" || known {
		var count int64
		err := p.query(db, row).Count(&count).Error
		return count, count * average, err
	}
	columns, err := db.Migrator().ColumnTypes(row.table)
	if err != nil {
		return 0, 0, err
	}
	stmt := &gorm.Statement{DB: db}
	lengths := make([]string, 0, len(columns))
	for _, column := range columns {
		lengths = append(lengths, "COALESCE(LENGTH(CAST("+stmt.Quote(column.Name())+" AS BLOB)),0)")
	}
	var result struct {
		Count int64
		Bytes int64
	}
	err = p.query(db, row).Select("COUNT(*) AS count, COALESCE(SUM(" + strings.Join(lengths, " + ") + "),0) AS bytes").Scan(&result).Error
	return result.Count, result.Bytes, err
}

func (s userDeletionService) scan(ctx context.Context, db *gorm.DB, user *entity.User, sizes map[string]int64) (*UserDeletionScan, error) {
	db = db.WithContext(ctx)
	if s.tables == nil {
		var err error
		s.tables, err = userDeletionTables(db)
		if err != nil {
			return nil, err
		}
	}
	report := &UserDeletionScan{ID: user.ID, Name: user.Nickname, Email: user.Email, LastLoginTime: user.LastLoginTime}
	data, err := loadUserDeletionData(ctx, db, user.ID, s.tables)
	if err != nil {
		return nil, err
	}
	plan, err := data.databasePlan(ctx, db, user.ID, s.tables, false)
	if err != nil {
		return nil, err
	}
	for _, row := range plan.rows {
		count, bytes, err := plan.scanRows(db.WithContext(ctx), row, sizes)
		if err != nil {
			return nil, fmt.Errorf("count %s: %w", row.table, err)
		}
		if count > 0 {
			report.SQL.add(row.table, count, bytes)
			if identityTable(row.table) {
				report.RetainedSQLBytes += bytes
			}
		}
	}
	store := s.storage
	if store == nil {
		store = storage.GetStorageFactory().GetStorage()
	}
	if err := data.scanStorage(ctx, store, &report.S3); err != nil {
		return nil, err
	}
	docEngine := s.engine
	if docEngine == nil {
		docEngine = engine.Get()
	}
	if docEngine == nil {
		return nil, fmt.Errorf("document engine is unavailable")
	}
	report.Engine = docEngine.GetType()
	if err := data.scanIndices(ctx, docEngine, &report.ES); err != nil {
		return nil, err
	}
	return report, nil
}

type userStorageObjects struct {
	all  bool
	keys map[string]bool
}

func (data *userDeletionData) storageObjects() map[string]*userStorageObjects {
	buckets := map[string]*userStorageObjects{}
	full := func(bucket string) {
		if bucket != "" {
			buckets[bucket] = &userStorageObjects{all: true}
		}
	}
	object := func(bucket, key string) {
		if bucket == "" || key == "" {
			return
		}
		if buckets[bucket] == nil {
			buckets[bucket] = &userStorageObjects{keys: map[string]bool{}}
		}
		if !buckets[bucket].all {
			buckets[bucket].keys[key] = true
		}
	}
	for _, dataset := range data.datasets {
		full(dataset.ID)
	}
	if data.userID != "" {
		full(data.userID + "-downloads")
	}
	for _, file := range data.files {
		if file.SourceType == string(entity.FileSourceKnowledgebase) {
			continue
		}
		if file.Type == "folder" && file.TenantID == data.ownedTenantID {
			full(file.ID)
		}
	}
	for _, document := range data.documents {
		if document.Location != nil {
			object(document.KbID, *document.Location)
		}
	}
	for _, file := range data.files {
		if file.SourceType != string(entity.FileSourceKnowledgebase) && file.Type != "folder" && file.Location != nil {
			object(file.ParentID, *file.Location)
		}
	}
	return buckets
}

func (data *userDeletionData) scanStorage(ctx context.Context, store storage.Storage, totals *UserResourceTotals) error {
	buckets := data.storageObjects()
	if len(buckets) == 0 {
		return nil
	}
	walker, ok := store.(interface {
		WalkObjects(context.Context, string, func(string, int64)) error
	})
	if !ok {
		return fmt.Errorf("storage does not support resource scanning")
	}
	shared, _ := store.(interface{ UsesSharedBucket() bool })
	logical := shared != nil && shared.UsesSharedBucket()
	for bucket, objects := range buckets {
		exists, err := store.BucketExistsWithError(ctx, bucket)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		var count, bytes int64
		if err := walker.WalkObjects(ctx, bucket, func(key string, size int64) {
			if objects.all || objects.keys[key] {
				count++
				bytes += size
			}
		}); err != nil {
			return fmt.Errorf("scan bucket %s: %w", bucket, err)
		}
		if count > 0 || (objects.all && !logical) {
			totals.add(bucket, count, bytes)
		}
	}
	return nil
}

func (data *userDeletionData) ownedIndices() []string {
	var names []string
	if data.ownedTenantID != "" {
		names = append(names, servicepkg.IndexName(data.ownedTenantID), servicepkg.MemoryIndexName(data.ownedTenantID), servicepkg.BuildMetadataIndexName(data.ownedTenantID))
		names = append(names, editionUserIndices(data.ownedTenantID)...)
	}
	for _, space := range data.skillSpaces {
		names = append(names, servicepkg.SkillIndexName(space.TenantID, space.ID))
	}
	return common.Deduplicate(names)
}

type deletionIndexScope struct{ name, datasetField, documentField string }

func (data *userDeletionData) scanIndices(ctx context.Context, docEngine engine.DocEngine, totals *UserResourceTotals) error {
	stats, ok := docEngine.(interface {
		GetIndexStatsBytes(context.Context, []string) ([]map[string]interface{}, error)
	})
	if docEngine.GetType() != string(engine.EngineElasticsearch) {
		return nil
	}
	if !ok {
		return fmt.Errorf("Elasticsearch resource statistics are unavailable")
	}
	read := func(name string) (int64, int64, bool, error) {
		rows, err := stats.GetIndexStatsBytes(ctx, []string{name})
		if err != nil {
			return 0, 0, false, err
		}
		for _, row := range rows {
			if row["index"] != name {
				continue
			}
			count, err := strconv.ParseInt(fmt.Sprint(row["docs.count"]), 10, 64)
			if err != nil {
				return 0, 0, false, fmt.Errorf("invalid document count for index %s: %w", name, err)
			}
			bytes, err := strconv.ParseInt(fmt.Sprint(row["store.size"]), 10, 64)
			if err != nil {
				return 0, 0, false, fmt.Errorf("invalid store size for index %s: %w", name, err)
			}
			return count, bytes, true, nil
		}
		return 0, 0, false, nil
	}
	for _, name := range data.ownedIndices() {
		count, bytes, exists, err := read(name)
		if err != nil {
			return err
		}
		if exists {
			totals.add(name, count, bytes)
		}
	}
	// Joined workspaces are shared. Count only the selected datasets/documents.
	type indexScope struct{ datasets, documents []string }
	scopes := map[string]*indexScope{}
	get := func(tenant string) *indexScope {
		if scopes[tenant] == nil {
			scopes[tenant] = &indexScope{}
		}
		return scopes[tenant]
	}
	for _, dataset := range data.datasets {
		if dataset.TenantID != data.ownedTenantID {
			scope := get(dataset.TenantID)
			scope.datasets = append(scope.datasets, dataset.ID)
		}
	}
	for _, document := range data.documents {
		if tenant := data.docTenants[document.KbID]; tenant != "" && tenant != data.ownedTenantID {
			scope := get(tenant)
			scope.documents = append(scope.documents, document.ID)
		}
	}
	if len(scopes) == 0 {
		return nil
	}
	counter, ok := docEngine.(interface {
		CountIndexDocuments(context.Context, string, string, []string) (int64, error)
	})
	if !ok {
		return fmt.Errorf("Elasticsearch scoped document counts are unavailable")
	}
	for tenant, scope := range scopes {
		indices := []deletionIndexScope{{servicepkg.IndexName(tenant), "kb_id", "doc_id"}, {servicepkg.BuildMetadataIndexName(tenant), "kb_id", "id"}}
		indices = append(indices, editionScopedUserIndices(tenant)...)
		for _, index := range indices {
			total, bytes, exists, err := read(index.name)
			if err != nil {
				return err
			}
			if !exists {
				continue
			}
			var count int64
			for field, ids := range map[string][]string{index.datasetField: scope.datasets, index.documentField: scope.documents} {
				for start := 0; start < len(ids); start += 1000 {
					matches, err := counter.CountIndexDocuments(ctx, index.name, field, ids[start:min(start+1000, len(ids))])
					if err != nil {
						return err
					}
					count += matches
				}
			}
			var estimate int64
			if total > 0 {
				estimate = int64(float64(bytes) * float64(count) / float64(total))
			}
			totals.add(index.name, count, estimate)
		}
	}
	return nil
}

// Confirmed deletion leaves all metadata references intact if an external
// deletion fails, so retrying can finish the same cleanup.
func (s userDeletionService) confirm(ctx context.Context, db *gorm.DB, userID string, keepAccount bool, cutoff *time.Time, after func(*gorm.DB) error) (*DeleteUserResult, error) {
	if s.tables == nil {
		var err error
		s.tables, err = userDeletionTables(db.WithContext(ctx))
		if err != nil {
			return nil, err
		}
	}
	var result *DeleteUserResult
	var data *userDeletionData
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user entity.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", userID).Take(&user).Error; err != nil {
			return err
		}
		if user.IsSuperuser != nil && *user.IsSuperuser {
			return fmt.Errorf("user '%s' is admin account and cannot be deleted", user.Email)
		}
		if cutoff == nil && !keepAccount && user.IsActive == "1" {
			return fmt.Errorf("user '%s' is active and can't be deleted. Please deactivate the user first", user.Email)
		}
		if cutoff != nil && !inactiveBefore(&user, *cutoff) {
			return fmt.Errorf("user %s is no longer inactive", user.Email)
		}
		var err error
		data, err = loadUserDeletionData(ctx, tx, user.ID, s.tables)
		if err != nil {
			return err
		}
		plan, err := data.databasePlan(ctx, tx, user.ID, s.tables, true)
		if err != nil {
			return err
		}
		for _, row := range plan.rows {
			var count int64
			if err := plan.query(tx, row).Count(&count).Error; err != nil {
				return fmt.Errorf("validate %s cleanup: %w", row.table, err)
			}
		}
		if err := validateEditionDeletion(tx, data.ownedTenantID); err != nil {
			return err
		}
		docEngine, store := s.engine, s.storage
		if docEngine == nil {
			docEngine = engine.Get()
		}
		if store == nil {
			store = storage.GetStorageFactory().GetStorage()
		}
		if err := data.deleteExternalData(ctx, docEngine, store); err != nil {
			return err
		}
		result = &DeleteUserResult{Username: user.Email, MetadataTable: servicepkg.BuildMetadataIndexName(data.ownedTenantID)}
		if keepAccount {
			if err := resetEditionIdentity(tx, data, plan); err != nil {
				return err
			}
		}
		if err := plan.delete(tx, keepAccount, result); err != nil {
			return err
		}
		if err := data.updateRemainingDatasets(tx); err != nil {
			return err
		}
		if after != nil {
			return after(tx)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result.DeletedDetails = append(result.DeletedDetails, s.publishDeletionEvents(ctx, data)...)
	result.DeletedDetails = append(result.DeletedDetails, "Delete done!")
	return result, nil
}

func inactiveBefore(user *entity.User, cutoff time.Time) bool {
	if user.LastLoginTime != nil {
		return user.LastLoginTime.Before(cutoff)
	}
	return user.CreateDate != nil && user.CreateDate.Before(cutoff) || user.CreateDate == nil && user.CreateTime != nil && *user.CreateTime < cutoff.UnixMilli()
}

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

package dao

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

const (
	// PendingConfluenceFullBackfillKey marks, inside a Confluence connector's
	// config, that a scope change still needs a full scan. It is written
	// together with the new scope under the connector revision lock and removed
	// only once every linked dataset has had a full scan scheduled for that
	// scope.
	PendingConfluenceFullBackfillKey = "pending_full_backfill"

	// PendingConfluenceFullBackfillSatisfiedKey records which linked datasets
	// have already had their full scan scheduled for the current pending
	// Confluence backfill, so completed datasets are not repeatedly forced into
	// full scans while sibling datasets are still waiting.
	PendingConfluenceFullBackfillSatisfiedKey = "pending_full_backfill_satisfied_kbs"
)

// confluenceSyncScope describes which Confluence pages a connector scans. It
// mirrors the connector's base page query: a custom cql_query replaces the
// index mode, and each index mode only uses its own selector.
type confluenceSyncScope struct {
	wikiBase  string
	isCloud   bool
	cqlQuery  string
	indexMode string
	selector  string
	recursive bool
}

func confluenceScopeString(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func confluenceScopeBool(value any, fallback bool) bool {
	switch typed := value.(type) {
	case nil:
		return fallback
	case bool:
		return typed
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return fallback
}

func confluenceScopeOf(config map[string]any) confluenceSyncScope {
	scope := confluenceSyncScope{
		wikiBase:  strings.TrimRight(confluenceScopeString(config["wiki_base"]), "/"),
		isCloud:   confluenceScopeBool(config["is_cloud"], true),
		cqlQuery:  confluenceScopeString(config["cql_query"]),
		indexMode: strings.ToLower(confluenceScopeString(config["index_mode"])),
	}
	if scope.indexMode == "" {
		scope.indexMode = "everything"
	}
	if scope.cqlQuery != "" {
		scope.indexMode = ""
		return scope
	}
	switch scope.indexMode {
	case "space":
		scope.selector = confluenceScopeString(config["space"])
	case "page":
		scope.selector = confluenceScopeString(config["page_id"])
		scope.recursive = confluenceScopeBool(config["index_recursively"], false)
	}
	return scope
}

// ConfluenceSyncScopeChanged reports whether saving next over previous changes
// which Confluence pages the connector scans. Credential, batch size and other
// non-scope settings do not count.
func ConfluenceSyncScopeChanged(previous, next map[string]any) bool {
	if previous == nil || next == nil {
		return false
	}
	return confluenceScopeOf(previous) != confluenceScopeOf(next)
}

func isServerOwnedConnectorConfigKey(key string) bool {
	return key == PendingConfluenceFullBackfillKey || key == PendingConfluenceFullBackfillSatisfiedKey
}

// StripServerOwnedConnectorConfigKeys returns a shallow copy of config without
// internal server-owned keys so clients cannot forge them on create or update.
func StripServerOwnedConnectorConfigKeys(config map[string]interface{}) entity.ConnectorConfig {
	if config == nil {
		return nil
	}
	cleaned := make(entity.ConnectorConfig, len(config))
	for key, value := range config {
		if isServerOwnedConnectorConfigKey(key) {
			continue
		}
		cleaned[key] = value
	}
	return cleaned
}

func connectorConfigMap(value interface{}) (map[string]interface{}, bool) {
	switch typed := value.(type) {
	case entity.ConnectorConfig:
		return map[string]interface{}(typed), true
	case entity.JSONMap:
		return map[string]interface{}(typed), true
	case map[string]interface{}:
		return typed, true
	default:
		return nil, false
	}
}

func cloneConnectorConfig(config map[string]interface{}) entity.ConnectorConfig {
	cloned := make(entity.ConnectorConfig, len(config))
	for key, value := range config {
		cloned[key] = value
	}
	return cloned
}

func connectorConfigStringSet(config map[string]interface{}, key string) map[string]struct{} {
	result := map[string]struct{}{}
	if config == nil {
		return result
	}
	switch typed := config[key].(type) {
	case []string:
		for _, item := range typed {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				result[trimmed] = struct{}{}
			}
		}
	case []interface{}:
		for _, item := range typed {
			if str, ok := item.(string); ok {
				if trimmed := strings.TrimSpace(str); trimmed != "" {
					result[trimmed] = struct{}{}
				}
			}
		}
	}
	return result
}

func connectorConfigStringSlice(config map[string]interface{}, key string) []string {
	set := connectorConfigStringSet(config, key)
	if len(set) == 0 {
		return nil
	}
	items := make([]string, 0, len(set))
	for item := range set {
		items = append(items, item)
	}
	slices.Sort(items)
	return items
}

func confluencePendingBackfillForKB(connector *entity.Connector, kbID string) bool {
	if connector == nil || connector.Source != confluenceConnectorSource {
		return false
	}
	if !connectorConfigBool(connector.Config, PendingConfluenceFullBackfillKey) {
		return false
	}
	satisfied := connectorConfigStringSet(connector.Config, PendingConfluenceFullBackfillSatisfiedKey)
	_, ok := satisfied[kbID]
	return !ok
}

// prepareConnectorConfigUpdate strips client-supplied server-owned keys and,
// for Confluence connectors, computes or preserves pending full-backfill state
// against the locked connector revision being replaced.
func prepareConnectorConfigUpdate(stored *entity.Connector, incoming map[string]interface{}) entity.ConnectorConfig {
	config := StripServerOwnedConnectorConfigKeys(incoming)
	if stored == nil || stored.Source != confluenceConnectorSource {
		return config
	}
	if ConfluenceSyncScopeChanged(stored.Config, config) {
		if config == nil {
			config = make(entity.ConnectorConfig, 1)
		}
		config[PendingConfluenceFullBackfillKey] = true
		return config
	}
	if connectorConfigBool(stored.Config, PendingConfluenceFullBackfillKey) {
		if config == nil {
			config = make(entity.ConnectorConfig, 2)
		}
		config[PendingConfluenceFullBackfillKey] = true
		if satisfied := connectorConfigStringSlice(stored.Config, PendingConfluenceFullBackfillSatisfiedKey); len(satisfied) > 0 {
			config[PendingConfluenceFullBackfillSatisfiedKey] = satisfied
		}
	}
	return config
}

// updatePendingConfluenceFullBackfill reloads the connector under its row lock,
// records newly satisfied datasets for scheduledRevision, and clears the
// pending marker once every linked dataset is satisfied. If a newer config
// revision has already committed, the newer config and its marker are left
// untouched.
func updatePendingConfluenceFullBackfill(ctx context.Context, tx *gorm.DB, connectorID string, scheduledRevision int64, newlySatisfiedKBIDs []string) error {
	latest, err := NewConnectorDAO().GetByIDForUpdate(ctx, tx, connectorID)
	if err != nil {
		return err
	}
	if latest.Source != confluenceConnectorSource || !connectorConfigBool(latest.Config, PendingConfluenceFullBackfillKey) {
		return nil
	}
	if latest.ConfigRevision != scheduledRevision {
		return nil
	}
	var mappings []entity.Connector2Kb
	if err := tx.WithContext(ctx).Where("connector_id = ?", connectorID).Find(&mappings).Error; err != nil {
		return err
	}
	satisfied := connectorConfigStringSet(latest.Config, PendingConfluenceFullBackfillSatisfiedKey)
	changed := false
	for _, kbID := range newlySatisfiedKBIDs {
		if kbID == "" {
			continue
		}
		if _, exists := satisfied[kbID]; !exists {
			satisfied[kbID] = struct{}{}
			changed = true
		}
	}
	allSatisfied := true
	for _, mapping := range mappings {
		if _, ok := satisfied[mapping.KbID]; !ok {
			allSatisfied = false
			break
		}
	}
	if !allSatisfied && !changed {
		return nil
	}
	config := cloneConnectorConfig(latest.Config)
	if allSatisfied {
		delete(config, PendingConfluenceFullBackfillKey)
		delete(config, PendingConfluenceFullBackfillSatisfiedKey)
	} else {
		kbs := make([]string, 0, len(satisfied))
		for kbID := range satisfied {
			kbs = append(kbs, kbID)
		}
		slices.Sort(kbs)
		config[PendingConfluenceFullBackfillSatisfiedKey] = kbs
	}
	return tx.WithContext(ctx).Model(&entity.Connector{}).
		Where("id = ? AND config_revision = ?", connectorID, scheduledRevision).
		Update("config", config).Error
}

const confluenceConnectorSource = "confluence"

// unfinishedFullSyncAfter reports whether a from-beginning sync task was created
// after latestDone and ended without completing (canceled or failed).
func unfinishedFullSyncAfter(ctx context.Context, tx *gorm.DB, connectorID, kbID string, latestDone *entity.SyncLogs) (bool, error) {
	if latestDone.CreateTime == nil {
		return false, nil
	}
	var count int64
	err := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND kb_id = ? AND task_type = ? AND from_beginning = ? AND status IN ? AND create_time > ?",
			connectorID, kbID, TaskTypeSync, "1",
			[]string{string(entity.TaskStatusCancel), string(entity.TaskStatusFail)},
			*latestDone.CreateTime).
		Count(&count).Error
	return count > 0, err
}

// ConnectorConfigFlag reports a boolean connector config value.
func ConnectorConfigFlag(config map[string]interface{}, key string) bool {
	return connectorConfigBool(config, key)
}

func PrepareConnectorConfigUpdate(stored *entity.Connector, incoming interface{}) (entity.ConnectorConfig, bool) {
	config, ok := connectorConfigMap(incoming)
	if !ok {
		return nil, false
	}
	return prepareConnectorConfigUpdate(stored, config), true
}

func ConfluencePendingBackfillForKB(connector *entity.Connector, kbID string) bool {
	return confluencePendingBackfillForKB(connector, kbID)
}

func UpdatePendingConfluenceFullBackfill(ctx context.Context, tx *gorm.DB, connectorID string, scheduledRevision int64, newlySatisfiedKBIDs []string) error {
	return updatePendingConfluenceFullBackfill(ctx, tx, connectorID, scheduledRevision, newlySatisfiedKBIDs)
}

// PromoteScheduledConnectorSync widens a queued sync task to a full scan if it
// is still scheduled. It reports whether the conditional update matched a row.
func (dao *ConnectorDAO) PromoteScheduledConnectorSync(ctx context.Context, tx *gorm.DB, taskID string, promotedAt int64) (bool, error) {
	result := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("id = ? AND status = ?", taskID, string(entity.TaskStatusSchedule)).
		Updates(map[string]any{"from_beginning": "1", "poll_range_start": nil, "create_time": promotedAt})
	return result.RowsAffected > 0, result.Error
}

func (dao *ConnectorDAO) HasUnfinishedConnectorFullSync(ctx context.Context, tx *gorm.DB, connectorID, kbID string, latestDone *entity.SyncLogs) (bool, error) {
	return unfinishedFullSyncAfter(ctx, tx, connectorID, kbID, latestDone)
}

func IsConfluenceConnector(connector *entity.Connector) bool {
	return connector.Source == confluenceConnectorSource
}

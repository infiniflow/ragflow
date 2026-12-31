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
	"time"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	syncerconnector "ragflow/internal/syncer/connector"
)

// SyncIdentityPolicy reconciles a source's durable identities before publication.
// Other sources use the ordinary hash resolver and prune path.
type SyncIdentityPolicy interface {
	Resolve(context.Context, string) (ResolvedDocumentID, error)
	GuardPublication(context.Context, *gorm.DB, string, string) error
	BindPublication(context.Context, *gorm.DB, string, string) error
	GuardCompletion(context.Context, *gorm.DB) error
	Retain(context.Context, string) (string, error)
	Prune(context.Context, func(context.Context) (map[string]struct{}, error), map[string]struct{}, func(context.Context, string) error) (int64, error)
}

type syncIdentityPolicyKey struct{}

// WithSyncIdentityPolicy attaches one complete inventory's reconciliation policy.
func WithSyncIdentityPolicy(ctx context.Context, policy SyncIdentityPolicy) context.Context {
	return context.WithValue(ctx, syncIdentityPolicyKey{}, policy)
}

// SyncIdentityPolicyFromContext returns the policy prepared before task dispatch.
func SyncIdentityPolicyFromContext(ctx context.Context) SyncIdentityPolicy {
	policy, _ := ctx.Value(syncIdentityPolicyKey{}).(SyncIdentityPolicy)
	return policy
}

// UnchangedSkipper is an optional policy capability: when implemented and
// CanSkipUnchanged returns true, SyncRunner may return DocumentActionSkipped
// without invoking the document sink (useful for large local trees where an
// unchanged file should not cost several SQLite maintenance queries per scan).
// Policies that do not implement it keep the previous behaviour of always
// calling the sink.
type UnchangedSkipper interface {
	CanSkipUnchanged(sourceDocument syncerconnector.SourceDocument, resolved ResolvedDocumentID) bool
}

// SyncFailedParseRetryCooldown bounds how often an unchanged document whose last
// parse failed is re-enqueued by a sync scan. A permanently broken file must not
// be re-parsed on every scan or watcher tick, while a transient failure still
// recovers without the user editing the file.
const SyncFailedParseRetryCooldown = time.Minute

// ShouldRetryFailedParse reports whether an unchanged document's latest
// ingestion task is FAILED and its retry cooldown has elapsed. update_time is
// preferred over update_date because update_date is truncated to the second.
func ShouldRetryFailedParse(task *entity.IngestionTask, now time.Time) bool {
	if task == nil || task.Status != common.FAILED {
		return false
	}
	if task.UpdateTime != nil {
		return now.Sub(time.UnixMilli(*task.UpdateTime)) >= SyncFailedParseRetryCooldown
	}
	if task.UpdateDate != nil {
		return now.Sub(*task.UpdateDate) >= SyncFailedParseRetryCooldown
	}
	return true
}

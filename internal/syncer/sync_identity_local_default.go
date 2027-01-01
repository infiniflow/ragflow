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

//go:build !desktop

package syncer

import (
	"context"

	"ragflow/internal/dao"
	syncerconnector "ragflow/internal/syncer/connector"
)

// prepareLocalSyncIdentity is a no-op on the server build: server connectors
// keep the ordinary SourceID resolver and prune path unchanged.
func prepareLocalSyncIdentity(ctx context.Context, _ dao.SyncTaskContext, _ syncerconnector.Connector) (context.Context, error) {
	return ctx, nil
}

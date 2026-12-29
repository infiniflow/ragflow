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

//go:build !ee

package syncer

import (
	"context"
	"net/http"

	"ragflow/internal/dao"
	syncerconnector "ragflow/internal/syncer/connector"

	"github.com/gin-gonic/gin"
)

func recordTaskEvent(string, int, string, string) {}

func SetupEERouter(engine *gin.Engine, service *Service) http.Handler { return engine }

func prepareSyncIdentity(ctx context.Context, taskContext dao.SyncTaskContext, connector syncerconnector.Connector) (context.Context, error) {
	return prepareLocalSyncIdentity(ctx, taskContext, connector)
}

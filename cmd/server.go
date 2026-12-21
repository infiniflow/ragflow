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

package main

import (
	"context"
	"ragflow/internal/admin"

	"ragflow/internal/common"
	"ragflow/internal/server/bootstrap"
	"ragflow/internal/server/chatter"
)

func runChatterServer(ctx context.Context, serverType common.ServerType, arguments *bootstrap.ServerArgs) error {
	return chatter.Run(ctx, serverType, arguments)
}

func runStandaloneChatter(ctx context.Context, arguments *bootstrap.ServerArgs) error {
	return chatter.Run(ctx, common.ServerTypeStandalone, arguments)
}

func standaloneModes() []string {
	return []string{"admin", "api", "ingestor", "syncer", "chatter"}
}

func runAdminServer(ctx context.Context, serverType common.ServerType, serverName string, arguments *bootstrap.ServerArgs) error {
	return admin.Run(ctx, serverType, serverName, arguments)
}

func runStandaloneAdmin(ctx context.Context, arguments *bootstrap.ServerArgs) error {
	return admin.Run(ctx, common.ServerTypeStandalone, "standalone_admin", arguments)
}

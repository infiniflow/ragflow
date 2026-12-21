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

//go:build desktop

package main

import (
	"context"
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/server/bootstrap"
)

func runChatterServer(context.Context, common.ServerType, *bootstrap.ServerArgs) error {
	return fmt.Errorf("chat-channel chatter mode is not available in the desktop build")
}

func runStandaloneChatter(context.Context, *bootstrap.ServerArgs) error {
	return fmt.Errorf("chat-channel chatter mode is not available in the desktop build")
}

// Desktop has no admin console: it is a single-user local app with no login
// page, so the admin server and its superuser bootstrap are not built in.
func standaloneModes() []string {
	return []string{"api", "ingestor", "syncer"}
}

func runAdminServer(context.Context, common.ServerType, string, *bootstrap.ServerArgs) error {
	return fmt.Errorf("admin mode is not available in the desktop build")
}

func runStandaloneAdmin(context.Context, *bootstrap.ServerArgs) error {
	return fmt.Errorf("admin mode is not available in the desktop build")
}

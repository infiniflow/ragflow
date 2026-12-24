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

package cli

import (
	"fmt"
)

// SyncerShowVersionCommand show RAGFlow syncer server version
func (c *CLI) SyncerShowVersionCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	syncerServerClient := c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer]
	resp, err := syncerServerClient.Request(commandCount, "GET", "/syncer/version", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to show syncer server version: %w", err)
	}

	return HandleCommonDataResponse(resp, fmt.Sprintf("show syncer server version"))
}

// SyncerSetLogLevelCommand set log level (admin mode only).
func (c *CLI) SyncerSetLogLevelCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != SyncerMode {
		return nil, fmt.Errorf("this command is only allowed in SYNCER_SERVER mode")
	}

	logLevel, ok := cmd.Params["level"].(string)
	if !ok {
		return nil, fmt.Errorf("no log level")
	}

	payload := map[string]interface{}{
		"level": logLevel,
	}

	syncerServerClient := c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer]

	resp, err := syncerServerClient.Request(commandCount, "PUT", "/syncer/config/log", "admin", nil, payload)
	if err != nil {
		return nil, fmt.Errorf("failed to change syncer server log level: %w", err)
	}

	return HandleSimpleResponse(resp, "change syncer server log level")
}

func (c *CLI) SyncerShowLogLevelCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != SyncerMode {
		return nil, fmt.Errorf("this command is only allowed in SYNCER_SERVER mode")
	}

	syncerServerClient := c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer]

	resp, err := syncerServerClient.Request(commandCount, "GET", "/syncer/config/log", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get syncer server log level config: %w", err)
	}

	return HandleCommonDataResponse(resp, fmt.Sprintf("get syncer server log level config"))
}

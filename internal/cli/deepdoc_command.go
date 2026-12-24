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

// DeepDocShowVersionCommand show RAGFlow deepdoc version
func (c *CLI) DeepDocShowVersionCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]
	resp, err := deepDocServerClient.Request(commandCount, "GET", "/deepdoc/version", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to show deepdoc version: %w", err)
	}

	return HandleCommonDataResponse(resp, fmt.Sprintf("show deepdoc version"))
}

// DeepDocSetLogLevelCommand set log level (admin mode only).
func (c *CLI) DeepDocSetLogLevelCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	logLevel, ok := cmd.Params["level"].(string)
	if !ok {
		return nil, fmt.Errorf("no log level")
	}

	payload := map[string]interface{}{
		"level": logLevel,
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	resp, err := deepDocServerClient.Request(commandCount, "PUT", "/deepdoc/config/log", "admin", nil, payload)
	if err != nil {
		return nil, fmt.Errorf("failed to change log level: %w", err)
	}

	return HandleSimpleResponse(resp, "change log level")
}

func (c *CLI) DeepDocShowLogLevelCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	resp, err := deepDocServerClient.Request(commandCount, "GET", "/deepdoc/config/log", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get log level config: %w", err)
	}

	return HandleCommonDataResponse(resp, fmt.Sprintf("get log level config"))
}

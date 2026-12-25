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

func (c *CLI) DeepDocListModels(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	resp, err := deepDocServerClient.Request(commandCount, "GET", "/deepdoc/models", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to list models: %w", err)
	}

	return HandleCommonResponse(resp, fmt.Sprintf("list models"))
}

func (c *CLI) DeepDocListModelInstances(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	resp, err := deepDocServerClient.Request(commandCount, "GET", "/deepdoc/model-instances", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to list model instances: %w", err)
	}

	return HandleCommonResponse(resp, fmt.Sprintf("list model instances"))
}

func (c *CLI) DeepDocShowModelInstance(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	modelInstance, ok := cmd.Params["model_instance"].(string)
	if !ok {
		return nil, fmt.Errorf("no model instance")
	}

	resp, err := deepDocServerClient.Request(commandCount, "GET", "/deepdoc/model-instances/"+modelInstance, "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to show model instance: %w", err)
	}

	return HandleCommonDataResponse(resp, fmt.Sprintf("show model instance"))
}

func (c *CLI) DeepDocLoadModel(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	modelType, ok := cmd.Params["model_type"].(string)
	if !ok {
		return nil, fmt.Errorf("no model type")
	}

	modelName, ok := cmd.Params["model_name"].(string)
	if !ok {
		return nil, fmt.Errorf("no model name")
	}

	payload := map[string]interface{}{
		"model_type": modelType,
		"model_name": modelName,
	}

	target := map[string]interface{}{}
	gpuNumber, ok := cmd.Params["gpu"].(int)
	if ok {
		target = map[string]interface{}{
			"device_type": "gpu",
			"device_id":   gpuNumber,
		}
	} else {
		target = map[string]interface{}{
			"device_type": "cpu",
			"device_id":   0,
		}
	}

	payload["targets"] = []interface{}{target}
	resp, err := deepDocServerClient.Request(commandCount, "POST", "/deepdoc/model-instances", "web", nil, payload)
	if err != nil {
		return nil, fmt.Errorf("failed to load model: %w", err)
	}

	return HandleCommonDataResponse(resp, fmt.Sprintf("load model"))
}

func (c *CLI) DeepDocUnloadModel(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	modelInstance, ok := cmd.Params["model_instance"].(string)
	if !ok {
		return nil, fmt.Errorf("no model instance")
	}

	resp, err := deepDocServerClient.Request(commandCount, "DELETE", "/deepdoc/model-instances/"+modelInstance, "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to unload model: %w", err)
	}

	return HandleCommonDataResponse(resp, fmt.Sprintf("unload model"))
}

func (c *CLI) DeepDocListDevices(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	resp, err := deepDocServerClient.Request(commandCount, "GET", "/deepdoc/devices", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to list devices: %w", err)
	}

	return HandleCommonResponse(resp, fmt.Sprintf("list devices"))
}

func (c *CLI) DeepDocAddWorker(commandCount int, cmd *Command) (ResponseIf, error) {
	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	modelType, ok := cmd.Params["model_type"].(string)
	if !ok {
		return nil, fmt.Errorf("no model type")
	}

	modelName, ok := cmd.Params["model_name"].(string)
	if !ok {
		return nil, fmt.Errorf("no model name")
	}

	payload := map[string]interface{}{
		"model_type": modelType,
		"model_name": modelName,
	}

	gpuNumber, ok := cmd.Params["gpu"].(int)
	if ok {
		payload["device_type"] = "gpu"
		payload["device_id"] = gpuNumber
	} else {
		payload["device_type"] = "cpu"
		payload["device_id"] = 0
	}

	resp, err := deepDocServerClient.Request(commandCount, "POST", "/deepdoc/workers", "web", nil, payload)
	if err != nil {
		return nil, fmt.Errorf("failed to add worker: %w", err)
	}

	return HandleCommonDataResponse(resp, fmt.Sprintf("add worker"))
}

func (c *CLI) DeepDocDeleteWorker(commandCount int, cmd *Command) (ResponseIf, error) {
	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	workerId, ok := cmd.Params["worker_id"].(string)
	if ok {
		resp, err := deepDocServerClient.Request(commandCount, "DELETE", "/deepdoc/workers/"+workerId, "web", nil, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to delete worker: %w", err)
		}
		return HandleCommonDataResponse(resp, fmt.Sprintf("delete worker"))
	}
	modelType, ok := cmd.Params["model_type"].(string)
	if !ok {
		return nil, fmt.Errorf("no model type")
	}

	modelName, ok := cmd.Params["model_name"].(string)
	if !ok {
		return nil, fmt.Errorf("no model name")
	}

	payload := map[string]interface{}{
		"model_type": modelType,
		"model_name": modelName,
	}

	gpuNumber, ok := cmd.Params["gpu"].(int)
	if ok {
		payload["device_type"] = "gpu"
		payload["device_id"] = gpuNumber
	} else {
		payload["device_type"] = "cpu"
		payload["device_id"] = 0
	}

	resp, err := deepDocServerClient.Request(commandCount, "DELETE", "/deepdoc/workers", "web", nil, payload)
	if err != nil {
		return nil, fmt.Errorf("failed to delete worker: %w", err)
	}
	return HandleCommonDataResponse(resp, fmt.Sprintf("delete worker"))
}

func (c *CLI) DeepDocListWorkers(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	resp, err := deepDocServerClient.Request(commandCount, "GET", "/deepdoc/workers", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to list workers: %w", err)
	}

	return HandleCommonResponse(resp, fmt.Sprintf("list workers"))
}

func (c *CLI) DeepDocStartService(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEEPDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	resp, err := deepDocServerClient.Request(commandCount, "POST", "/deepdoc/service", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to start service: %w", err)
	}

	return HandleSimpleResponse(resp, fmt.Sprintf("start service"))
}

func (c *CLI) DeepDocStopService(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEEPDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	resp, err := deepDocServerClient.Request(commandCount, "DELETE", "/deepdoc/service", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to stop service: %w", err)
	}

	return HandleSimpleResponse(resp, fmt.Sprintf("stop service"))
}

func (c *CLI) DeepDocShowService(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.CLIMode != DeepDocMode {
		return nil, fmt.Errorf("this command is only allowed in DEEPDOC mode")
	}

	deepDocServerClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]

	resp, err := deepDocServerClient.Request(commandCount, "GET", "/deepdoc/service", "web", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to show service: %w", err)
	}

	return HandleCommonDataResponse(resp, fmt.Sprintf("show service"))
}

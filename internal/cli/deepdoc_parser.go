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

func (p *Parser) parseDeepDocPingServer() (*Command, error) {
	cmd := NewCommand("deepdoc_ping_server")
	p.nextToken()
	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// region LIST commands

func (p *Parser) parseDeepDocListCommands() (*Command, error) {
	p.nextToken() // consume LIST

	switch p.curToken.Type {
	case TokenAPI:
		return p.parseDeepDocListAPIs()
	case TokenIngestor:
		return p.parseDeepDocListIngestors()
	case TokenSyncer:
		return p.parseDeepDocListSyncers()
	case TokenDeepDoc:
		return p.parseDeepDocListDeepDocs()
	case TokenModels:
		return p.parseDeepDocListModels()
	case TokenInstances:
		return p.parseDeepDocListModelInstances()
	case TokenWorkers:
		return p.parseDeepDocListWorkers()
	case TokenDevices:
		return p.parseDeepDocListDevices()
	case TokenFeatures:
		return p.parseDeepDocListFeatures()
	default:
		return nil, fmt.Errorf("unknown LIST target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseDeepDocListAPIs() (*Command, error) {
	cmd := NewCommand("deepdoc_list_api_servers")
	p.nextToken() // consume API

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseDeepDocListIngestors() (*Command, error) {
	cmd := NewCommand("deepdoc_list_ingestor_servers")
	p.nextToken() // consume INGESTOR

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseDeepDocListSyncers() (*Command, error) {
	cmd := NewCommand("deepdoc_list_syncer_servers")
	p.nextToken() // consume DATASETS

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseDeepDocListDeepDocs() (*Command, error) {
	cmd := NewCommand("deepdoc_list_deepdoc_servers")
	p.nextToken() // consume DEEPDOCS

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// syntax: list models
func (p *Parser) parseDeepDocListModels() (*Command, error) {
	cmd := NewCommand("deepdoc_list_models")
	p.nextToken() // consume MODELS

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// syntax: list instances
func (p *Parser) parseDeepDocListModelInstances() (*Command, error) {
	cmd := NewCommand("deepdoc_list_model_instances")
	p.nextToken() // consume INSTANCES

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// syntax: list workers
func (p *Parser) parseDeepDocListWorkers() (*Command, error) {
	cmd := NewCommand("deepdoc_list_workers")
	p.nextToken() // consume WORKERS

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// syntax: list devices
func (p *Parser) parseDeepDocListDevices() (*Command, error) {
	cmd := NewCommand("deepdoc_list_devices")
	p.nextToken() // consume DEVICES

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// syntax: list features
func (p *Parser) parseDeepDocListFeatures() (*Command, error) {
	cmd := NewCommand("deepdoc_list_features")
	p.nextToken() // consume FEATURES

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// endregion LIST commands

// region SHOW commands

func (p *Parser) parseDeepDocShowCommands() (*Command, error) {
	p.nextToken() // consume SHOW
	switch p.curToken.Type {
	case TokenVersion:
		return p.parseDeepDocShowVersion()
	case TokenCurrent:
		return p.parseDeepDocShowCurrent()
	case TokenAdmin:
		return p.parseDeepDocShowAdmin()
	case TokenAPI:
		return p.parseDeepDocShowAPI()
	case TokenIngestor:
		return p.parseDeepDocShowIngestor()
	case TokenSyncer:
		return p.parseDeepDocShowSyncer()
	case TokenLog:
		return p.parseDeepDocShowLogCommands()
	case TokenInstance:
		return p.parseDeepDocShowInstance()
	case TokenHardware:
		return p.parseDeepDocShowHardware()
	case TokenService:
		return p.parseDeepDocShowService()
	default:
		return nil, fmt.Errorf("unknown SHOW target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseDeepDocShowVersion() (*Command, error) {
	p.nextToken() // consume VERSION

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return NewCommand("deepdoc_show_version"), nil
}

// SHOW CURRENT
func (p *Parser) parseDeepDocShowCurrent() (*Command, error) {
	p.nextToken() // consume CURRENT

	cmd := NewCommand("deepdoc_show_current_server")
	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW ADMIN CLIENT
func (p *Parser) parseDeepDocShowAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("deepdoc_show_admin_client")
	default:
		return nil, fmt.Errorf("expected CLIENT after ADMIN")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// SHOW API CLIENT <client_name>
func (p *Parser) parseDeepDocShowAPI() (*Command, error) {
	p.nextToken() // consume API

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("deepdoc_show_api_client")

		clientName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected API client name: %w", err)
		}
		cmd.Params["api_client_name"] = clientName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected CLIENT after API")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW INGESTOR CLIENT <client_name>
func (p *Parser) parseDeepDocShowIngestor() (*Command, error) {
	p.nextToken() // consume Ingestor

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("deepdoc_show_ingestor_client")

		clientName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected Ingestor client name: %w", err)
		}
		cmd.Params["ingestor_client_name"] = clientName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected CLIENT after Ingestor")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW SYNCER CLIENT <client_name>
func (p *Parser) parseDeepDocShowSyncer() (*Command, error) {
	p.nextToken() // consume Syncer

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("deepdoc_show_syncer_client")

		clientName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected Syncer client name: %w", err)
		}
		cmd.Params["syncer_client_name"] = clientName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected CLIENT after Syncer")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW DEEPDOC CLIENT <client_name>
func (p *Parser) parseDeepDocShowDeepDoc() (*Command, error) {
	p.nextToken() // consume DeepDoc

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("deepdoc_show_deepdoc_client")

		clientName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected DeepDoc client name: %w", err)
		}
		cmd.Params["deepdoc_client_name"] = clientName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected CLIENT after DeepDoc")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

func (p *Parser) parseDeepDocShowLogCommands() (*Command, error) {
	p.nextToken() // consume LOG

	switch p.curToken.Type {
	case TokenLevel:
		return p.parseDeepDocShowLogLevel()
	default:
		return nil, fmt.Errorf("expected LEVEL after LOG")
	}
}

func (p *Parser) parseDeepDocShowLogLevel() (*Command, error) {
	p.nextToken() // consume LEVEL

	cmd := NewCommand("deepdoc_show_log_level")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW INSTANCE 'abc'
func (p *Parser) parseDeepDocShowInstance() (*Command, error) {
	p.nextToken() // consume INSTANCE
	cmd := NewCommand("deepdoc_show_instance")

	instanceName, err := p.parseQuotedString()
	if err != nil {
		return nil, fmt.Errorf("expected instance name: %w", err)
	}
	cmd.Params["model_instance"] = instanceName
	p.nextToken()

	return cmd, nil
}

// SHOW HARDWARE
func (p *Parser) parseDeepDocShowHardware() (*Command, error) {
	p.nextToken() // consume HARDWARE
	cmd := NewCommand("deepdoc_show_hardware")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW SERVICE
func (p *Parser) parseDeepDocShowService() (*Command, error) {
	p.nextToken() // consume SERVICE
	cmd := NewCommand("deepdoc_show_service")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// region SET commands

func (p *Parser) parseDeepDocSetCommands() (*Command, error) {
	p.nextToken() // consume SET

	switch p.curToken.Type {
	case TokenLog:
		return p.parseDeepDocSetLog()
	default:
		return nil, fmt.Errorf("unknown SET target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseDeepDocSetLog() (*Command, error) {
	p.nextToken() // consume LOG

	switch p.curToken.Type {
	case TokenLevel:
		return p.parseDeepDocSetLogLevel()
	default:
		return nil, fmt.Errorf("unknown log target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseDeepDocSetLogLevel() (*Command, error) {
	p.nextToken() // consume LEVEL

	cmd := NewCommand("deepdoc_set_log_level")
	switch p.curToken.Type {
	case TokenDebug:
		cmd.Params["level"] = "debug"
	case TokenInfo:
		cmd.Params["level"] = "info"
	case TokenWarn:
		cmd.Params["level"] = "warn"
	case TokenError:
		cmd.Params["level"] = "error"
	case TokenFatal:
		cmd.Params["level"] = "fatal"
	case TokenPanic:
		cmd.Params["level"] = "panic"
	default:
		return nil, fmt.Errorf("unknown log level: %s", p.curToken.Value)
	}
	p.nextToken()
	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// endregion SET commands

// region RESET commands

func (p *Parser) parseDeepDocUseCommands() (*Command, error) {
	p.nextToken() // consume USE

	switch p.curToken.Type {
	case TokenAPI:
		return p.parseDeepDocUseAPI()
	case TokenAdmin:
		return p.parseDeepDocUseAdmin()
	case TokenIngestor:
		return p.parseDeepDocUseIngestor()
	case TokenSyncer:
		return p.parseDeepDocUseSyncer()
	case TokenDeepDoc:
		return p.parseDeepDocUseDeepDoc()
	default:
		return nil, fmt.Errorf("expected MODEL or SKILL after USE")
	}
}

func (p *Parser) parseDeepDocUseAPI() (*Command, error) {
	p.nextToken() // consume API

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("deepdoc_use_api_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseDeepDocUseIngestor() (*Command, error) {
	p.nextToken() // consume Ingestor

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("deepdoc_use_ingestor_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseDeepDocUseSyncer() (*Command, error) {
	p.nextToken() // consume Syncer

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("deepdoc_use_syncer_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseDeepDocUseDeepDoc() (*Command, error) {
	p.nextToken() // consume DeepDoc

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("deepdoc_use_deepdoc_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseDeepDocUseAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	cmd := NewCommand("deepdoc_use_admin_server")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseDeepDocAddCommand() (*Command, error) {
	p.nextToken() // consume ADD
	switch p.curToken.Type {
	case TokenAdmin:
		return p.parseDeepDocAddAdmin()
	case TokenAPI:
		return p.parseDeepDocAddAPI()
	case TokenIngestor:
		return p.parseDeepDocAddIngestor()
	case TokenSyncer:
		return p.parseDeepDocAddSyncer()
	case TokenDeepDoc:
		return p.parseDeepDocAddDeepDoc()
	case TokenWorker:
		return p.parseDeepDocAddWorker()
	default:
		return nil, fmt.Errorf("unknown ADD target: %s", p.curToken.Value)
	}
}

// syntax: add admin host '127.0.0.1:9333' user 'ccc' password 'ppp'
func (p *Parser) parseDeepDocAddAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	if p.curToken.Type != TokenHost {
		return nil, fmt.Errorf("expected HOST")
	}
	p.nextToken()

	host, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()

	ip, port, err := parseHostPort(host)
	if err != nil {
		return nil, err
	}

	cmd := NewCommand("deepdoc_add_admin_client")
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

// syntax: ADD API 'abc' HOST '127.0.0.1:9333';
func (p *Parser) parseDeepDocAddAPI() (*Command, error) {
	p.nextToken() // consume API

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	if p.curToken.Type != TokenHost {
		return nil, fmt.Errorf("expected HOST")
	}
	p.nextToken()

	host, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()

	ip, port, err := parseHostPort(host)
	if err != nil {
		return nil, err
	}

	cmd := NewCommand("deepdoc_add_api_client")
	cmd.Params["server_name"] = serverName
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

// syntax: add ingestor 'abc' host '127.0.0.1:9333' user 'ccc' password 'ppp'
func (p *Parser) parseDeepDocAddIngestor() (*Command, error) {
	p.nextToken() // consume INGESTOR

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	if p.curToken.Type != TokenHost {
		return nil, fmt.Errorf("expected HOST")
	}
	p.nextToken()

	host, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()

	ip, port, err := parseHostPort(host)
	if err != nil {
		return nil, err
	}

	cmd := NewCommand("deepdoc_add_ingestor_client")
	cmd.Params["server_name"] = serverName
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

// syntax: add syncer 'abc' host '127.0.0.1:9333' user 'ccc' password 'ppp'
func (p *Parser) parseDeepDocAddSyncer() (*Command, error) {
	p.nextToken() // consume SYNCER

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	if p.curToken.Type != TokenHost {
		return nil, fmt.Errorf("expected HOST")
	}
	p.nextToken()

	host, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()

	ip, port, err := parseHostPort(host)
	if err != nil {
		return nil, err
	}

	cmd := NewCommand("deepdoc_add_syncer_client")
	cmd.Params["server_name"] = serverName
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

// syntax: add deepdoc 'abc' host '127.0.0.1:9333' user 'ccc' password 'ppp'
func (p *Parser) parseDeepDocAddDeepDoc() (*Command, error) {
	p.nextToken() // consume DEEPDOC

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	if p.curToken.Type != TokenHost {
		return nil, fmt.Errorf("expected HOST")
	}
	p.nextToken()

	host, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()

	ip, port, err := parseHostPort(host)
	if err != nil {
		return nil, err
	}

	cmd := NewCommand("deepdoc_add_deepdoc_client")
	cmd.Params["server_name"] = serverName
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

// syntax: add worker ocr-det
// syntax: add worker ocr-det gpu 0
func (p *Parser) parseDeepDocAddWorker() (*Command, error) {
	p.nextToken() // consume WORKER

	cmd := NewCommand("deepdoc_add_worker")

	switch p.curToken.Type {
	case TokenOCRDetect:
		cmd.Params["model_type"] = "ocr-det"
	case TokenOCRRecognition:
		cmd.Params["model_type"] = "ocr-rec"
	case TokenDLA:
		cmd.Params["model_type"] = "dla"
	case TokenTable:
		cmd.Params["model_type"] = "table"
	default:
		return nil, fmt.Errorf("unknown model type: %s", p.curToken.Value)
	}
	p.nextToken() // consume model type

	if p.curToken.Type == TokenGPU {
		p.nextToken() // consume GPU
		gpuNumber, err := p.parseNumber()
		if err != nil {
			return nil, err
		}
		cmd.Params["gpu_number"] = gpuNumber
	}

	return cmd, nil
}

func (p *Parser) parseDeepDocDeleteCommands() (*Command, error) {
	p.nextToken() // consume DELETE
	switch p.curToken.Type {
	case TokenAdmin:
		return p.parseDeepDocDeleteAdmin()
	case TokenAPI:
		return p.parseDeepDocDeleteAPI()
	case TokenIngestor:
		return p.parseDeepDocDeleteIngestor()
	case TokenSyncer:
		return p.parseDeepDocDeleteSyncer()
	case TokenDeepDoc:
		return p.parseDeepDocDeleteDeepDoc()
	default:
		return nil, fmt.Errorf("unknown ADD target: %s", p.curToken.Value)
	}
}

// syntax: delete admin server 'abc'
func (p *Parser) parseDeepDocDeleteAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	cmd := NewCommand("deepdoc_delete_admin_client")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// syntax: delete api 'abc'
func (p *Parser) parseDeepDocDeleteAPI() (*Command, error) {
	p.nextToken() // consume API

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	cmd := NewCommand("deepdoc_delete_api_client")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// syntax: delete ingestor 'abc'
func (p *Parser) parseDeepDocDeleteIngestor() (*Command, error) {
	p.nextToken() // consume INGESTOR

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	cmd := NewCommand("deepdoc_delete_ingestor_client")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// syntax: delete syncer 'abc'
func (p *Parser) parseDeepDocDeleteSyncer() (*Command, error) {
	p.nextToken() // consume SYNCER

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	cmd := NewCommand("deepdoc_delete_syncer_client")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// syntax: delete deepdoc 'abc'
func (p *Parser) parseDeepDocDeleteDeepDoc() (*Command, error) {
	p.nextToken() // consume DEEPDOC

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	cmd := NewCommand("deepdoc_delete_deepdoc_client")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// syntax: remove worker dla;
func (p *Parser) parseDeepDocRemoveWorker() (*Command, error) {
	p.nextToken() // consume WORKER

	cmd := NewCommand("deepdoc_remove_worker")

	switch p.curToken.Type {
	case TokenOCRDetect:
		cmd.Params["model_type"] = "ocr-det"
	case TokenOCRRecognition:
		cmd.Params["model_type"] = "ocr-rec"
	case TokenDLA:
		cmd.Params["model_type"] = "dla"
	case TokenTable:
		cmd.Params["model_type"] = "table"
	case TokenNumber:
		workerId, err := p.parseNumber()
		if err != nil {
			return nil, err
		}
		cmd.Params["worker_id"] = workerId
		return cmd, nil
	default:
		return nil, fmt.Errorf("unknown model type: %s", p.curToken.Value)
	}
	p.nextToken() // consume model type

	if p.curToken.Type == TokenGPU {
		p.nextToken() // consume GPU
		gpuNumber, err := p.parseNumber()
		if err != nil {
			return nil, err
		}
		cmd.Params["gpu_number"] = gpuNumber
	}

	return cmd, nil
}

// syntax: load ocr_detect 'abc'
// syntax: load ocr_detect 'abc' gpu 0
// syntax: load ocr_rec 'abc'
// syntax: load ocr_rec 'abc' gpu 0
// syntax: load dla 'abc'
func (p *Parser) parseDeepDocLoadModel() (*Command, error) {
	p.nextToken() // consume LOAD

	cmd := NewCommand("deepdoc_load_model")
	switch p.curToken.Type {
	case TokenOCRDetect:
		cmd.Params["model_type"] = "ocr-det"
	case TokenOCRRecognition:
		cmd.Params["model_type"] = "ocr-rec"
	case TokenDLA:
		cmd.Params["model_type"] = "dla"
	case TokenTable:
		cmd.Params["model_type"] = "table"
	case TokenVLM:
		cmd.Params["model_type"] = "vlm"
	default:
		return nil, fmt.Errorf("unknown model type: %s", p.curToken.Value)
	}
	p.nextToken()

	modelName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()

	cmd.Params["model_name"] = modelName

	if p.curToken.Type == TokenGPU {
		p.nextToken()
		cmd.Params["gpu"], err = p.parseNumber()
		if err != nil {
			return nil, err
		}
	}

	return cmd, nil
}

// syntax: unload instance 'abc'
func (p *Parser) parseDeepDocUnloadModel() (*Command, error) {
	p.nextToken() // consume UNLOAD

	if p.curToken.Type != TokenInstance {
		return nil, fmt.Errorf("unknown unload target: %s", p.curToken.Value)
	}
	p.nextToken()

	modelInstance, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()

	cmd := NewCommand("deepdoc_unload_model")
	cmd.Params["model_instance"] = modelInstance

	return cmd, nil
}

// syntax: infer vlm 'filename'
func (p *Parser) parseDeepDocInfer() (*Command, error) {
	p.nextToken() // consume INFER

	cmd := NewCommand("deepdoc_infer_model")
	switch p.curToken.Type {
	case TokenDLA:
		cmd.Params["model_type"] = "dla"
	case TokenOCRDetect:
		cmd.Params["model_type"] = "ocr-det"
	case TokenOCRRecognition:
		cmd.Params["model_type"] = "ocr-rec"
	case TokenTable:
		cmd.Params["model_type"] = "table"
	case TokenVLM:
		cmd.Params["model_type"] = "vlm"
	default:
		return nil, fmt.Errorf("unknown infer model type: %s", p.curToken.Value)
	}
	p.nextToken()

	path, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()

	cmd.Params["path"] = path

	return cmd, nil
}

// syntax: start service
func (p *Parser) parseDeepDocStartService() (*Command, error) {
	p.nextToken() // consume START
	cmd := NewCommand("deepdoc_start_service")

	if p.curToken.Type != TokenService {
		return nil, fmt.Errorf("expected SERVICE")
	}
	p.nextToken()
	return cmd, nil
}

// syntax: stop service
func (p *Parser) parseDeepDocStopService() (*Command, error) {
	p.nextToken() // consume STOP
	cmd := NewCommand("deepdoc_stop_service")

	if p.curToken.Type != TokenService {
		return nil, fmt.Errorf("expected SERVICE")
	}
	p.nextToken()

	return cmd, nil
}

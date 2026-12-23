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

// Command parsers
func (p *Parser) parseIngestorLoginUser() (*Command, error) {
	cmd := NewCommand("ingestor_login_user")

	p.nextToken() // consume LOGIN
	if p.curToken.Type != TokenAdmin {
		return nil, fmt.Errorf("expected ADMIN after LOGIN")
	}

	p.nextToken()
	email, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	cmd.Params["email"] = email
	p.nextToken()

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

func (p *Parser) parseIngestorLogout() (*Command, error) {
	cmd := NewCommand("ingestor_logout")
	p.nextToken()
	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseIngestorPingServer() (*Command, error) {
	cmd := NewCommand("ingestor_ping_server")
	p.nextToken()
	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// region LIST commands

func (p *Parser) parseIngestorListCommands() (*Command, error) {
	p.nextToken() // consume LIST

	switch p.curToken.Type {
	case TokenAPI:
		return p.parseIngestorListAPIs()
	case TokenIngestor:
		return p.parseIngestorListIngestors()
	case TokenSyncer:
		return p.parseIngestorListSyncers()
	case TokenDeepDoc:
		return p.parseIngestorListDeepDocs()
	default:
		return nil, fmt.Errorf("unknown LIST target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseIngestorListAPIs() (*Command, error) {
	cmd := NewCommand("ingestor_list_api_clients")
	p.nextToken() // consume API

	if p.curToken.Type != TokenClients {
		return nil, fmt.Errorf("expected CLIENTS")
	}
	p.nextToken()

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseIngestorListIngestors() (*Command, error) {
	cmd := NewCommand("ingestor_list_ingestor_clients")
	p.nextToken() // consume INGESTOR

	if p.curToken.Type != TokenClients {
		return nil, fmt.Errorf("expected CLIENTS")
	}
	p.nextToken()

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseIngestorListSyncers() (*Command, error) {
	cmd := NewCommand("ingestor_list_syncer_clients")
	p.nextToken() // consume SYNCERS

	if p.curToken.Type != TokenClients {
		return nil, fmt.Errorf("expected CLIENTS")
	}
	p.nextToken()

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseIngestorListDeepDocs() (*Command, error) {
	cmd := NewCommand("ingestor_list_deepdoc_clients")
	p.nextToken() // consume DEEPDOCs

	if p.curToken.Type != TokenClients {
		return nil, fmt.Errorf("expected CLIENTS")
	}
	p.nextToken()

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// endregion LIST commands

// region SHOW commands

func (p *Parser) parseIngestorShowCommands() (*Command, error) {
	p.nextToken() // consume SHOW
	switch p.curToken.Type {
	case TokenVersion:
		return p.parseIngestorShowVersion()
	case TokenCurrent:
		return p.parseIngestorShowCurrent()
	case TokenAdmin:
		return p.parseIngestorShowAdmin()
	case TokenAPI:
		return p.parseIngestorShowAPI()
	case TokenIngestor:
		return p.parseIngestorShowIngestor()
	case TokenSyncer:
		return p.parseIngestorShowSyncer()
	case TokenDeepDoc:
		return p.parseIngestorShowDeepDoc()
	case TokenLog:
		return p.parseIngestorShowLogCommands()
	case TokenHardware:
		return p.parseIngestorShowHardware()
	default:
		return nil, fmt.Errorf("unknown SHOW target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseIngestorShowVersion() (*Command, error) {
	p.nextToken() // consume VERSION

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return NewCommand("ingestor_show_version"), nil
}

// SHOW CURRENT
func (p *Parser) parseIngestorShowCurrent() (*Command, error) {
	p.nextToken() // consume CURRENT

	cmd := NewCommand("ingestor_show_current_server")
	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW ADMIN CLIENT
func (p *Parser) parseIngestorShowAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("ingestor_show_admin_client")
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
func (p *Parser) parseIngestorShowAPI() (*Command, error) {
	p.nextToken() // consume API

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("ingestor_show_api_client")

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
func (p *Parser) parseIngestorShowIngestor() (*Command, error) {
	p.nextToken() // consume Ingestor

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("ingestor_show_ingestor_client")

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
func (p *Parser) parseIngestorShowSyncer() (*Command, error) {
	p.nextToken() // consume Syncer

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("ingestor_show_syncer_client")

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
func (p *Parser) parseIngestorShowDeepDoc() (*Command, error) {
	p.nextToken() // consume DeepDoc

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("ingestor_show_deepdoc_client")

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

func (p *Parser) parseIngestorShowLogCommands() (*Command, error) {
	p.nextToken() // consume LOG

	switch p.curToken.Type {
	case TokenLevel:
		return p.parseIngestorShowLogLevel()
	default:
		return nil, fmt.Errorf("expected LEVEL after LOG")
	}
}

func (p *Parser) parseIngestorShowLogLevel() (*Command, error) {
	p.nextToken() // consume LEVEL

	cmd := NewCommand("ingestor_show_log_level")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW HARDWARE
func (p *Parser) parseIngestorShowHardware() (*Command, error) {
	p.nextToken() // consume HARDWARE
	cmd := NewCommand("ingestor_show_hardware")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// region SET commands

func (p *Parser) parseIngestorSetCommands() (*Command, error) {
	p.nextToken() // consume SET

	switch p.curToken.Type {
	case TokenLog:
		return p.parseIngestorSetLog()
	default:
		return nil, fmt.Errorf("unknown SET target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseIngestorSetLog() (*Command, error) {
	p.nextToken() // consume LOG

	switch p.curToken.Type {
	case TokenLevel:
		return p.parseIngestorSetLogLevel()
	default:
		return nil, fmt.Errorf("unknown log target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseIngestorSetLogLevel() (*Command, error) {
	p.nextToken() // consume LEVEL

	cmd := NewCommand("ingestor_set_log_level")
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

func (p *Parser) parseIngestorUse() (*Command, error) {
	p.nextToken() // consume USE

	switch p.curToken.Type {
	case TokenAPI:
		return p.parseIngestorUseAPI()
	case TokenAdmin:
		return p.parseIngestorUseAdmin()
	case TokenIngestor:
		return p.parseIngestorUseIngestor()
	case TokenSyncer:
		return p.parseIngestorUseSyncer()
	case TokenDeepDoc:
		return p.parseIngestorUseDeepDoc()
	default:
		return nil, fmt.Errorf("expected MODEL or SKILL after USE")
	}
}

func (p *Parser) parseIngestorUseAPI() (*Command, error) {
	p.nextToken() // consume Ingestor

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("ingestor_use_ingestor_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseIngestorUseIngestor() (*Command, error) {
	p.nextToken() // consume Ingestor

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("ingestor_use_ingestor_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseIngestorUseSyncer() (*Command, error) {
	p.nextToken() // consume Syncer

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("ingestor_use_syncer_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseIngestorUseDeepDoc() (*Command, error) {
	p.nextToken() // consume DeepDoc

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("ingestor_use_deepdoc_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseIngestorUseAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	cmd := NewCommand("ingestor_use_admin_server")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

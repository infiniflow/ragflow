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
func (p *Parser) parseSyncerLoginUser() (*Command, error) {
	cmd := NewCommand("syncer_login_user")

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

func (p *Parser) parseSyncerLogout() (*Command, error) {
	cmd := NewCommand("syncer_logout")
	p.nextToken()
	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseSyncerPing() (*Command, error) {
	cmd := NewCommand("syncer_ping_server")
	p.nextToken()
	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// region LIST commands

func (p *Parser) parseSyncerList() (*Command, error) {
	p.nextToken() // consume LIST

	switch p.curToken.Type {
	case TokenAPI:
		return p.parseSyncerListAPIs()
	case TokenIngestor:
		return p.parseSyncerListIngestors()
	case TokenSyncer:
		return p.parseSyncerListSyncers()
	case TokenDeepDoc:
		return p.parseSyncerListDeepDocs()
	default:
		return nil, fmt.Errorf("unknown LIST target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseSyncerListAPIs() (*Command, error) {
	cmd := NewCommand("syncer_list_api_clients")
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

func (p *Parser) parseSyncerListIngestors() (*Command, error) {
	cmd := NewCommand("syncer_list_ingestor_clients")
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

func (p *Parser) parseSyncerListSyncers() (*Command, error) {
	cmd := NewCommand("syncer_list_syncer_clients")
	p.nextToken() // consume SYNCER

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

func (p *Parser) parseSyncerListDeepDocs() (*Command, error) {
	cmd := NewCommand("syncer_list_deepdoc_clients")
	p.nextToken() // consume DEDOC_CLIENTS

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

func (p *Parser) parseSyncerShow() (*Command, error) {
	p.nextToken() // consume SHOW
	switch p.curToken.Type {
	case TokenVersion:
		return p.parseSyncerShowVersion()
	case TokenCurrent:
		return p.parseSyncerShowCurrent()
	case TokenAdmin:
		return p.parseSyncerShowAdmin()
	case TokenAPI:
		return p.parseSyncerShowAPI()
	case TokenIngestor:
		return p.parseSyncerShowIngestor()
	case TokenSyncer:
		return p.parseSyncerShowSyncer()
	case TokenDeepDoc:
		return p.parseSyncerShowDeepDoc()
	case TokenLog:
		return p.parseSyncerShowLogCommand()
	case TokenHardware:
		return p.parseSyncerShowHardware()
	default:
		return nil, fmt.Errorf("unknown SHOW target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseSyncerShowVersion() (*Command, error) {
	p.nextToken() // consume VERSION

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return NewCommand("syncer_show_version"), nil
}

// SHOW CURRENT
func (p *Parser) parseSyncerShowCurrent() (*Command, error) {
	p.nextToken() // consume CURRENT

	cmd := NewCommand("syncer_show_current_server")
	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW ADMIN CLIENT
func (p *Parser) parseSyncerShowAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("syncer_show_admin_client")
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
func (p *Parser) parseSyncerShowAPI() (*Command, error) {
	p.nextToken() // consume API

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("syncer_show_api_client")

		serverName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected API client name: %w", err)
		}
		cmd.Params["api_client_name"] = serverName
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
func (p *Parser) parseSyncerShowIngestor() (*Command, error) {
	p.nextToken() // consume INGESTOR

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("syncer_show_ingestor_client")

		clientName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected Ingestor client name: %w", err)
		}
		cmd.Params["ingestor_client_name"] = clientName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected CLIENT after INGESTOR")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW SYNCER CLIENT <client_name>
func (p *Parser) parseSyncerShowSyncer() (*Command, error) {
	p.nextToken() // consume SYNCER

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("syncer_show_syncer_client")

		clientName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected Syncer client name: %w", err)
		}
		cmd.Params["syncer_client_name"] = clientName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected CLIENT after SYNCER")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW DEEPDOC CLIENT <client_name>
func (p *Parser) parseSyncerShowDeepDoc() (*Command, error) {
	p.nextToken() // consume DEEPDOC

	var cmd *Command
	switch p.curToken.Type {
	case TokenClient:
		p.nextToken()
		cmd = NewCommand("syncer_show_deepdoc_client")

		clientName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected DeepDoc client name: %w", err)
		}
		cmd.Params["deepdoc_client_name"] = clientName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected CLIENT after DEEPDOC")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

func (p *Parser) parseSyncerShowLogCommand() (*Command, error) {
	p.nextToken() // consume LOG

	switch p.curToken.Type {
	case TokenLevel:
		return p.parseSyncerShowLogLevel()
	default:
		return nil, fmt.Errorf("expected LEVEL after LOG")
	}
}

func (p *Parser) parseSyncerShowLogLevel() (*Command, error) {
	p.nextToken() // consume LEVEL

	cmd := NewCommand("syncer_show_log_level")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW HARDWARE
func (p *Parser) parseSyncerShowHardware() (*Command, error) {
	p.nextToken() // consume HARDWARE
	cmd := NewCommand("syncer_show_hardware")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// region SET commands

func (p *Parser) parseSyncerSet() (*Command, error) {
	p.nextToken() // consume SET

	switch p.curToken.Type {
	case TokenLog:
		return p.parseSyncerSetLog()
	default:
		return nil, fmt.Errorf("unknown SET target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseSyncerSetLog() (*Command, error) {
	p.nextToken() // consume LOG

	switch p.curToken.Type {
	case TokenLevel:
		return p.parseSyncerSetLogLevel()
	default:
		return nil, fmt.Errorf("unknown log target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseSyncerSetLogLevel() (*Command, error) {
	p.nextToken() // consume LEVEL

	cmd := NewCommand("syncer_set_log_level")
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

func (p *Parser) parseSyncerUse() (*Command, error) {
	p.nextToken() // consume USE

	switch p.curToken.Type {
	case TokenAPI:
		return p.parseSyncerUseAPI()
	case TokenAdmin:
		return p.parseSyncerUseAdmin()
	case TokenIngestor:
		return p.parseSyncerUseIngestor()
	case TokenSyncer:
		return p.parseSyncerUseSyncer()
	case TokenDeepDoc:
		return p.parseSyncerUseDeepDoc()
	default:
		return nil, fmt.Errorf("expected MODEL or SKILL after USE")
	}
}

func (p *Parser) parseSyncerUseAPI() (*Command, error) {
	p.nextToken() // consume API

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("syncer_use_api_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseSyncerUseIngestor() (*Command, error) {
	p.nextToken() // consume INGESTOR

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("syncer_use_ingestor_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseSyncerUseSyncer() (*Command, error) {
	p.nextToken() // consume SYNCER

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("syncer_use_syncer_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseSyncerUseDeepDoc() (*Command, error) {
	p.nextToken() // consume DEEPDOC

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken()
	cmd := NewCommand("syncer_use_deepdoc_server")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseSyncerUseAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	cmd := NewCommand("syncer_use_admin_server")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseSyncerAddCommands() (*Command, error) {
	p.nextToken() // consume ADD
	switch p.curToken.Type {
	case TokenAdmin:
		return p.parseSyncerAddAdmin()
	case TokenAPI:
		return p.parseSyncerAddAPI()
	case TokenIngestor:
		return p.parseSyncerAddIngestor()
	case TokenSyncer:
		return p.parseSyncerAddSyncer()
	case TokenDeepDoc:
		return p.parseSyncerAddDeepDoc()
	default:
		return nil, fmt.Errorf("unknown ADD target: %s", p.curToken.Value)
	}
}

// syntax: add admin host '127.0.0.1:9333' user 'ccc' password 'ppp'
func (p *Parser) parseSyncerAddAdmin() (*Command, error) {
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

	cmd := NewCommand("syncer_add_admin_client")
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

// syntax: ADD API 'abc' HOST '127.0.0.1:9333';
func (p *Parser) parseSyncerAddAPI() (*Command, error) {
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

	cmd := NewCommand("syncer_add_api_client")
	cmd.Params["server_name"] = serverName
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

// syntax: add ingestor 'abc' host '127.0.0.1:9333' user 'ccc' password 'ppp'
func (p *Parser) parseSyncerAddIngestor() (*Command, error) {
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

	cmd := NewCommand("syncer_add_ingestor_client")
	cmd.Params["server_name"] = serverName
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

// syntax: add syncer 'abc' host '127.0.0.1:9333' user 'ccc' password 'ppp'
func (p *Parser) parseSyncerAddSyncer() (*Command, error) {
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

	cmd := NewCommand("syncer_add_syncer_client")
	cmd.Params["server_name"] = serverName
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

// syntax: add deepdoc 'abc' host '127.0.0.1:9333' user 'ccc' password 'ppp'
func (p *Parser) parseSyncerAddDeepDoc() (*Command, error) {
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

	cmd := NewCommand("syncer_add_deepdoc_client")
	cmd.Params["server_name"] = serverName
	cmd.Params["server_ip"] = ip
	cmd.Params["server_port"] = port

	return cmd, nil
}

func (p *Parser) parseSyncerDeleteCommands() (*Command, error) {
	p.nextToken() // consume DELETE
	switch p.curToken.Type {
	case TokenAdmin:
		return p.parseSyncerDeleteAdmin()
	case TokenAPI:
		return p.parseSyncerDeleteAPI()
	case TokenIngestor:
		return p.parseSyncerDeleteIngestor()
	case TokenSyncer:
		return p.parseSyncerDeleteSyncer()
	case TokenDeepDoc:
		return p.parseSyncerDeleteDeepDoc()
	default:
		return nil, fmt.Errorf("unknown ADD target: %s", p.curToken.Value)
	}
}

// syntax: delete admin server 'abc'
func (p *Parser) parseSyncerDeleteAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	cmd := NewCommand("syncer_delete_admin_client")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// syntax: delete api 'abc'
func (p *Parser) parseSyncerDeleteAPI() (*Command, error) {
	p.nextToken() // consume API

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	cmd := NewCommand("syncer_delete_api_client")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// syntax: delete ingestor 'abc'
func (p *Parser) parseSyncerDeleteIngestor() (*Command, error) {
	p.nextToken() // consume INGESTOR

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	cmd := NewCommand("syncer_delete_ingestor_client")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// syntax: delete syncer 'abc'
func (p *Parser) parseSyncerDeleteSyncer() (*Command, error) {
	p.nextToken() // consume SYNCER

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	cmd := NewCommand("syncer_delete_syncer_client")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// syntax: delete deepdoc 'abc'
func (p *Parser) parseSyncerDeleteDeepDoc() (*Command, error) {
	p.nextToken() // consume DEEPDOC

	serverName, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	p.nextToken() // consume model name

	cmd := NewCommand("syncer_delete_deepdoc_client")
	cmd.Params["server_name"] = serverName

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

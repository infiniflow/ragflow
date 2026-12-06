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
	if p.curToken.Type != TokenUser {
		return nil, fmt.Errorf("expected USER after LOGIN")
	}

	p.nextToken()
	email, err := p.parseQuotedString()
	if err != nil {
		return nil, err
	}
	cmd.Params["email"] = email

	p.nextToken()
	// Optional: PASSWORD 'password'
	if p.curToken.Type == TokenPassword {
		p.nextToken()
		var password string
		password, err = p.parseQuotedString()
		if err != nil {
			return nil, err
		}
		cmd.Params["password"] = password
		p.nextToken()
	}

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
	case TokenIngestors:
		return p.parseSyncerListIngestors()
	case TokenSyncers:
		return p.parseSyncerListSyncers()
	default:
		return nil, fmt.Errorf("unknown LIST target: %s", p.curToken.Value)
	}
}

func (p *Parser) parseSyncerListAPIs() (*Command, error) {
	cmd := NewCommand("syncer_list_api_servers")
	p.nextToken() // consume API

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseSyncerListIngestors() (*Command, error) {
	cmd := NewCommand("syncer_list_ingestor_servers")
	p.nextToken() // consume INGESTOR

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

func (p *Parser) parseSyncerListSyncers() (*Command, error) {
	cmd := NewCommand("syncer_list_syncer_servers")
	p.nextToken() // consume DATASETS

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

// SHOW ADMIN SERVER
func (p *Parser) parseSyncerShowAdmin() (*Command, error) {
	p.nextToken() // consume ADMIN

	var cmd *Command
	switch p.curToken.Type {
	case TokenServer:
		p.nextToken()
		cmd = NewCommand("syncer_show_admin_server")
	default:
		return nil, fmt.Errorf("expected SERVER after ADMIN")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

// SHOW SYNCER SERVER <server_name>
func (p *Parser) parseSyncerShowAPI() (*Command, error) {
	p.nextToken() // consume SYNCER

	var cmd *Command
	switch p.curToken.Type {
	case TokenServer:
		p.nextToken()
		cmd = NewCommand("syncer_show_syncer_server")

		serverName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected Syncer server name: %w", err)
		}
		cmd.Params["syncer_server_name"] = serverName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected SERVER after SYNCER")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW INGESTOR SERVER <server_name>
func (p *Parser) parseSyncerShowIngestor() (*Command, error) {
	p.nextToken() // consume SYNCER

	var cmd *Command
	switch p.curToken.Type {
	case TokenServer:
		p.nextToken()
		cmd = NewCommand("syncer_show_ingestor_server")

		serverName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected Ingestor server name: %w", err)
		}
		cmd.Params["ingestor_server_name"] = serverName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected SERVER after INGESTOR")
	}

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}

	return cmd, nil
}

// SHOW SYNCER SERVER <server_name>
func (p *Parser) parseSyncerShowSyncer() (*Command, error) {
	p.nextToken() // consume SYNCER

	var cmd *Command
	switch p.curToken.Type {
	case TokenServer:
		p.nextToken()
		cmd = NewCommand("syncer_show_syncer_server")

		serverName, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected Syncer server name: %w", err)
		}
		cmd.Params["syncer_server_name"] = serverName
		p.nextToken()

	default:
		return nil, fmt.Errorf("expected SERVER after SYNCER")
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
		return p.parseIngestorSetLogLevel()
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
		return p.parseSyncerUseAPIServer()
	case TokenAdmin:
		return p.parseSyncerUseAdminServer()
	case TokenIngestor:
		return p.parseSyncerUseIngestor()
	case TokenSyncer:
		return p.parseSyncerUseSyncer()
	default:
		return nil, fmt.Errorf("expected MODEL or SKILL after USE")
	}
}

func (p *Parser) parseSyncerUseAPIServer() (*Command, error) {
	p.nextToken() // consume Syncer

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

func (p *Parser) parseSyncerUseIngestor() (*Command, error) {
	p.nextToken() // consume Ingestor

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
	p.nextToken() // consume Syncer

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

func (p *Parser) parseSyncerUseAdminServer() (*Command, error) {
	p.nextToken() // consume ADMIN

	cmd := NewCommand("syncer_use_admin_server")

	// Semicolon is optional
	if p.curToken.Type == TokenSemicolon {
		p.nextToken()
	}
	return cmd, nil
}

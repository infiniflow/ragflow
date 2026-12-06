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
	"strings"
)

func (p *Parser) parseSingleCommand() (*Command, error) {
	switch p.curToken.Type {
	case TokenLS, TokenCat, TokenSearch:
		return p.parseFileSystemCommands()
	case TokenWS:
		return p.parseSingleWorkspaceCommand()
	case TokenLogin:
		return p.parseSingleLoginUser()
	default:
		return nil, fmt.Errorf("unknown command: %s", p.curToken.Value)
	}
}

// parseSingleLoginUser accepts the LOGIN line the help text advertises for the
// default prompt. Without this branch the default prompt answered LOGIN with
// "unknown command", so a user whose rf.yml carries no credentials could never
// authenticate; the command reuses the API-mode parser and only renames the
// type so the single-command dispatch table stays the single entry point.
func (p *Parser) parseSingleLoginUser() (*Command, error) {
	cmd, err := p.parseAPILoginUser()
	if err != nil {
		return nil, err
	}
	cmd.Type = "single_login_user"

	return cmd, nil
}

func (p *Parser) parseSingleWorkspaceCommand() (*Command, error) {
	p.nextToken() // consume WS

	switch p.curToken.Type {
	case TokenList, TokenLS:
		return p.parseSingleListFiles()
	case TokenCat:
		return p.parseSingleCatFile()
	case TokenSearch:
		return p.parseSingleSearch()
	case TokenFind:
		return p.parseSingleFind()
	case TokenUse:
		return p.parseSingleUseWorkspace()
	case TokenNew:
		return p.parseSingleNewWorkspace()
	case TokenDelete:
		return p.parseSingleDeleteWorkspace()
	case TokenSave:
		return p.parseSingleSaveMessage()
	case TokenEOF, TokenSemicolon:
		return p.parseSingleShowCurrentWorkspace()
	default:
		return nil, fmt.Errorf("unknown command: %s", p.curToken.Value)
	}
}

func (p *Parser) parseSingleListFiles() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("single_list_files")
	cmd.Params["command"] = p.original

	return cmd, nil
}

func (p *Parser) parseSingleCatFile() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("single_cat_file")
	cmd.Params["command"] = p.original

	return cmd, nil
}

func (p *Parser) parseSingleSearch() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("single_search")
	cmd.Params["command"] = p.original

	return cmd, nil
}

func (p *Parser) parseSingleFind() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("single_find")
	cmd.Params["command"] = p.original

	return cmd, nil
}

func (p *Parser) parseSingleUseWorkspace() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("single_use_workspace")
	cmd.Params["command"] = p.original

	workspace, err := p.parseName()
	if err != nil {
		return nil, err
	}

	cmd.Params["workspace"] = workspace

	return cmd, nil
}

func (p *Parser) parseSingleNewWorkspace() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("single_new_workspace")
	cmd.Params["command"] = p.original

	newWorkspace, err := p.parseName()
	if err != nil {
		return nil, err
	}

	cmd.Params["new_workspace"] = newWorkspace

	return cmd, nil
}

func (p *Parser) parseSingleDeleteWorkspace() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("single_delete_workspace")
	cmd.Params["command"] = p.original

	workspace, err := p.parseName()
	if err != nil {
		return nil, err
	}

	cmd.Params["workspace"] = workspace

	return cmd, nil
}

func (p *Parser) parseSingleSaveMessage() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("single_save_message")
	cmd.Params["command"] = p.original

	message, err := messageAfterCommandWords(p.original, "ws", "save")
	if err != nil {
		return nil, err
	}
	cmd.Params["message"] = message

	return cmd, nil
}

func messageAfterCommandWords(original string, words ...string) (string, error) {
	rest := original
	for _, word := range words {
		rest = strings.TrimLeft(rest, " \t")
		end := strings.IndexAny(rest, " \t")
		if end < 0 {
			return "", fmt.Errorf("invalid command %q: missing %s", original, word)
		}
		if !strings.EqualFold(rest[:end], word) {
			return "", fmt.Errorf("invalid command %q: expected %s, got %s", original, word, rest[:end])
		}
		rest = rest[end:]
	}

	message := strings.TrimLeft(rest, " \t")
	if message == "" {
		return "", fmt.Errorf("missing message in %q", original)
	}
	return message, nil
}

func (p *Parser) parseSingleShowCurrentWorkspace() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("single_show_current_workspace")
	cmd.Params["command"] = p.original

	return cmd, nil
}

// parseName accepts a reserved word as a name: a workspace may be called "new"
// or "find" even though the lexer now reserves those words for commands.
func (p *Parser) parseName() (string, error) {
	if !isNameToken(p.curToken.Type) {
		return "", fmt.Errorf("expected name, got %s", p.curToken.Value)
	}
	return p.curToken.Value, nil
}

// isNameToken spans every keyword the lexer emits plus identifiers. isKeyword
// stops at TokenPanic, so it misses BY, DATE, GROUP, GROUPS and FEATURES.
func isNameToken(tokenType int) bool {
	return tokenType == TokenIdentifier || (tokenType >= TokenLogin && tokenType <= TokenFeatures)
}

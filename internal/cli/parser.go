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
	"math"
	"strconv"
	"strings"
)

// Parser implements a recursive descent parser for RAGFlow CLI commands
type Parser struct {
	lexer     *Lexer
	curToken  Token
	peekToken Token
	original  string
}

// NewParser creates a new parser
func NewParser(input string) *Parser {
	l := NewLexer(input)
	p := &Parser{lexer: l, original: input}
	// Read two tokens to initialize curToken and peekToken
	p.nextToken()
	p.nextToken()
	return p
}

func (p *Parser) nextToken() {
	p.curToken = p.peekToken
	p.peekToken = p.lexer.NextToken()
}

// Parse parses the input and returns a Command
func (p *Parser) Parse(cliMode CommandLineMode) (*Command, error) {
	if p.curToken.Type == TokenEOF {
		return nil, nil
	}

	// Check for meta commands (backslash commands)
	if p.curToken.Type == TokenIdentifier && strings.HasPrefix(p.curToken.Value, "\\") {
		return p.parseMetaCommand()
	}

	return p.parseCommand(cliMode)
}

func (p *Parser) parseMetaCommand() (*Command, error) {
	cmd := NewCommand("meta")
	cmdName := strings.TrimPrefix(p.curToken.Value, "\\")
	cmd.Params["command"] = strings.ToLower(cmdName)

	// Parse arguments
	var args []string
	p.nextToken()
	for p.curToken.Type != TokenEOF {
		args = append(args, p.curToken.Value)
		p.nextToken()
	}
	cmd.Params["args"] = args

	return cmd, nil
}

func (p *Parser) parseAdminCommand() (*Command, error) {

	switch p.curToken.Type {
	case TokenLogin:
		return p.parseAdminLoginUser()
	case TokenLogout:
		return p.parseAdminLogout()
	case TokenPing:
		return p.parseAdminPingServer()
	case TokenLive:
		return p.parseAdminLiveServer()
	case TokenHealth:
		return p.parseAdminHealthServer()
	case TokenList:
		return p.parseAdminListCommands()
	case TokenShow:
		return p.parseAdminShowCommands()
	case TokenStats:
		return p.parseAdminStatsCommands()
	case TokenCheck:
		return p.parseAdminCheck()
	case TokenCreate:
		return p.parseAdminCreateCommand()
	case TokenDrop:
		return p.parseAdminDropCommands()
	case TokenAlter:
		return p.parseAdminAlterCommands()
	case TokenGrant:
		return p.parseAdminGrantCommands()
	case TokenRevoke:
		return p.parseAdminRevokeCommands()
	case TokenSet:
		return p.parseAdminSetCommand()
	case TokenReset:
		return p.parseAdminResetCommand()
	case TokenBenchmark:
		return p.parseAdminBenchmarkCommand()
	case TokenStart:
		return p.parseAdminStartService()
	case TokenShutdown:
		return p.parseAdminShutdownCommands()
	case TokenRestart:
		return p.parseAdminRestart()
	case TokenMQ:
		return p.parseMessageQueueCommand()
	case TokenRemove:
		return p.parseAdminRemoveCommands()
	case TokenStop:
		return p.parseAdminStopCommands()
	case TokenAdd:
		return p.parseAdminAddCommand()
	case TokenDelete:
		return p.parseAdminDeleteCommands()
	case TokenEnable:
		return p.parseAdminEnableCommand()
	case TokenDisable:
		return p.parseAdminDisableCommand()
	case TokenSave:
		return p.parseAdminSaveCommand()
	case TokenUse:
		return p.parseAdminUseCommand()
	case TokenPurge:
		return p.parseAdminPurgeCommand()
	default:
		return nil, fmt.Errorf("unknown command: %s", p.curToken.Value)
	}
}

func (p *Parser) parseUserCommand() (*Command, error) {

	switch p.curToken.Type {
	case TokenLogin:
		return p.parseAPILoginUser()
	case TokenLogout:
		return p.parseAPILogout()
	case TokenPing:
		return p.parseAPIPingServer()
	case TokenRegister:
		return p.parseAPIRegister()
	case TokenList:
		return p.parseAPIListCommands()
	case TokenShow:
		return p.parseAPIShowCommands()
	case TokenCreate:
		return p.parseAPICreateCommands()
	case TokenDrop:
		return p.parseAPIDropCommands()
	case TokenAdd:
		return p.parseAPIAddCommands()
	case TokenDelete:
		return p.parseAPIDeleteCommands()
	case TokenAlter:
		return p.parseAPIAlterCommands()
	case TokenSet:
		return p.parseAPISetCommands()
	case TokenReset:
		return p.parseAPIResetCommands()
	case TokenImport:
		return p.parseAPIImport()
	case TokenRetrieve:
		return p.parseAPIRetrieve()
	case TokenParse:
		return p.parseParseCommands()
	case TokenBenchmark:
		return p.parseBenchmarkCommand()
	case TokenEnable:
		return p.parseAPIEnable()
	case TokenDisable:
		return p.parseAPIDisable()
	case TokenChat:
		return p.parseAPIChat()
	case TokenStream:
		return p.parseAPIStream()
	case TokenThink:
		return p.parseAPIThink()
	case TokenEmbed:
		return p.parseAPIEmbed()
	case TokenRerank:
		return p.parseAPIRerank()
	case TokenASR:
		return p.parseAPIASR()
	case TokenTTS:
		return p.parseAPITTS()
	case TokenOCR:
		return p.parseAPIOCR()
	case TokenCheck:
		return p.parseAPICheck()
	case TokenStart:
		return p.parseUserStartIngestion()
	case TokenStop:
		return p.parseUserStopIngestion()
	case TokenSave:
		return p.parseAPISave()
	case TokenUse:
		return p.parseAPIUseCommands()
	case TokenUpdate:
		return p.parseDevUpdateCommand()
	case TokenRemove:
		return p.parseAPIRemove()
	case TokenGet:
		return p.parseDevGetCommand()
	case TokenExplain:
		return p.parseDevExplain()
	case TokenChunk:
		return p.parseDevChunk(false)
	case TokenOpenaiChat:
		return p.parseOpenaiChat()
	case TokenLS, TokenCat, TokenSearch:
		// For context engine
		return p.parseFileSystemCommands()
	case TokenResync:
		return p.parseAPIResyncDataset()
	default:
		return p.parseEEUserCommand()
	}
}

func (p *Parser) parseIngestorCommand() (*Command, error) {

	switch p.curToken.Type {
	case TokenLogin:
		return p.parseIngestorLoginUser()
	case TokenLogout:
		return p.parseIngestorLogout()
	case TokenPing:
		return p.parseIngestorPingServer()
	case TokenList:
		return p.parseIngestorListCommands()
	case TokenShow:
		return p.parseIngestorShowCommands()
	case TokenSet:
		return p.parseIngestorSetCommands()
	case TokenUse:
		return p.parseIngestorUse()
	default:
		return nil, fmt.Errorf("unknown command: %s", p.curToken.Value)
	}
}

func (p *Parser) parseSyncerCommand() (*Command, error) {

	switch p.curToken.Type {
	case TokenLogin:
		return p.parseSyncerLoginUser()
	case TokenLogout:
		return p.parseSyncerLogout()
	case TokenPing:
		return p.parseSyncerPing()
	case TokenList:
		return p.parseSyncerList()
	case TokenShow:
		return p.parseSyncerShow()
	case TokenSet:
		return p.parseSyncerSet()
	case TokenUse:
		return p.parseSyncerUse()
	case TokenAdd:
		return p.parseSyncerAddCommands()
	case TokenDelete:
		return p.parseSyncerDeleteCommands()
	default:
		return nil, fmt.Errorf("unknown command: %s", p.curToken.Value)
	}
}

func (p *Parser) parseDeepDocCommand() (*Command, error) {

	switch p.curToken.Type {
	case TokenPing:
		return p.parseDeepDocPingServer()
	case TokenList:
		return p.parseDeepDocListCommands()
	case TokenShow:
		return p.parseDeepDocShowCommands()
	case TokenSet:
		return p.parseDeepDocSetCommands()
	case TokenUse:
		return p.parseDeepDocUseCommands()
	case TokenAdd:
		return p.parseDeepDocAddCommand()
	case TokenDelete:
		return p.parseDeepDocDeleteCommands()
	case TokenRemove:
		return p.parseDeepDocRemoveWorker()
	case TokenLoad:
		return p.parseDeepDocLoadModel()
	case TokenUnload:
		return p.parseDeepDocUnloadModel()
	case TokenInfer:
		return p.parseDeepDocInfer()
	case TokenStart:
		return p.parseDeepDocStartService()
	case TokenStop:
		return p.parseDeepDocStopService()
	default:
		return nil, fmt.Errorf("unknown command: %s", p.curToken.Value)
	}
}

func (p *Parser) parseCommand(cliMode CommandLineMode) (*Command, error) {
	if p.curToken.Type != TokenIdentifier && !isKeyword(p.curToken.Type) {
		return nil, fmt.Errorf("expected command, got %s", p.curToken.Value)
	}

	switch cliMode {
	case AdminMode:
		return p.parseAdminCommand()
	case APIMode:
		return p.parseUserCommand()
	case IngestorMode:
		return p.parseIngestorCommand()
	case SyncerMode:
		return p.parseSyncerCommand()
	case DeepDocMode:
		return p.parseDeepDocCommand()
	case CommandMode:
		return p.parseSingleCommand()
	default:
		return nil, fmt.Errorf("unknown mode: %s", cliMode)
	}
}

func (p *Parser) expectPeek(tokenType int) error {
	if p.peekToken.Type != tokenType {
		return fmt.Errorf("expected %s, got %s", tokenTypeToString(tokenType), p.peekToken.Value)
	}
	p.nextToken()
	return nil
}

func (p *Parser) expectSemicolon() error {
	if p.curToken.Type == TokenSemicolon {
		return nil
	}
	if p.peekToken.Type == TokenSemicolon {
		p.nextToken()
		return nil
	}
	return fmt.Errorf("expected semicolon")
}

func isKeyword(tokenType int) bool {
	return tokenType >= TokenLogin && tokenType <= TokenPanic
}

// isBareWord reports whether the token may stand alone where a bare word is
// accepted, such as a name or an unquoted one-word question. isKeyword stops at
// TokenPanic, so it misses BY, DATE, GROUP, GROUPS, FEATURES and DEPLOY, which
// the lexer emits after that boundary.
func isBareWord(tokenType int) bool {
	return tokenType == TokenIdentifier || (tokenType >= TokenLogin && tokenType <= TokenDeploy)
}

// isCECommand checks if the given string is a Filesystem command
func isCECommand(s string) bool {
	upper := strings.ToUpper(s)
	switch upper {
	case "LS", "LIST", "SEARCH":
		return true
	}
	return false
}

// Helper functions for parsing
func (p *Parser) parseQuotedString() (string, error) {
	if p.curToken.Type != TokenQuotedString {
		return "", fmt.Errorf("expected quoted string, got %s", p.curToken.Value)
	}
	return p.curToken.Value, nil
}

func (p *Parser) parseIdentifier() (string, error) {
	if p.curToken.Type != TokenIdentifier {
		return "", fmt.Errorf("expected identifier, got %s", p.curToken.Value)
	}
	return p.curToken.Value, nil
}

func (p *Parser) parseVariableValue() (string, error) {
	switch p.curToken.Type {
	case TokenIdentifier, TokenQuotedString, TokenInteger, TokenFloat:
		return p.curToken.Value, nil
	default:
		return "", fmt.Errorf("expected variable value, got %s", p.curToken.Value)
	}
}

func (p *Parser) parseNumber() (int, error) {
	if p.curToken.Type != TokenInteger {
		return 0, fmt.Errorf("expected number, got %s", p.curToken.Value)
	}
	return strconv.Atoi(p.curToken.Value)
}

func (p *Parser) parseFloat() (float64, error) {
	// Accept either TokenInteger or TokenFloat so that literals like
	// `0.3` (which the lexer tags as TokenFloat) and `10` (TokenInteger)
	// both parse cleanly.
	if p.curToken.Type != TokenInteger && p.curToken.Type != TokenFloat {
		return math.NaN(), fmt.Errorf("expected number, got %s", p.curToken.Value)
	}
	result, err := strconv.ParseFloat(p.curToken.Value, 64)
	if err != nil {
		return math.NaN(), err
	}

	return result, nil
}

// parseQuotedStringList consumes a bracket-delimited list of quoted strings:
//
//	[ 'a', 'b', 'c' ]
//
// Empty list [] is allowed. The cursor must be positioned on '[' when called;
// on return, the cursor is positioned just past the closing ']'.
func (p *Parser) parseQuotedStringList() ([]string, error) {
	if p.curToken.Type != TokenLBracket {
		return nil, fmt.Errorf("expected '[', got %s", p.curToken.Value)
	}
	p.nextToken() // skip '['

	// Always return a non-nil slice so callers (and json.Marshal) see []
	// instead of null for the empty-list case.
	list := make([]string, 0)
	// Allow empty list []
	if p.curToken.Type == TokenRBracket {
		p.nextToken() // skip ']'
		return list, nil
	}

	for {
		s, err := p.parseQuotedString()
		if err != nil {
			return nil, fmt.Errorf("expected quoted string in list: %w", err)
		}
		list = append(list, s)
		p.nextToken() // step past the closing quote

		if p.curToken.Type == TokenComma {
			p.nextToken() // step past ','
			continue
		}
		if p.curToken.Type == TokenRBracket {
			p.nextToken() // step past ']'
			return list, nil
		}
		return nil, fmt.Errorf("expected ',' or ']' in list, got %s", p.curToken.Value)
	}
}

func tokenTypeToString(t int) string {
	switch t {
	case TokenEOF:
		return "end of input"
	case TokenIdentifier:
		return "identifier"
	case TokenInteger:
		return "integer"
	case TokenFloat:
		return "float"
	case TokenQuotedString:
		return "quoted string"
	case TokenLBracket:
		return "'['"
	case TokenRBracket:
		return "']'"
	case TokenComma:
		return "','"
	case TokenSemicolon:
		return "';'"
	}
	return fmt.Sprintf("token(%d)", t)
}

func (p *Parser) parseFileSystemCommands() (*Command, error) {
	p.nextToken() // consume COMMAND

	cmd := NewCommand("file_system_command")
	cmd.Params["command"] = p.original

	return cmd, nil
}

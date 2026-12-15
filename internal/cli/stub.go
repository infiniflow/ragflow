// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
// Licensed under the Apache License, Version 2.0.

//go:build !ee

package cli

import "fmt"

func eeUserHelp() string { return "" }

func (p *Parser) parseEEUserCommand() (*Command, error) {
	return nil, fmt.Errorf("unknown command: %s", p.curToken.Value)
}

func (c *CLI) executeEEUserCommand(_ int, cmd *Command) (ResponseIf, error) {
	return nil, fmt.Errorf("command '%s' would be executed with API", cmd.Type)
}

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

//go:build !ee

package main

import (
	"context"

	"github.com/alecthomas/kingpin/v2"

	"ragflow/internal/common"
	"ragflow/internal/server/bootstrap"
)

func registerEEFlags(_ *kingpin.Application, _ *bootstrap.ServerArgs) func() error {
	return func() error { return nil }
}

func editionServerModes() []string                                 { return nil }
func editionServerType(string) (common.ServerType, bool)           { return common.ServerTypeUnknown, false }
func editionResolveServerName(string, *string, int) (string, bool) { return "", false }
func runEditionMode(context.Context, context.CancelFunc, string, common.ServerType, *bootstrap.ServerArgs) (bool, error) {
	return false, nil
}

func printEEHelp() {}

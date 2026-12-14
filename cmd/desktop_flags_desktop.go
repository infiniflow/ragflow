//go:build desktop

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

package main

import (
	"fmt"
	"os"

	"github.com/alecthomas/kingpin/v2"

	"ragflow/internal/server/bootstrap"
)

// registerDesktopSettingsFlag adds --settings-file in the desktop build only:
// the deployed server has no working directory to point at, so its --help must
// not mention one.
func registerDesktopSettingsFlag(app *kingpin.Application, args *bootstrap.ServerArgs) {
	args.DesktopSettingsFile = app.Flag("settings-file",
		"Desktop settings file naming the working directory (desktop build only)").String()
}

func printDesktopSettingsFlagHelp() {
	fmt.Fprintln(os.Stderr, "  --settings-file string\tDesktop settings file naming the working directory")
}

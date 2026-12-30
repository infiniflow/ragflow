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

//go:build !desktop

package desktop

import (
	"context"
	"fmt"

	"github.com/alecthomas/kingpin/v2"

	"ragflow/internal/server/bootstrap"
)

// StartDesktopBackends is a no-op in the server build: every backend is a
// service the operator configured, so nothing starts here. The returned stop
// function is never nil, matching the desktop build so main() can defer it
// unconditionally.
func StartDesktopBackends(context.Context, *bootstrap.ServerArgs) (func(), error) {
	return func() {}, nil
}

// StartUIServer rejects --ui: the server build carries no frontend bundle and no
// window to show it in.
func StartUIServer(_ context.Context, arguments *bootstrap.ServerArgs) error {
	if arguments.UI != nil && *arguments.UI {
		return fmt.Errorf("--ui needs the desktop build: build with -tags desktop")
	}
	return nil
}

// RegisterSettingsFlag is a no-op here: a server has no working directory to
// choose, so the flag does not exist in its --help.
func RegisterSettingsFlag(*kingpin.Application, *bootstrap.ServerArgs) {}

func PrintSettingsFlagHelp() {}

// SetDesktopShutdownCancel is a no-op on the server build: server shutdown is
// driven by its own signal and admin lifecycle, not a desktop endpoint.
func SetDesktopShutdownCancel(context.CancelFunc) {}

// ReportDesktopStartupError is a no-op on the server build.
func ReportDesktopStartupError(*bootstrap.ServerArgs, error) {}

// RemoveOwnDaemonRuntime is a no-op on the server build: servers do not publish
// a desktop daemon runtime file.
func RemoveOwnDaemonRuntime() {}

// EnsureLocalSourceTables is a no-op on the server build.
func EnsureLocalSourceTables(context.Context) error { return nil }

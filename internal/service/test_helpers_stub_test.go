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

package service

import "testing"

// grantServiceTestResource grants nothing: the community edition has no
// per-resource permission table to seed. It lives here, behind !ee, because
// the enterprise repository defines the same helper for its build.
func grantServiceTestResource(_ *testing.T, _ string, _ string, _ string, _ string, _ int32) {
}

func serviceTestShareEnabled() bool { return false }

func revokeServiceTestResource(_ *testing.T, _ string, _ string, _ string, _ string) {}

// permissionChangeLogTestModels adds no tables: the community edition has no
// permission audit log. It lives here for the same reason as the helper above.
func permissionChangeLogTestModels() []interface{} { return nil }

// The community build has no workspace commit tables, so the shared user
// deletion test has nothing to migrate, insert or assert for them.
func fileCommitTestModels() []interface{} { return nil }

func insertFileCommitFixtures(_ *testing.T, _ func(string, ...interface{})) {}

func fileCommitCleanupGone() [][2]string { return nil }

func fileCommitCleanupKept() [][2]string { return nil }

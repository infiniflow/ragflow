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

//go:build desktop

// Package capability reports which features the running build exposes.
//
// The desktop build owns the disk it indexes, so it can offer the local-folder
// source. The deployed build cannot: its parse workers may run anywhere, and a
// path that exists on one host does not exist on another. The flag is a build
// constant rather than a runtime setting so the server binary never even links
// the filesystem connector.
package capability

// LocalFileSource reports whether a dataset may be created against a local
// folder on this host.
const LocalFileSource = true

// Desktop reports that this binary is the desktop build: the settings page
// offers the working directory only when it is set.
const Desktop = true

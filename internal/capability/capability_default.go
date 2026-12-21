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

// Package capability reports which features the running build exposes.
package capability

// LocalFileSource reports whether a dataset may be created against a local
// folder on this host. The deployed build says no: its parse workers may run
// on another host, where the path does not exist.
const LocalFileSource = false

// Desktop is false here: a deployed server has no working directory to pick.
const Desktop = false

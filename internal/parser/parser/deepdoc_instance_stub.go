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

package parser

import deepdoctype "ragflow/internal/deepdoc/parser/type"

func init() {
	// This build does not route DeepDoc instances to remote URLs.
	// A persisted instance reference (e.g. from a configuration imported from
	// another deployment) is ignored so behavior stays in-memory-only — the
	// historical default. No remote client, license, or startup URL is read.
	deepDocInstanceResolver = func(string) (deepdoctype.OCRAnalyzer, error) {
		return deepDocAnalyzerFromEnv()
	}
}

func rejectExplicitDeepDocInstanceWithoutResolver() bool { return false }

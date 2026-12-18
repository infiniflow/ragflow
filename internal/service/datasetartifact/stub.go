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

package datasetartifact

import "context"

// additionalDatasetStructureKinds is empty without the extended structure kinds:
// a dataset structure request only resolves the kinds the community palette holds.
var additionalDatasetStructureKinds map[string]string

// Document graph editing is only available in the enterprise edition.
func documentGraphEditVersion(_ context.Context, _, _ string) (int64, error) {
	return 0, nil
}

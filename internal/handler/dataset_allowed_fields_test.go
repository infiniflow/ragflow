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

package handler

import "testing"

// RED: dataset create must accept pipeline_version_id so a specific (non-latest)
// canvas version can be pinned at bind time (design section 5 C2).
func TestDatasetCreateAllowsPipelineVersionID(t *testing.T) {
	if !createDatasetAllowedFields["pipeline_version_id"] {
		t.Fatalf("createDatasetAllowedFields must include pipeline_version_id; otherwise binding a pinned version is rejected as 'extra input'")
	}
}

// RED: dataset update must accept pipeline_version_id so an existing dataset can
// be re-bound to a different version (design section 5 C3 / sticky-snapshot switch).
func TestDatasetUpdateAllowsPipelineVersionID(t *testing.T) {
	if !updateDatasetAllowedFields["pipeline_version_id"] {
		t.Fatalf("updateDatasetAllowedFields must include pipeline_version_id; otherwise version re-bind is rejected as 'extra input'")
	}
}

// Adversarial: the whitelist must still reject genuinely unknown fields, proving
// the fix is a targeted allow-list addition and not a blanket "allow everything".
func TestDatasetAllowsStorageProfile(t *testing.T) {
	if !createDatasetAllowedFields["storage_profile"] {
		t.Fatalf("createDatasetAllowedFields must include storage_profile")
	}
	if !updateDatasetAllowedFields["storage_profile"] {
		t.Fatalf("updateDatasetAllowedFields must include storage_profile")
	}
	if !createDatasetAllowedFields["resource_group"] {
		t.Fatalf("createDatasetAllowedFields must include resource_group")
	}
	if !updateDatasetAllowedFields["resource_group"] {
		t.Fatalf("updateDatasetAllowedFields must include resource_group")
	}
}

func TestDatasetAllowedFieldsRejectUnknownField(t *testing.T) {
	if createDatasetAllowedFields["__bogus_field__"] {
		t.Fatalf("createDatasetAllowedFields must not accept unknown fields")
	}
	if updateDatasetAllowedFields["__bogus_field__"] {
		t.Fatalf("updateDatasetAllowedFields must not accept unknown fields")
	}
}

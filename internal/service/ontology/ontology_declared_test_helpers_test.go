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

package service

// ontologyTestConfig builds the template config shape
// datasetartifact.ParseDeclaredOntology reads. It is the service-side twin of the
// helper in the datasetartifact tests: the retrieval layer consumes the exported
// view, so its fixtures are built from the same declared shape.
func ontologyTestConfig(classes, properties []map[string]interface{}) map[string]interface{} {
	fields := make([]interface{}, 0, len(classes))
	for _, c := range classes {
		fields = append(fields, c)
	}
	propFields := make([]interface{}, 0, len(properties))
	for _, p := range properties {
		propFields = append(propFields, p)
	}
	return map[string]interface{}{
		"entity":   map[string]interface{}{"fields": fields},
		"relation": map[string]interface{}{"fields": propFields},
	}
}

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

package dao

import (
	"context"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
)

// A server started without --migrate only converges the tables in
// autoMigrateModels, so a table missing from that list is not "the migration has
// not run yet": it is Error 1146 on the request path. dataset_model_ref is
// written by every dataset create and update, which is how a plain --api start
// used to fail; the ontology tables are on the same request path (a binding is
// saved by the operator API, an insight is written when a compile finishes, a
// dismissal is written when the workspace is opened), so they belong to the same
// guarantee.
func TestAutoMigrateModelsCoversRuntimeWrittenTables(t *testing.T) {
	models := []interface{}{
		&entity.DatasetModelRef{},
		&entity.CompilationTemplate{},
		&entity.CompilationTemplateGroup{},
		&entity.CompilationTemplateVersion{},
		&entity.KnowledgeCompileDataset{},
		&entity.OntologyActionBinding{},
		&entity.OntologyActionExecution{},
		&entity.OntologyActionContractEdit{},
		&entity.OntologyInsight{},
		&entity.OntologyDriftDismissal{},
	}

	covered := make(map[string]bool)
	for _, model := range autoMigrateModels() {
		covered[fmt.Sprintf("%T", model)] = true
	}
	for _, model := range models {
		if !covered[fmt.Sprintf("%T", model)] {
			t.Errorf("%T is not in autoMigrateModels, so a server started without --migrate never creates it", model)
		}
	}

	// Membership alone would pass for a model whose definition GORM cannot
	// converge, which shows up as a failing startup instead of a failing test.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	for _, model := range models {
		if err = autoMigrateSafely(context.Background(), db, model); err != nil {
			t.Errorf("autoMigrateSafely(%T): %v", model, err)
			continue
		}
		if !db.Migrator().HasTable(model) {
			t.Errorf("%T has no table after autoMigrateSafely", model)
		}
	}
}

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

package document

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

// documentVersionChange describes one document in a dataset version's change
// set. The name is captured here, at write time, because a deleted document has
// no row left for the versions page to read a name from later.
func documentVersionChange(action string, doc *entity.Document) entity.DatasetVersionChange {
	change := entity.DatasetVersionChange{
		Entity: entity.DatasetVersionChangeEntityDocument,
		Action: action,
	}
	if doc == nil {
		return change
	}
	name := ""
	if doc.Name != nil {
		name = *doc.Name
	}
	change.DocID = doc.ID
	change.Name = name
	return change
}

// documentVersionChanges turns a set of document ids and their names into add or
// delete entries, for the paths that only keep the ids.
func documentVersionChanges(action string, names map[string]string) []entity.DatasetVersionChange {
	if len(names) == 0 {
		return nil
	}
	changes := make([]entity.DatasetVersionChange, 0, len(names))
	for docID, name := range names {
		changes = append(changes, entity.DatasetVersionChange{
			Entity: entity.DatasetVersionChangeEntityDocument,
			Action: action,
			DocID:  docID,
			Name:   name,
		})
	}
	return changes
}

// documentNamesByID reads the display names a change set carries. Every id
// answers, with an empty name when the row is gone or the lookup failed: an
// entry without a name still says which document moved, while a dropped entry
// says nothing at all.
//
// db is the connection the read goes through. A caller that already holds a
// transaction has to pass it: a second connection cannot see the transaction's
// writes, and under SQLite's shared cache it waits on the lock that caller is
// holding.
func documentNamesByID(ctx context.Context, db *gorm.DB, ids []string) map[string]string {
	if len(ids) == 0 {
		return nil
	}
	names := make(map[string]string, len(ids))
	for _, id := range ids {
		names[id] = ""
	}
	if db == nil {
		return names
	}
	var docs []entity.Document
	if err := db.WithContext(ctx).
		Select("id", "name").
		Where("id IN ?", ids).
		Find(&docs).Error; err != nil {
		return names
	}
	for _, doc := range docs {
		if doc.Name != nil {
			names[doc.ID] = *doc.Name
		}
	}
	return names
}

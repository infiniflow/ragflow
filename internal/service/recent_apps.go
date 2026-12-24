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

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"ragflow/internal/entity"
	"ragflow/internal/permission"

	"gorm.io/gorm"
)

type RecentApp struct {
	ID          string  `json:"id"`
	Type        string  `json:"type"`
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Avatar      *string `json:"avatar,omitempty"`
	UpdateTime  int64   `json:"update_time"`
}

// ListRecentApps returns up to ten readable apps ordered by last modification.
func ListRecentApps(ctx context.Context, db *gorm.DB) ([]RecentApp, error) {
	const limit = 10
	const appTime = "COALESCE(update_time, create_time, 0)"
	type rankedApp struct {
		RecentApp
		AppTime int64
	}

	checker := permission.NewDatabaseChecker(db)
	base := db.WithContext(ctx)
	active := func(model any) *gorm.DB {
		return base.Model(model).Where("status = ?", entity.StatusValid)
	}
	// columns selects the card fields under their RecentApp names; chat stores
	// its avatar as icon and canvas stores its name as title.
	sources := []struct {
		appType string
		kind    permission.ResourceKind
		query   *gorm.DB
		columns string
	}{
		{"dataset", permission.ResourceKindDataset, active(&entity.Knowledgebase{}), "id, name, description, avatar"},
		{"memory", permission.ResourceKindMemory, base.Model(&entity.Memory{}), "id, name, description, avatar"},
		{"chat", permission.ResourceKindChat, active(&entity.Chat{}), "id, name, description, icon AS avatar"},
		{"search", permission.ResourceKindSearchApp, active(&entity.Search{}), "id, name, description, avatar"},
		{"agent", permission.ResourceKindCanvas, base.Model(&entity.UserCanvas{}).Where("canvas_category = ?", "agent_canvas"), "id, title AS name, description, avatar"},
	}

	// An app outside its type's top ten cannot make the combined top ten.
	ranked := make([]rankedApp, 0, limit*len(sources))
	for _, source := range sources {
		scope, err := checker.QueryScope(ctx, permission.ScopeQuery{Kind: source.kind, Operation: permission.OperationRead})
		if err != nil {
			return nil, fmt.Errorf("scope recent %s apps: %w", source.appType, err)
		}
		var apps []rankedApp
		if err := scope.Apply(source.query).Select(source.columns + ", " + appTime + " AS app_time").
			Order("app_time DESC, id ASC").Limit(limit).Find(&apps).Error; err != nil {
			return nil, fmt.Errorf("list recent %s apps: %w", source.appType, err)
		}
		for _, app := range apps {
			app.Type = source.appType
			app.UpdateTime = app.AppTime
			ranked = append(ranked, app)
		}
	}
	slices.SortFunc(ranked, func(a, b rankedApp) int {
		return cmp.Or(cmp.Compare(b.AppTime, a.AppTime), cmp.Compare(a.Type, b.Type), cmp.Compare(a.ID, b.ID))
	})
	apps := make([]RecentApp, min(limit, len(ranked)))
	for i := range apps {
		apps[i] = ranked[i].RecentApp
	}
	return apps, nil
}

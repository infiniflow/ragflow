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
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
)

func TestListAllModelsPagination(t *testing.T) {
	catalog, err := dao.GetModelProviderManager().ListAllModels()
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog) <= common.MaxPageSize {
		t.Fatalf("catalog has %d models, need more than a page", len(catalog))
	}
	svc := &ModelProviderService{}
	for _, tt := range []struct {
		name             string
		page, size, want int
	}{
		{"first", 1, 100, 100},
		{"last", (len(catalog) + 99) / 100, 100, (len(catalog)-1)%100 + 1},
		{"past end", len(catalog) + 1, 100, 0},
		{"default size", 1, common.DefaultPageSize, common.DefaultPageSize},
	} {
		t.Run(tt.name, func(t *testing.T) {
			models, err := svc.ListAllModels(tt.page, tt.size)
			if err != nil || len(models) != tt.want {
				t.Fatalf("count/error = %d/%v, want %d/nil", len(models), err, tt.want)
			}
		})
	}
}

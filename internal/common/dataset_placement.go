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

package common

import (
	"context"
	"maps"
	"strings"
)

type datasetPlacementKey struct{}

// WithDatasetPlacement fixes the resource group that operations on ctx use for
// datasetID. Other requests keep reading the dataset's current placement.
func WithDatasetPlacement(ctx context.Context, datasetID, group string) context.Context {
	return WithDatasetPlacements(ctx, map[string]string{datasetID: group})
}

// WithDatasetPlacements fixes the resource groups that operations on ctx use
// for each dataset in placements.
func WithDatasetPlacements(ctx context.Context, placements map[string]string) context.Context {
	if len(placements) == 0 {
		return ctx
	}
	current, _ := ctx.Value(datasetPlacementKey{}).(map[string]string)
	next := make(map[string]string, len(current)+len(placements))
	maps.Copy(next, current)
	for id, group := range placements {
		if id = strings.TrimSpace(id); id != "" {
			next[id] = strings.TrimSpace(group)
		}
	}
	return context.WithValue(ctx, datasetPlacementKey{}, next)
}

// DatasetPlacement returns the resource group fixed on ctx for datasetID.
func DatasetPlacement(ctx context.Context, datasetID string) (string, bool) {
	if ctx == nil {
		return "", false
	}
	placements, _ := ctx.Value(datasetPlacementKey{}).(map[string]string)
	group, ok := placements[strings.TrimSpace(datasetID)]
	return group, ok
}

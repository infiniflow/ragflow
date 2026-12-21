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

package datasetartifact

import (
	"context"
	"fmt"

	"ragflow/internal/engine/types"
	"ragflow/internal/service/nav"
)

// CompilationPresence reports, per artifacts view, whether the caller can read
// at least one compiled row. Keys are the semantic kinds the frontend maps to
// its view modes: wiki, tree, graph, mindmap, plus any enterprise structure
// kinds registered through additionalDatasetStructureKinds.
//
// The probes deliberately match the read paths they summarize: wiki reuses
// HasWikiWithSourceAccess, structure kinds group entity rows by source_doc_ids
// and apply the same canAccess callback as the list/structure handlers, and
// navigation uses the same root-cluster count the nav view displays.
func (s *DatasetArtifactService) CompilationPresence(ctx context.Context, tenantID, datasetID string, canAccess func([][]string) ([]bool, error)) (map[string]bool, error) {
	presence := map[string]bool{
		"wiki":     false,
		"tree":     false,
		"graph":    false,
		"mindmap":  false,
		"ontology": false,
	}
	for kind := range additionalDatasetStructureKinds {
		presence[kind] = false
	}

	hasWiki, err := s.HasWikiWithSourceAccess(ctx, tenantID, datasetID, canAccess)
	if err != nil {
		return nil, err
	}
	presence["wiki"] = hasWiki

	hasNavigation, err := s.HasNavigation(ctx, tenantID, datasetID)
	if err != nil {
		return nil, err
	}
	presence["tree"] = hasNavigation

	presence["graph"], err = s.hasDatasetStructureWithSourceAccess(ctx, tenantID, datasetID, "graph", canAccess)
	if err != nil {
		return nil, err
	}
	presence["mindmap"], err = s.hasDatasetStructureWithSourceAccess(ctx, tenantID, datasetID, "mind_map", canAccess)
	if err != nil {
		return nil, err
	}
	presence["ontology"], err = s.hasDatasetStructureWithSourceAccess(ctx, tenantID, datasetID, "ontology", canAccess)
	if err != nil {
		return nil, err
	}
	for kind := range additionalDatasetStructureKinds {
		presence[kind], err = s.hasDatasetStructureWithSourceAccess(ctx, tenantID, datasetID, kind, canAccess)
		if err != nil {
			return nil, err
		}
	}
	return presence, nil
}

// HasNavigation reports whether the dataset has any dataset-navigation row. The
// nav view renders root clusters, so their count is the same signal the view
// uses to decide between the tree and its empty state.
//
// Nav rows are written with available_int=0 and the concrete NavService
// handles that itself, so this probe stays behind the service instead of
// issuing a raw chunk search.
func (s *DatasetArtifactService) HasNavigation(ctx context.Context, tenantID, datasetID string) (bool, error) {
	ns := nav.GetNavService()
	if ns == nil {
		return false, fmt.Errorf("datasetnav: NavService not initialized (SetNavService must be called at bootstrap)")
	}
	_, total, err := ns.ListClusters(ctx, tenantID, datasetID, "", 0, 1)
	if err != nil {
		return false, err
	}
	return total > 0, nil
}

// hasDatasetStructureWithSourceAccess reports whether at least one dataset-scope
// entity row of the given kind has a readable source group. It mirrors
// GetDatasetStructure's entity filter and lets an unrestricted caller stop at
// the first row.
func (s *DatasetArtifactService) hasDatasetStructureWithSourceAccess(ctx context.Context, tenantID, datasetID, kind string, canAccess func([][]string) ([]bool, error)) (bool, error) {
	resolved := resolveDatasetStructureKind(kind)
	if resolved == "" || !datasetStructureSupported() {
		return false, nil
	}
	req := types.ChunkGroupRequest{
		IndexName: WikiIndexName(tenantID),
		DatasetID: datasetID,
		Fields:    []string{"source_doc_ids"},
		Filter: map[string]any{
			"knowledge_graph_kwd": []string{"entity"},
			"scope_kwd":           []string{"dataset"},
			"compile_kwd":         []string{types.CanonicalCompilationKind(resolved)},
		},
	}
	return s.hasReadableSourceGroup(ctx, req, canAccess)
}

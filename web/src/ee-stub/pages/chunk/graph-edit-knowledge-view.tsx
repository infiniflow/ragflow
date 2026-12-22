/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { type SelectWithSearchFlagOptionType } from '@/components/originui/select-with-search';
import { KnowledgeGraphView } from '@/components/structure-graph/knowledge-graph-view';
import type {
  ClickableEdge,
  ClickableNode,
} from '@/components/structure-graph/representation-renderer';
import type { IStructureGraphTemplate } from '@/interfaces/database/document-structure';

type GraphEditKnowledgeViewProps = {
  template?: IStructureGraphTemplate;
  entityOptions: SelectWithSearchFlagOptionType[];
  searchValue: string;
  highlightNodeId: string | null;
  totalEntities?: number;
  returnedEntities?: number;
  onSelectEntity: (name: string) => void;
  onSearch: (keywords: string) => void;
  onNodeClick?: (node: ClickableNode) => void;
  /** Relation click callback used to filter related chunks. */
  onEdgeClick?: (edge: ClickableEdge) => void;
  canEditDocument?: boolean;
  datasetId?: string;
  documentId?: string;
};

// Community edition: graph artifacts are read-only, so the per-file graph view
// renders the plain knowledge graph without the edit mode.
export function GraphEditKnowledgeView({
  template,
  entityOptions,
  searchValue,
  highlightNodeId,
  totalEntities,
  returnedEntities,
  onSelectEntity,
  onSearch,
  onNodeClick,
  onEdgeClick,
}: GraphEditKnowledgeViewProps) {
  return (
    <KnowledgeGraphView
      template={template}
      entityOptions={entityOptions}
      searchValue={searchValue}
      highlightNodeId={highlightNodeId}
      totalEntities={totalEntities}
      returnedEntities={returnedEntities}
      onSelectEntity={onSelectEntity}
      onSearch={onSearch}
      onNodeClick={onNodeClick}
      onEdgeClick={onEdgeClick}
    />
  );
}

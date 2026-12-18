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
import type { IStructureGraphTemplate } from '@/interfaces/database/document-structure';

type GraphDetailContentProps = {
  template?: IStructureGraphTemplate;
  entityOptions: SelectWithSearchFlagOptionType[];
  searchValue: string;
  highlightNodeId: string | null;
  totalEntities?: number;
  returnedEntities?: number;
  onSelectEntity: (name: string) => void;
  onSearch: (keywords: string) => void;
};

// Community edition: graph artifacts are read-only, so this renders the plain
// knowledge graph view without the editing drawer or commit flow.
export function GraphDetailContent({
  template,
  entityOptions,
  searchValue,
  highlightNodeId,
  totalEntities,
  returnedEntities,
  onSelectEntity,
  onSearch,
}: GraphDetailContentProps) {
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
    />
  );
}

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
import {
  findEntityDisplayNameByKeyword,
  getEntityDisplayName,
} from '@/components/structure-graph/adapters';
import { OntologyStats } from '@/components/structure-graph/ontology-model-graph/ontology-stats';
import { OntologyQualityPanel } from '@/components/structure-graph/ontology-model-graph/quality-panel';
import { RepresentationRenderer } from '@/components/structure-graph/representation-renderer';
import {
  useGenerateStatus,
  useTraceRunData,
} from '@/hooks/use-dataset-generate';
import {
  DatasetStructureKeys,
  useFetchDatasetStructureGraph,
  useKnowledgeBaseId,
} from '@/hooks/use-knowledge-request';
import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useMemo, useState } from 'react';

import {
  CompilationViewLayout,
  CompilationViewProps,
} from './compilation-view-layout';
import { StructureKind, ViewMode, ViewModeGenerateTypeMap } from './constants';
import { useRunEndEffect } from './hooks/use-run-end-effect';
import CompilationEmptyState from './empty-state';
import { CompilationLoadingCard } from './loading-card';

type DatasetStructureViewProps = CompilationViewProps & {
  kind: StructureKind;
};

export function DatasetStructureView({
  kind,
  ...viewProps
}: DatasetStructureViewProps) {
  const queryClient = useQueryClient();
  const knowledgeBaseId = useKnowledgeBaseId();
  const [graphKeywords, setGraphKeywords] = useState('');
  const [selectedNodeId, setSelectedNodeId] = useState('');
  const { data, loading } = useFetchDatasetStructureGraph(kind, graphKeywords);
  const template = data?.templates?.[0];

  const generateType = ViewModeGenerateTypeMap[kind];
  const { data: structureRunData } = useTraceRunData(generateType);
  const { status: structureStatus } = useGenerateStatus(structureRunData);

  const handleRunEnd = useCallback(() => {
    queryClient.invalidateQueries({
      queryKey: DatasetStructureKeys.kind(knowledgeBaseId, kind),
    });
  }, [queryClient, knowledgeBaseId, kind]);

  useRunEndEffect(structureStatus, handleRunEnd);

  const entityOptions = useMemo<SelectWithSearchFlagOptionType[]>(
    () =>
      (template?.entities ?? []).map((entity) => {
        const name = getEntityDisplayName(entity);
        return {
          label: name,
          value: name,
          keywords: [name, ...(entity.aliases ?? [])],
        };
      }),
    [template?.entities],
  );

  // Only refill the select when the selected entity is still in the current
  // graph data, to avoid showing raw text with no matching option
  const selectedEntityName =
    selectedNodeId &&
    (template?.entities ?? []).some(
      (entity) => getEntityDisplayName(entity) === selectedNodeId,
    )
      ? selectedNodeId
      : '';

  const handleSelectEntity = useCallback((name: string) => {
    // Picking an option behaves like an Enter search: refetch the server-side
    // keyword subgraph for that entity and keep the node highlighted.
    setSelectedNodeId(name);
    setGraphKeywords(name);
  }, []);

  const handleNoMatchEnter = useCallback(
    (keywords: string) => {
      // Enter on a keyword that exactly names an entity must behave like
      // picking it from the dropdown. Only unmatched text falls back to the
      // raw keyword subgraph with no highlighted node.
      const entityName = findEntityDisplayNameByKeyword(
        template?.entities ?? [],
        keywords,
      );
      if (entityName) {
        handleSelectEntity(entityName);
        return;
      }
      setGraphKeywords(keywords);
      setSelectedNodeId('');
    },
    [template?.entities, handleSelectEntity],
  );

  if (loading && !data) {
    return (
      <CompilationViewLayout {...viewProps}>
        <CompilationLoadingCard />
      </CompilationViewLayout>
    );
  }

  if (!template && !graphKeywords) {
    return (
      <CompilationViewLayout {...viewProps}>
        <CompilationEmptyState type={kind} data={structureRunData} />
      </CompilationViewLayout>
    );
  }

  return (
    <CompilationViewLayout {...viewProps}>
      <div className="flex-1 min-h-0 flex flex-col">
        {kind === ViewMode.Ontology && (
          // The ontology's numbers are page-level information, so they are laid
          // out here rather than floated over the canvas. Shrunk-to-content: the
          // canvas row below is `flex-1`, so nothing here may grow.
          <div className="flex shrink-0 flex-col gap-2 px-4 pt-3">
            <OntologyStats graph={template?.ontology} />
            {/* The ledger sits next to the totals: the totals say what the scope
                contains, the ledger says what still has to be fixed. */}
            <OntologyQualityPanel graph={template?.ontology} />
          </div>
        )}
        {kind === ViewMode.Graph ? (
          <KnowledgeGraphView
            template={template}
            entityOptions={entityOptions}
            searchValue={selectedEntityName || graphKeywords}
            highlightNodeId={selectedEntityName || null}
            totalEntities={data?.total_entities}
            returnedEntities={data?.returned_entities}
            onSelectEntity={handleSelectEntity}
            onSearch={handleNoMatchEnter}
          />
        ) : (
          <>
            <div className="flex justify-between gap-4 px-4 pt-4" />
            <RepresentationRenderer
              template={template}
              highlightNodeId={selectedEntityName || null}
              totalEntities={data?.total_entities}
              returnedEntities={data?.returned_entities}
              // The ontology ABox reads the index directly, so it needs the scope
              // the page is already showing.
              datasetId={knowledgeBaseId}
              templateId={template?.template_id}
            />
          </>
        )}
      </div>
    </CompilationViewLayout>
  );
}

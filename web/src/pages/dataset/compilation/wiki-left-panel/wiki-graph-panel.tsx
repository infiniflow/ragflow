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

import ArtifactForceGraph from '@/components/artifact-force-graph';
import { GraphEntityCount } from '@/components/artifact-force-graph/graph-entity-count';
import {
  SelectWithSearch,
  SelectWithSearchFlagOptionType,
} from '@/components/originui/select-with-search';
import { useFetchArtifactGraph } from '@/hooks/use-knowledge-request';
import { IArtifact, IArtifactGraphEntity } from '@/interfaces/database/dataset';
import { IFetchArtifactGraphRequestParams } from '@/interfaces/request/knowledge';
import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

const GraphSearchTopN = 12;

const mapNodeToValue = (node: IArtifactGraphEntity) => ({
  slug: node.slug,
  title: node.name,
  page_type: node.type,
});

type WikiGraphPanelProps = {
  selectedArtifact: IArtifact | null;
  onSelectArtifact: (artifact: IArtifact) => void;
  onClearArtifact: () => void;
};

export function WikiGraphPanel({
  selectedArtifact,
  onSelectArtifact,
  onClearArtifact,
}: WikiGraphPanelProps) {
  const { t } = useTranslation();
  const [graphKeywords, setGraphKeywords] = useState('');

  const graphParams = useMemo<IFetchArtifactGraphRequestParams | undefined>(
    () =>
      graphKeywords
        ? { keywords: graphKeywords, top_n: GraphSearchTopN }
        : undefined,
    [graphKeywords],
  );
  const { data } = useFetchArtifactGraph(graphParams);

  const entityOptions = useMemo<SelectWithSearchFlagOptionType[]>(
    () =>
      data.entities.map((entity) => ({
        label: entity.name,
        value: entity.slug,
        keywords: [entity.name, ...entity.aliases],
      })),
    [data.entities],
  );

  // Only refill the select when selectedArtifact is a graph entity, to avoid showing the raw slug
  const selectedEntitySlug = data.entities.some(
    (entity) => entity.slug === selectedArtifact?.slug,
  )
    ? (selectedArtifact?.slug ?? '')
    : '';

  const handleSelectEntity = useCallback(
    (slug: string) => {
      if (!slug) {
        setGraphKeywords('');
        onClearArtifact();
        return;
      }
      const entity = data.entities.find((item) => item.slug === slug);
      if (entity) {
        setGraphKeywords(entity.name);
        onSelectArtifact(mapNodeToValue(entity));
      }
    },
    [data.entities, onSelectArtifact, onClearArtifact],
  );

  const handleNoMatchEnter = useCallback((keywords: string) => {
    setGraphKeywords(keywords);
  }, []);

  return (
    <div className="flex h-full flex-col gap-3">
      <div className="flex items-center justify-between gap-3">
        <div className="min-w-0 max-w-60 flex-1">
          <SelectWithSearch
            options={entityOptions}
            value={selectedEntitySlug || graphKeywords}
            onChange={handleSelectEntity}
            placeholder={t('knowledgeCompilation.searchEntity')}
            allowClear
            triggerClassName="w-full"
            onNoMatchEnter={handleNoMatchEnter}
            disableAutoSelectOnEnter
          />
        </div>
        {data.total_entities !== undefined &&
          data.returned_entities !== undefined && (
            <GraphEntityCount
              totalEntities={data.total_entities}
              returnedEntities={data.returned_entities}
              className="shrink-0 whitespace-nowrap"
            />
          )}
      </div>
      <ArtifactForceGraph
        data={data}
        show
        mapNodeToValue={mapNodeToValue}
        onNodeClick={onSelectArtifact}
        highlightNodeId={selectedArtifact?.slug}
      />
    </div>
  );
}

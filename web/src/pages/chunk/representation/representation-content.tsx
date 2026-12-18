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

import { ExpandableSearchInput } from '@/components/expandable-search-input';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import {
  type ClickableEdge,
  type ClickableNode,
  RepresentationRenderer,
} from '@/components/structure-graph/representation-renderer';
import { SkeletonCard } from '@/components/skeleton-card';
import { GraphEditKnowledgeView } from '@/ee/pages/chunk/graph-edit-knowledge-view';
import { cn } from '@/lib/utils';
import { useTranslation } from 'react-i18next';
import { type useGraphEntitySearch } from './hooks/use-graph-entity-search';

type RepresentationContentProps = {
  graphSearch: ReturnType<typeof useGraphEntitySearch>;
  onNodeClick: (node: ClickableNode) => void;
  onEdgeClick?: (edge: ClickableEdge) => void;
  canEditDocument?: boolean;
  datasetId?: string;
  documentId?: string;
};

export function RepresentationContent({
  graphSearch,
  onNodeClick,
  onEdgeClick,
  canEditDocument,
  datasetId,
  documentId,
}: RepresentationContentProps) {
  const { t } = useTranslation();
  const {
    data,
    loading,
    templates,
    selectedTemplate,
    isGraphKind,
    entityOptions,
    searchKeyword,
    graphSelectValue,
    highlightNodeId,
    handleSelectEntity,
    handleNoMatchEnter,
    handleSearchKeywordChange,
  } = graphSearch;

  const showGraphView =
    isGraphKind && !(loading && !data) && templates.length > 0;

  return (
    <section
      className={cn(
        'rounded-2xl h-full flex flex-col',
        !showGraphView && 'p-5',
      )}
    >
      {showGraphView ? (
        <GraphEditKnowledgeView
          template={selectedTemplate}
          entityOptions={entityOptions}
          searchValue={graphSelectValue}
          highlightNodeId={highlightNodeId}
          totalEntities={data?.total_entities}
          returnedEntities={data?.returned_entities}
          onSelectEntity={handleSelectEntity}
          onSearch={handleNoMatchEnter}
          onNodeClick={onNodeClick}
          onEdgeClick={onEdgeClick}
          canEditDocument={canEditDocument}
          datasetId={datasetId}
          documentId={documentId}
        />
      ) : (
        <>
          <div className="flex items-center gap-2">
            <div className="min-w-0">
              {isGraphKind ? (
                <SelectWithSearch
                  options={entityOptions}
                  value={graphSelectValue}
                  onChange={handleSelectEntity}
                  placeholder={t('knowledgeCompilation.searchEntity')}
                  allowClear
                  onNoMatchEnter={handleNoMatchEnter}
                  disableAutoSelectOnEnter
                />
              ) : (
                <ExpandableSearchInput
                  value={searchKeyword}
                  onChange={handleSearchKeywordChange}
                  placeholder={t('common.search')}
                />
              )}
            </div>
          </div>
          {loading && !data && <SkeletonCard className="mt-6" />}
          {!(loading && !data) && templates.length === 0 && (
            <div className="mt-6 text-text-secondary">
              {t('knowledgeCompilation.representationEmpty')}
            </div>
          )}
          {!(loading && !data) && templates.length > 0 && (
            <RepresentationRenderer
              template={selectedTemplate}
              onNodeClick={onNodeClick}
              onEdgeClick={onEdgeClick}
              highlightNodeId={highlightNodeId}
              totalEntities={data?.total_entities}
              returnedEntities={data?.returned_entities}
            />
          )}
        </>
      )}
    </section>
  );
}

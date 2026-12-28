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

import { GraphEntityCount } from '@/components/artifact-force-graph/graph-entity-count';
import {
  SelectWithSearch,
  type SelectWithSearchFlagOptionType,
} from '@/components/originui/select-with-search';
import { Button } from '@/components/ui/button';
import { Modal } from '@/components/ui/modal/modal';
import { RAGFlowTooltip } from '@/components/ui/tooltip';
import { type IStructureGraphTemplate } from '@/interfaces/database/document-structure';
import { Maximize2, Minimize2 } from 'lucide-react';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  type ClickableNode,
  RepresentationRenderer,
} from './representation-renderer';

// The modal body must also be a flex column so the graph's flex-1 chain has height.
const FullscreenModalClassName =
  'flex h-[calc(100dvh-2rem)] w-[calc(100vw-2rem)] max-w-none flex-col overflow-hidden [&>div:last-child]:flex [&>div:last-child]:min-h-0 [&>div:last-child]:flex-1 [&>div:last-child]:flex-col [&>div:last-child]:max-h-none [&>div:last-child]:overflow-hidden [&>div:last-child]:p-0';

type KnowledgeGraphViewProps = {
  template?: IStructureGraphTemplate;
  entityOptions: SelectWithSearchFlagOptionType[];
  searchValue: string;
  highlightNodeId: string | null;
  totalEntities?: number;
  returnedEntities?: number;
  onSelectEntity: (name: string) => void;
  onSearch: (keywords: string) => void;
  onNodeClick?: (node: ClickableNode) => void;
};

export function KnowledgeGraphView({
  template,
  entityOptions,
  searchValue,
  highlightNodeId,
  totalEntities,
  returnedEntities,
  onSelectEntity,
  onSearch,
  onNodeClick,
}: KnowledgeGraphViewProps) {
  const { t } = useTranslation();
  const [isExpanded, setIsExpanded] = useState(false);

  const handleToggleExpanded = useCallback(() => {
    setIsExpanded((expanded) => !expanded);
  }, []);

  const expandButtonLabel = isExpanded
    ? t('knowledgeCompilation.minimizeGraph')
    : t('knowledgeCompilation.expandGraph');

  const graphContent = (
    <div className="flex min-h-0 flex-1 flex-col">
      <div
        className="flex items-center gap-3 px-4 pt-4"
        data-testid="graph-toolbar"
      >
        <div className="min-w-0 max-w-60 flex-1">
          <SelectWithSearch
            options={entityOptions}
            value={searchValue}
            onChange={onSelectEntity}
            placeholder={t('knowledgeCompilation.searchEntity')}
            allowClear
            alwaysShowSearch
            triggerClassName="w-full"
            onNoMatchEnter={onSearch}
            disableAutoSelectOnEnter
          />
        </div>
        <div className="ml-auto flex shrink-0 items-center gap-2">
          {totalEntities !== undefined && returnedEntities !== undefined && (
            <GraphEntityCount
              totalEntities={totalEntities}
              returnedEntities={returnedEntities}
              className="whitespace-nowrap"
            />
          )}
          <RAGFlowTooltip asChild tooltip={expandButtonLabel}>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={expandButtonLabel}
              onClick={handleToggleExpanded}
            >
              {isExpanded ? (
                <Minimize2 className="size-4" />
              ) : (
                <Maximize2 className="size-4" />
              )}
            </Button>
          </RAGFlowTooltip>
        </div>
      </div>
      <RepresentationRenderer
        template={template}
        onNodeClick={onNodeClick}
        highlightNodeId={highlightNodeId}
      />
    </div>
  );

  return (
    <>
      {!isExpanded && graphContent}
      <Modal
        open={isExpanded}
        onOpenChange={setIsExpanded}
        title={t('knowledgeCompilation.graph')}
        titleClassName="sr-only"
        full
        closable={false}
        showfooter={false}
        className={FullscreenModalClassName}
        testId="graph-fullscreen-modal"
      >
        {graphContent}
      </Modal>
    </>
  );
}

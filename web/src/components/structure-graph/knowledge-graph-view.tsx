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
import { cn } from '@/lib/utils';
import { Maximize2, Minimize2 } from 'lucide-react';
import { type ReactNode, useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  type ClickableEdge,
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
  onEdgeClick?: (edge: ClickableEdge) => void;
  /** Subtle helper text rendered under the search-entity selector. */
  canvasHint?: ReactNode;
  /** Extra actions rendered on a row below the search-entity selector. */
  toolbarActions?: ReactNode;
  /** Actions rendered in the trailing cluster next to the entity count/expand. */
  toolbarTrailingActions?: ReactNode;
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
  onEdgeClick,
  canvasHint,
  toolbarActions,
  toolbarTrailingActions,
}: KnowledgeGraphViewProps) {
  const { t } = useTranslation();
  const [isExpanded, setIsExpanded] = useState(false);

  const handleToggleExpanded = useCallback(() => {
    setIsExpanded((expanded) => !expanded);
  }, []);

  const expandButtonLabel = isExpanded
    ? t('knowledgeCompilation.minimizeGraph')
    : t('knowledgeCompilation.expandGraph');

  // Only the enterprise graph editor supplies secondary toolbar content. Put
  // it on its own row beneath the search field so buttons and hints do not
  // overlap the search field on narrow panes; the community layout stays flex.
  const hasToolbarMiddle = Boolean(toolbarActions || canvasHint);

  const graphContent = (
    <div className="flex min-h-0 flex-1 flex-col">
      <div
        className={cn(
          'px-4 pt-4',
          hasToolbarMiddle
            ? 'grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-2'
            : 'flex items-center gap-3',
        )}
        data-testid="graph-toolbar"
      >
        <div
          className={cn(
            'min-w-0',
            hasToolbarMiddle
              ? 'col-start-1 row-start-1 max-w-60'
              : 'max-w-60 flex-1',
          )}
        >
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
        {hasToolbarMiddle && (
          <div className="col-span-2 col-start-1 row-start-2 flex min-w-0 flex-wrap items-center gap-2">
            {toolbarActions}
            {canvasHint && (
              <div className="min-w-0 max-w-64 whitespace-pre-line text-xs leading-snug text-text-secondary">
                {canvasHint}
              </div>
            )}
          </div>
        )}
        <div
          className={cn(
            'flex min-w-0 items-center gap-2',
            hasToolbarMiddle
              ? 'col-start-2 row-start-1 justify-end'
              : 'ml-auto shrink-0',
          )}
        >
          {toolbarTrailingActions}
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
        onEdgeClick={onEdgeClick}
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

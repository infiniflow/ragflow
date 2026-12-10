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

import { TruncatedText } from '@/components/truncated-text';
import { type TFunction } from 'i18next';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { type ArtifactGraphNode } from './types';

const BuiltInGraphNodeTypes = new Set(['entity', 'concept', 'topic', 'other']);

interface GraphLegendItem {
  type: string;
  name: string;
  color: string;
  count: number;
}

function getNodeTypeLabel(
  t: TFunction,
  item: GraphLegendItem,
  count: number,
): string {
  if (!BuiltInGraphNodeTypes.has(item.type)) return item.name;
  return t(`knowledgeCompilation.graphNodeTypes.${item.type}`, { count });
}

interface ArtifactGraphLegendProps {
  nodes: ArtifactGraphNode[];
  linkCount: number;
}

/** Summarizes the node types and links present in the rendered graph. */
export function ArtifactGraphLegend({
  nodes,
  linkCount,
}: ArtifactGraphLegendProps) {
  const { t } = useTranslation();
  const items = useMemo(() => {
    const itemsByType = new Map<string, GraphLegendItem>();

    nodes.forEach((node) => {
      const name = typeof node.type === 'string' ? node.type.trim() : '';
      const type = name.toLowerCase() || 'other';
      const current = itemsByType.get(type);
      if (current) {
        current.count += 1;
      } else {
        itemsByType.set(type, {
          type,
          name: name || 'other',
          color: node.__color,
          count: 1,
        });
      }
    });

    return Array.from(itemsByType.values());
  }, [nodes]);

  if (items.length === 0) return null;

  return (
    <div
      className="absolute inset-x-4 bottom-4 z-10 flex max-h-20 flex-wrap items-center gap-x-5 gap-y-2 overflow-y-auto text-xs italic text-text-disabled scrollbar-auto"
      data-testid="graph-legend"
      aria-label={t('knowledgeCompilation.graphLegend')}
    >
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
        {items.map((item) => {
          const label = getNodeTypeLabel(t, item, 1);
          return (
            <div key={item.type} className="flex min-w-0 items-center gap-1.5">
              <span
                className="size-1.5 shrink-0 rounded-full"
                style={{ backgroundColor: item.color }}
              />
              <TruncatedText
                as="span"
                className="max-w-28 truncate"
                tooltip={label}
              >
                {label}
              </TruncatedText>
            </div>
          );
        })}
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 font-medium">
        {items.map((item) => {
          const label = t('knowledgeCompilation.graphNodeCount', {
            count: item.count,
            type: getNodeTypeLabel(t, item, item.count),
          });
          return (
            <TruncatedText
              key={item.type}
              as="span"
              className="max-w-32 truncate"
              tooltip={label}
            >
              {label}
            </TruncatedText>
          );
        })}
        <span data-testid="graph-link-count">
          {t('knowledgeCompilation.graphLinkCount', { count: linkCount })}
        </span>
      </div>
    </div>
  );
}

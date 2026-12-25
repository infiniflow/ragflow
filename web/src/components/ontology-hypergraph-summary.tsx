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

'use client';

import { IOntologyHypergraph } from '@/interfaces/database/ontology-retrieval';
import { useTranslation } from 'react-i18next';

/**
 * The compiled hyperedge layer's contribution to one knowledge lookup.
 *
 * It is shown in both the settings preview and the answer receipt so the
 * hypergraph toggle is verifiable: the blocks, their facts, the coverage they
 * explain, and the degrade reason when nothing was assembled. Rendered only
 * when the server actually carried a hypergraph section.
 */
export function OntologyHypergraphSummary({
  hypergraph,
}: {
  hypergraph?: IOntologyHypergraph | null;
}) {
  const { t } = useTranslation();
  if (!hypergraph) {
    return null;
  }

  const blocks = hypergraph.edges ?? [];
  const coverage = hypergraph.coverage;
  const percent = Math.round((coverage?.node_coverage ?? 0) * 100);

  return (
    <div className="space-y-1">
      <p className="text-xs text-text-secondary">
        {blocks.length > 0
          ? t('chat.ontologyHypergraphSummary', {
              defaultValue:
                'Factual blocks: {{blocks}} · node coverage {{percent}}%',
              blocks: blocks.length,
              percent,
            })
          : t('chat.ontologyHypergraphNoBlocks', {
              defaultValue: 'No factual block was assembled',
            })}
      </p>
      {hypergraph.degrade && (
        <p className="text-xs text-text-disabled">
          {t('chat.ontologyPreviewDegrade', {
            defaultValue: 'Degraded ({{code}}): {{reason}}',
            code: hypergraph.degrade.code,
            reason: hypergraph.degrade.reason,
          })}
        </p>
      )}
      {blocks.map((edge) => (
        <div
          key={edge.row_id}
          className="rounded border border-border-button px-2 py-1 text-xs"
        >
          <p className="text-text-primary">
            {edge.root} ({edge.root_type})
          </p>
          <ul className="max-h-32 space-y-0.5 overflow-y-auto text-text-secondary">
            {(edge.facts ?? []).map((fact, index) => (
              <li key={`${fact.path}-${index}`}>
                {fact.path}: {fact.value}
              </li>
            ))}
          </ul>
        </div>
      ))}
      {(hypergraph.chunks?.length ?? 0) > 0 && (
        <p className="text-xs text-text-disabled">
          {t('chat.ontologyHypergraphChunks', {
            defaultValue: '{{count}} source chunks',
            count: hypergraph.chunks.length,
          })}
        </p>
      )}
    </div>
  );
}

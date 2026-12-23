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

import { render, screen } from '@testing-library/react';
import { OntologyHypergraphSummary } from './ontology-hypergraph-summary';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: Record<string, unknown>) => {
      if (key === 'chat.ontologyHypergraphSummary') {
        return `blocks:${options?.blocks} coverage:${options?.percent}`;
      }
      if (key === 'chat.ontologyPreviewDegrade') {
        return `degrade:${options?.code}`;
      }
      if (key === 'chat.ontologyHypergraphNoBlocks') {
        return 'no-blocks';
      }
      if (key === 'chat.ontologyHypergraphChunks') {
        return `chunks:${options?.count}`;
      }
      return key;
    },
  }),
}));

describe('OntologyHypergraphSummary', () => {
  it('renders nothing when the turn carried no hypergraph section', () => {
    const { container } = render(
      <OntologyHypergraphSummary hypergraph={null} />,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it('renders the blocks, facts, coverage and chunk count', () => {
    render(
      <OntologyHypergraphSummary
        hypergraph={{
          edges: [
            {
              row_id: 'e1',
              root: 'ada',
              root_type: 'person',
              depth: 1,
              facts: [{ path: 'person name', value: 'ada' }],
              covered_nodes: 2,
              chunk_ids: ['c1'],
              doc_ids: ['d1'],
            },
          ],
          chunks: [
            {
              chunk_id: 'c1',
              doc_id: 'd1',
              doc_name: 'ada.md',
              content: 'Ada led the guild.',
              covered_nodes: 2,
            },
          ],
          coverage: {
            hit_nodes: 2,
            covered_nodes: 2,
            orphan_hits: 0,
            node_coverage: 1,
            slot_coverage: 1,
            sufficient: true,
            partial: false,
          },
        }}
      />,
    );

    expect(screen.getByText('blocks:1 coverage:100')).toBeInTheDocument();
    expect(screen.getByText('ada (person)')).toBeInTheDocument();
    expect(screen.getByText('person name: ada')).toBeInTheDocument();
    expect(screen.getByText('chunks:1')).toBeInTheDocument();
  });

  it('names the degrade when no block was assembled', () => {
    render(
      <OntologyHypergraphSummary
        hypergraph={{
          edges: [],
          chunks: [],
          coverage: {
            hit_nodes: 0,
            covered_nodes: 0,
            orphan_hits: 0,
            node_coverage: 0,
            slot_coverage: 0,
            sufficient: false,
            partial: false,
          },
          degrade: { code: 'hypergraph_absent', reason: 'no block' },
        }}
      />,
    );

    expect(screen.getByText('no-blocks')).toBeInTheDocument();
    expect(screen.getByText('degrade:hypergraph_absent')).toBeInTheDocument();
  });
});

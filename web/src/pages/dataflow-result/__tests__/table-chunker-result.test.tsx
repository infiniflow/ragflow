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

import { render, renderHook, screen } from '@testing-library/react';
import { isChunkerTimelineNodeType, TimelineNodeType } from '../constant';
import { useTimelineDataFlow } from '../hooks';
import ParserContainer from '../parser';

jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-document-request', () => ({
  useDocumentList: () => ({}),
}));

jest.mock('@/hooks/use-chunk-request', () => ({
  useFetchNextChunkList: () => ({}),
  useDeleteChunkByIds: () => ({ removeChunk: jest.fn() }),
  useUpdateChunk: () => ({ updateChunk: jest.fn(), loading: false }),
}));

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchPipelineResult: () => ({ data: {}, loading: false }),
}));

jest.mock('@/components/spotlight', () => () => null);

describe('dataflow-result TableChunker classification', () => {
  it('recognizes tokenChunker, titleChunker, and tableChunker as chunker timeline types', () => {
    expect(isChunkerTimelineNodeType(TimelineNodeType.tokenChunker)).toBe(true);
    expect(isChunkerTimelineNodeType(TimelineNodeType.titleChunker)).toBe(true);
    expect(isChunkerTimelineNodeType(TimelineNodeType.tableChunker)).toBe(true);
    expect(isChunkerTimelineNodeType(TimelineNodeType.parser)).toBe(false);
    expect(isChunkerTimelineNodeType(TimelineNodeType.tokenizer)).toBe(false);
    expect(isChunkerTimelineNodeType(undefined)).toBe(false);
  });

  it('classifies TableChunker as tableChunker rather than inheriting parser in the timeline', () => {
    const detail = {
      dsl: {
        components: {
          File: {
            downstream: ['Parser:p1'],
            obj: { component_name: 'File', params: { outputs: {} } },
          },
          'Parser:p1': {
            downstream: ['TableChunker:t1'],
            obj: { component_name: 'Parser', params: { outputs: {} } },
          },
          'TableChunker:t1': {
            downstream: ['Tokenizer:tok1'],
            obj: { component_name: 'TableChunker', params: { outputs: {} } },
          },
          'Tokenizer:tok1': {
            downstream: [],
            obj: { component_name: 'Tokenizer', params: { outputs: {} } },
          },
        },
        graph: {
          nodes: [
            { id: 'File', data: { name: 'File' } },
            { id: 'Parser:p1', data: { name: 'Parser' } },
            { id: 'TableChunker:t1', data: { name: 'Table Chunker' } },
            { id: 'Tokenizer:tok1', data: { name: 'Tokenizer' } },
          ],
        },
      },
    } as any;

    const { result } = renderHook(() => useTimelineDataFlow(detail));
    const tableStep = result.current.timelineNodes.find(
      (n) => n.title === 'Table Chunker',
    );
    expect(tableStep).toBeDefined();
    expect(tableStep!.type).toBe(TimelineNodeType.tableChunker);
    expect(tableStep!.clickable).toBe(true);
    expect(tableStep!.icon).toBeDefined();
  });

  it('renders chunk-card view and selection checkboxes for a TableChunker step', () => {
    const component = {
      obj: {
        component_name: 'TableChunker',
        params: {
          outputs: {
            output_format: { value: 'chunks' },
            chunks: {
              type: 'Array<Object>',
              value: [{ text: '<table><tr><td>Row 1</td></tr></table>' }],
            },
          },
        },
      },
    } as any;

    render(
      <ParserContainer
        isReadonly={false}
        step={{
          id: 3,
          title: 'Table Chunker',
          type: TimelineNodeType.tableChunker,
        }}
        data={{ value: component, key: 'TableChunker:t1' }}
        clickChunk={jest.fn()}
        summaryInfo=""
      />,
    );

    expect(screen.getByText('dataflowParser.result')).toBeInTheDocument();
    expect(
      screen.queryByText('dataflowParser.parseSummary'),
    ).not.toBeInTheDocument();
    expect(screen.getByRole('checkbox')).toBeInTheDocument();
  });
});

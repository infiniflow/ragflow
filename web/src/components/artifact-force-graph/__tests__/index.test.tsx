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

import { act, render, screen } from '@testing-library/react';
import { createElement } from 'react';
import { getKnowledgeGraphNodeLabel } from '@/components/structure-graph/use-knowledge-graph-node-style';

import ArtifactForceGraph from '..';

const mockGraphRender = jest.fn();
const mockZoomToFit = jest.fn();

jest.mock('@/components/truncated-text', () => ({
  TruncatedText: ({ children }: { children: React.ReactNode }) => (
    <span>{children}</span>
  ),
}));

jest.mock('react-force-graph-2d', () => {
  const ReactLib = jest.requireActual<typeof import('react')>('react');
  const MockForceGraph = ReactLib.forwardRef<
    { zoomToFit: typeof mockZoomToFit },
    {
      graphData: { nodes: Array<{ description?: string }> };
      nodeLabel: (node: { description?: string }) => string;
    }
  >((props, ref) => {
    const { graphData, nodeLabel } = props;
    mockGraphRender(props);
    ReactLib.useImperativeHandle(ref, () => ({ zoomToFit: mockZoomToFit }));
    const label = graphData.nodes.length ? nodeLabel(graphData.nodes[0]) : '';
    if (!label) return null;

    // Match the graph library's HTML tooltip sink instead of rendering text.
    return ReactLib.createElement('div', {
      'data-testid': 'node-tooltip',
      dangerouslySetInnerHTML: { __html: label },
    });
  });
  MockForceGraph.displayName = 'MockForceGraph';
  return { __esModule: true, default: MockForceGraph };
});

jest.mock('../use-container-dimensions', () => ({
  useContainerDimensions: () => ({ width: 800, height: 600 }),
}));

jest.mock('../use-center-gravity', () => ({
  useCenterGravity: jest.fn(),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: { count?: number; type?: string }) => {
      if (key === 'knowledgeCompilation.graphNodeCount') {
        return `${options?.count} ${options?.type}`;
      }
      if (key === 'knowledgeCompilation.graphLinkCount') {
        return `${options?.count} ${options?.count === 1 ? 'Link' : 'Links'}`;
      }
      if (key.startsWith('knowledgeCompilation.graphNodeTypes.')) {
        const type = key.split('.').pop();
        const singularLabels: Record<string, string> = {
          entity: 'Entity',
          concept: 'Concept',
          topic: 'Topic',
          other: 'Other',
        };
        const label = singularLabels[type ?? ''] ?? type;
        if (options?.count === 1) return label;
        if (type === 'entity') return 'Entities';
        return `${label}s`;
      }
      return key;
    },
  }),
}));

function renderGraph(
  description: string,
  props: Pick<import('../types').ArtifactForceGraphProps, 'getNodeLabel'> = {},
) {
  return render(
    createElement(ArtifactForceGraph, {
      data: {
        entities: [
          {
            slug: 'entity/齿轮',
            name: '齿轮',
            aliases: [],
            description,
            type: 'entity',
            weight: 1,
          },
        ],
        relations: [],
      },
      ...props,
    }),
  );
}

describe('ArtifactForceGraph node tooltip', () => {
  it.each([
    ['HTML-like text', '<script>alert("bad")</script><b>齿轮</b> & text'],
    ['literal HTML entities', '&lt;b&gt;齿轮&lt;/b&gt; &amp;'],
    ['plain Chinese', '齿轮是海雾镇钟楼报时机械的核心零件。'],
  ])('shows %s as plain text', (_, description) => {
    renderGraph(description);

    const tooltip = screen.getByTestId('node-tooltip');
    expect(tooltip.textContent).toBe(description);
    expect(tooltip.querySelector('script, b')).toBeNull();
  });

  it('hides the tooltip for an empty description', () => {
    renderGraph('');

    expect(screen.queryByTestId('node-tooltip')).toBeNull();
  });

  it('escapes the type and description from a custom plain-text label once', () => {
    const type = '<img src=x onerror=alert(1)> &lt;type&gt;';
    const description = '<script>bad()</script> &amp; 齿轮';
    renderGraph(description, {
      getNodeLabel: (node) => getKnowledgeGraphNodeLabel({ ...node, type }),
    });

    const tooltip = screen.getByTestId('node-tooltip');
    expect(tooltip.textContent).toBe(`${type} · ${description}`);
    expect(tooltip.querySelector('img, script')).toBeNull();
  });

  it('shows the knowledge graph type even without a description', () => {
    renderGraph('', { getNodeLabel: getKnowledgeGraphNodeLabel });
    expect(screen.getByTestId('node-tooltip')).toHaveTextContent('entity');
  });

  // The instances page rebuilds `classes` and the colour callback on every
  // render. Handing the canvas a new graph object each time restarts the force
  // simulation, which is what made the drift drawer look dead on first open.
  it('reuses the graph when rebuilt inputs draw the same picture', () => {
    const build =
      (): import('@/interfaces/database/dataset').IArtifactGraph => ({
        entities: ['a', 'b'].map((slug) => ({
          slug,
          name: slug,
          aliases: [],
          description: slug,
          type: 'entity',
          weight: 0,
        })),
        relations: [{ from: 'a', to: 'b' }],
      });

    const { rerender } = render(
      <ArtifactForceGraph data={build()} getNodeColor={() => '#4e79a7'} />,
    );
    const first = mockGraphRender.mock.calls.at(-1)![0];

    rerender(
      <ArtifactForceGraph data={build()} getNodeColor={() => '#4e79a7'} />,
    );
    const second = mockGraphRender.mock.calls.at(-1)![0];
    expect(second.graphData).toBe(first.graphData);

    // A real change still gets a new object, so the canvas repaints.
    rerender(
      <ArtifactForceGraph data={build()} getNodeColor={() => '#111111'} />,
    );
    const third = mockGraphRender.mock.calls.at(-1)![0];
    expect(third.graphData).not.toBe(first.graphData);
    expect(third.graphData.nodes[0].__color).toBe('#111111');
  });

  it('keeps graph objects and fitting stable across label, pinned and hover changes', () => {
    mockZoomToFit.mockClear();
    const data: import('@/interfaces/database/dataset').IArtifactGraph = {
      entities: ['a', 'b', 'c'].map((slug) => ({
        slug,
        name: slug,
        aliases: [],
        description: slug,
        type: 'entity',
        weight: 1,
      })),
      relations: [{ from: 'a', to: 'b' }],
    };
    const getNodeColor = () => '#4e79a7';
    const { rerender } = render(
      <ArtifactForceGraph data={data} getNodeColor={getNodeColor} />,
    );
    const initial = mockGraphRender.mock.calls.at(-1)![0];
    const [a, b, c] = initial.graphData.nodes;
    act(() => initial.onEngineStop());
    expect(mockZoomToFit).toHaveBeenCalledTimes(1);

    rerender(
      <ArtifactForceGraph
        data={data}
        getNodeColor={getNodeColor}
        getNodeLabel={getKnowledgeGraphNodeLabel}
        highlightNodeId="a"
      />,
    );
    const pinned = mockGraphRender.mock.calls.at(-1)![0];
    expect(pinned.graphData).toBe(initial.graphData);
    expect(pinned.graphData.nodes[0]).toBe(a);
    expect(pinned.nodeColor(a)).toBe('#4e79a7');
    expect(pinned.nodeColor(b)).toBe('#4e79a7');
    expect(pinned.nodeColor(c)).toBe('#4e79a733');
    act(() => pinned.onEngineStop());
    expect(mockZoomToFit).toHaveBeenCalledTimes(1);

    act(() => pinned.onNodeHover(c));
    const hovered = mockGraphRender.mock.calls.at(-1)![0];
    expect(hovered.graphData).toBe(initial.graphData);
    expect(hovered.nodeColor(c)).toBe('#4e79a7');
    expect(hovered.nodeColor(a)).toBe('#4e79a733');
    act(() => hovered.onNodeHover(null));
    const restored = mockGraphRender.mock.calls.at(-1)![0];
    expect(restored.graphData).toBe(initial.graphData);
    expect(restored.nodeColor(a)).toBe('#4e79a7');
    expect(restored.nodeColor(c)).toBe('#4e79a733');
  });

  it('shows current node types, their counts, and only rendered links', () => {
    const data: import('@/interfaces/database/dataset').IArtifactGraph = {
      entities: [
        {
          slug: 'entity-a',
          name: 'Entity A',
          aliases: [],
          description: '',
          type: 'entity',
          weight: 1,
        },
        {
          slug: 'concept-b',
          name: 'Concept B',
          aliases: [],
          description: '',
          type: 'concept',
          weight: 1,
        },
        {
          slug: 'person-c',
          name: 'Person C',
          aliases: [],
          description: '',
          type: 'Person',
          weight: 1,
        },
        {
          slug: 'person-d',
          name: 'Person D',
          aliases: [],
          description: '',
          type: ' person ',
          weight: 1,
        },
      ],
      relations: [
        { from: 'entity-a', to: 'concept-b' },
        { from: 'concept-b', to: 'person-c' },
        { from: 'person-d', to: 'missing' },
      ],
    };
    const getNodeColor = (node: { type: string }) =>
      node.type.trim().toLowerCase() === 'person' ? '#111111' : '#222222';

    render(<ArtifactForceGraph data={data} getNodeColor={getNodeColor} />);

    expect(screen.getByText('Entity')).toBeInTheDocument();
    expect(screen.getByText('Concept')).toBeInTheDocument();
    expect(screen.getByText('1 Entity')).toBeInTheDocument();
    expect(screen.getByText('1 Concept')).toBeInTheDocument();
    expect(screen.getByText('2 Person')).toBeInTheDocument();
    expect(screen.getByTestId('graph-link-count')).toHaveTextContent('2 Links');
    expect(screen.getByText('Person').previousElementSibling).toHaveStyle({
      backgroundColor: '#111111',
    });
  });

  it('hides the legend when the graph has no nodes', () => {
    render(<ArtifactForceGraph data={{ entities: [], relations: [] }} />);

    expect(screen.queryByTestId('graph-legend')).toBeNull();
  });
});

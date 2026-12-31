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

import { TooltipProvider } from '@/components/ui/tooltip';
import { CompilationTemplateKind } from '@/constants/compilation';
import { fireEvent, render, screen } from '@testing-library/react';
import { KnowledgeGraphView } from '../knowledge-graph-view';

jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: () => <div data-testid="entity-search" />,
}));

const mockRepresentationRenderer = jest.fn();

jest.mock('@/components/structure-graph/representation-renderer', () => ({
  RepresentationRenderer: (props: unknown) => {
    mockRepresentationRenderer(props);
    return <div data-testid="graph-renderer" />;
  },
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: { returned: number; total: number }) =>
      key === 'knowledgeCompilation.graphEntityCount'
        ? `${options?.returned} / ${options?.total} entities`
        : key,
  }),
}));

const Template = {
  kind: CompilationTemplateKind.KnowledgeGraph,
  template_id: 'test',
  template_name: 'test',
  entities: [
    { id: 'Tokyo', name: 'Tokyo', type: 'entity', description: 'Capital' },
  ],
  relations: [],
};

function renderGraphView(onNodeClick?: jest.Mock) {
  return render(
    <TooltipProvider>
      <KnowledgeGraphView
        template={Template}
        entityOptions={[]}
        searchValue=""
        highlightNodeId={null}
        totalEntities={20}
        returnedEntities={12}
        onSelectEntity={jest.fn()}
        onSearch={jest.fn()}
        onNodeClick={onNodeClick}
      />
    </TooltipProvider>,
  );
}

describe('KnowledgeGraphView', () => {
  it('places search on the left and entity count with expand action on the right', () => {
    renderGraphView();

    const toolbar = screen.getByTestId('graph-toolbar');
    const actions = toolbar.lastElementChild;

    expect(screen.getByTestId('entity-search').parentElement).toBe(
      toolbar.firstElementChild,
    );
    expect(actions).toContainElement(screen.getByTestId('graph-entity-count'));
    expect(screen.getByTestId('graph-entity-count')).toHaveTextContent(
      '12 / 20 entities',
    );
    expect(actions).toContainElement(
      screen.getByRole('button', {
        name: 'knowledgeCompilation.expandGraph',
      }),
    );
  });

  it('places toolbar actions and hint below the search row when supplied', () => {
    render(
      <TooltipProvider>
        <KnowledgeGraphView
          template={Template}
          entityOptions={[]}
          searchValue=""
          highlightNodeId={null}
          totalEntities={20}
          returnedEntities={12}
          onSelectEntity={jest.fn()}
          onSearch={jest.fn()}
          toolbarActions={<button type="button">Add entity</button>}
          canvasHint="double-click hint"
        />
      </TooltipProvider>,
    );

    const toolbar = screen.getByTestId('graph-toolbar');
    const searchRow = screen.getByTestId('entity-search').parentElement!;
    const trailing = toolbar.lastElementChild;
    const secondary = screen.getByRole('button', {
      name: 'Add entity',
    }).parentElement!;

    expect(toolbar).toHaveClass('grid');
    expect(searchRow).toHaveClass('row-start-1');
    expect(trailing).toHaveClass('col-start-2', 'row-start-1', 'justify-end');
    expect(secondary).toHaveClass('col-span-2', 'row-start-2');
    expect(secondary).toContainElement(screen.getByText('double-click hint'));
    expect(trailing).toContainElement(screen.getByTestId('graph-entity-count'));
  });

  it('forwards node clicks to the consuming page', () => {
    const onNodeClick = jest.fn();
    renderGraphView(onNodeClick);

    const rendererProps = mockRepresentationRenderer.mock.calls.at(-1)![0];
    expect(rendererProps.onNodeClick).toBe(onNodeClick);
  });

  it('opens one graph in a fullscreen modal and restores the inline graph on minimize', () => {
    renderGraphView();

    fireEvent.click(
      screen.getByRole('button', {
        name: 'knowledgeCompilation.expandGraph',
      }),
    );

    const fullscreenModal = screen.getByTestId('graph-fullscreen-modal');
    expect(fullscreenModal).toBeInTheDocument();
    expect(fullscreenModal).toHaveClass(
      '[&>div:last-child]:flex',
      '[&>div:last-child]:flex-col',
    );
    expect(screen.getAllByTestId('graph-renderer')).toHaveLength(1);

    fireEvent.click(
      screen.getByRole('button', {
        name: 'knowledgeCompilation.minimizeGraph',
      }),
    );

    expect(
      screen.queryByTestId('graph-fullscreen-modal'),
    ).not.toBeInTheDocument();
    expect(screen.getAllByTestId('graph-renderer')).toHaveLength(1);
    expect(
      screen.getByRole('button', {
        name: 'knowledgeCompilation.expandGraph',
      }),
    ).toBeInTheDocument();
  });
});

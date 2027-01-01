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

import { render } from '@testing-library/react';
import { CompilationTemplateKind } from '@/constants/compilation';
import { graphEditEnabled } from '@/ee/constants/feature-flags';
import { RepresentationRenderer } from '../representation-renderer';

const mockGraphRender = jest.fn();

jest.mock('@/components/artifact-force-graph', () => ({
  __esModule: true,
  default: (props: unknown) => {
    mockGraphRender(props);
    return null;
  },
}));
jest.mock('@/components/ui/tree-view', () => ({ TreeView: () => null }));
// The ABox panel queries the index; this suite is about the graph views, so it
// stands in for the panel instead of pulling its request stack in.
jest.mock('@/components/ontology-abox', () => ({
  OntologyAboxPanel: () => null,
}));
jest.mock('../mindmap-g6-graph', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('@/ee/components/structure-graph/representation-renderer', () => ({
  __esModule: true,
  renderRepresentation: () => null,
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const Template = {
  kind: CompilationTemplateKind.KnowledgeGraph,
  template_id: 'test',
  template_name: 'test',
  entities: [
    { id: 'Ada', name: 'Ada', type: 'Person', description: 'A mathematician' },
  ],
  relations: [],
};

describe('KnowledgeGraph styling scope', () => {
  it('keeps graph data and style callbacks stable when the highlighted node changes', () => {
    const { rerender } = render(<RepresentationRenderer template={Template} />);
    const initial = mockGraphRender.mock.calls.at(-1)![0];
    expect(initial.getNodeColor).toEqual(expect.any(Function));
    expect(initial.getNodeLabel(initial.data.entities[0])).toBe(
      'Person · A mathematician',
    );
    expect(initial.data.entities[0].description).toBe('A mathematician');

    rerender(
      <RepresentationRenderer template={Template} highlightNodeId="Ada" />,
    );
    const highlighted = mockGraphRender.mock.calls.at(-1)![0];
    expect(highlighted.data).toBe(initial.data);
    expect(highlighted.getNodeColor).toBe(initial.getNodeColor);
    expect(highlighted.getNodeLabel).toBe(initial.getNodeLabel);
    expect(highlighted.highlightNodeId).toBe('Ada');
  });

  it.each([CompilationTemplateKind.MemoryFacts, CompilationTemplateKind.Empty])(
    'leaves %s on the default graph colors and tooltip',
    (kind) => {
      render(<RepresentationRenderer template={{ ...Template, kind }} />);
      const props = mockGraphRender.mock.calls.at(-1)![0];
      expect(props.getNodeColor).toBeUndefined();
      expect(props.getNodeLabel).toBeUndefined();
    },
  );

  it('forwards a node click without source chunks only when graph editing is enabled', () => {
    const onNodeClick = jest.fn();
    render(
      <RepresentationRenderer template={Template} onNodeClick={onNodeClick} />,
    );
    const props = mockGraphRender.mock.calls.at(-1)![0];

    props.onNodeClick({ slug: 'Ada', name: 'Ada' });

    if (graphEditEnabled) {
      expect(onNodeClick).toHaveBeenCalledWith({
        id: 'Ada',
        name: 'Ada',
        source_chunk_ids: [],
        description: undefined,
      });
    } else {
      expect(onNodeClick).not.toHaveBeenCalled();
    }
  });
});

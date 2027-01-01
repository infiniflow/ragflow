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

import { CompilationTemplateKind } from '@/constants/compilation';
import { render, screen } from '@testing-library/react';
import Representation from '.';

const mockGraphEditKnowledgeView = jest.fn();
const mockRepresentationRenderer = jest.fn();

jest.mock('@/ee/pages/chunk/graph-edit-knowledge-view', () => ({
  GraphEditKnowledgeView: (props: unknown) => {
    mockGraphEditKnowledgeView(props);
    return <div data-testid="shared-graph-view" />;
  },
}));

jest.mock('@/components/structure-graph/representation-renderer', () => ({
  RepresentationRenderer: (props: unknown) => {
    mockRepresentationRenderer(props);
    return <div data-testid="representation-renderer" />;
  },
}));

jest.mock('@/components/expandable-search-input', () => ({
  ExpandableSearchInput: () => <div data-testid="representation-search" />,
}));

// The ontology ABox needs the page's scope; the hook reads the router, which a
// bare render() does not provide.
jest.mock('@/hooks/route-hook', () => ({
  useGetKnowledgeSearchParams: () => ({ knowledgeId: 'kb', documentId: 'doc' }),
}));

jest.mock('@/hooks/use-document-request', () => ({
  useFetchDocumentClaims: () => ({ data: undefined, loading: false }),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const GraphTemplate = {
  kind: CompilationTemplateKind.KnowledgeGraph,
  template_id: 'graph',
  template_name: 'Graph',
  entities: [],
  relations: [],
};

function createGraphSearch(isGraphKind: boolean) {
  const template = isGraphKind
    ? GraphTemplate
    : { ...GraphTemplate, kind: CompilationTemplateKind.MindMap };

  return {
    data: {
      templates: [template],
      total_entities: 20,
      returned_entities: 12,
    },
    loading: false,
    templates: [template],
    selectedTemplateId: template.template_id,
    selectedTemplate: template,
    isGraphKind,
    entityOptions: [],
    searchKeyword: '',
    graphSelectValue: 'Tokyo',
    highlightNodeId: 'Tokyo',
    handleSelectEntity: jest.fn(),
    handleNoMatchEnter: jest.fn(),
    handleSearchKeywordChange: jest.fn(),
    handleNodeClick: jest.fn(),
  };
}

describe('Representation graph layout', () => {
  it('uses the shared graph view with search, counts, fullscreen and node navigation', () => {
    render(<Representation graphSearch={createGraphSearch(true) as never} />);

    expect(screen.getByTestId('shared-graph-view')).toBeInTheDocument();
    expect(
      screen.queryByTestId('representation-renderer'),
    ).not.toBeInTheDocument();

    const props = mockGraphEditKnowledgeView.mock.calls.at(-1)![0];
    expect(props).toEqual(
      expect.objectContaining({
        searchValue: 'Tokyo',
        highlightNodeId: 'Tokyo',
        totalEntities: 20,
        returnedEntities: 12,
        onSelectEntity: expect.any(Function),
        onSearch: expect.any(Function),
        onNodeClick: expect.any(Function),
      }),
    );
  });

  it('keeps non-graph representations on the existing renderer', () => {
    render(<Representation graphSearch={createGraphSearch(false) as never} />);

    expect(screen.getByTestId('representation-search')).toBeInTheDocument();
    expect(screen.getByTestId('representation-renderer')).toBeInTheDocument();
    expect(screen.queryByTestId('shared-graph-view')).not.toBeInTheDocument();
  });
});

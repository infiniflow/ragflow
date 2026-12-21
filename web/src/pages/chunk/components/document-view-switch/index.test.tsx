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
import { fireEvent, render, screen } from '@testing-library/react';
import DocumentViewSwitch from '.';

const mockHandleTemplateChange = jest.fn();
const GraphTemplates = [
  {
    template_id: 'graph-432',
    template_name: 'graph-432',
    kind: CompilationTemplateKind.KnowledgeGraph,
  },
  {
    template_id: 'mind-map-1',
    template_name: 'mind-map-1',
    kind: CompilationTemplateKind.MindMap,
  },
];
const mockGraphSearch = {
  templates: GraphTemplates,
  selectedTemplateId: 'graph-432',
  handleTemplateChange: mockHandleTemplateChange,
};

jest.mock('@/components/document-preview', () => ({
  __esModule: true,
  default: () => <div data-testid="document-preview" />,
}));

jest.mock('@/pages/chunk/representation', () => ({
  __esModule: true,
  default: () => <div data-testid="representation-view" />,
}));

jest.mock('@/pages/chunk/representation/hooks/use-graph-entity-search', () => ({
  useGraphEntitySearch: () => mockGraphSearch,
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = () => {};
});

function renderDocumentViewSwitch() {
  return render(
    <DocumentViewSwitch
      fileType="txt"
      highlights={[]}
      setWidthAndHeight={jest.fn()}
      url="/document.txt"
    />,
  );
}

describe('DocumentViewSwitch', () => {
  beforeEach(() => {
    mockHandleTemplateChange.mockClear();
  });

  it('activates the current representation without opening the menu from preview', () => {
    renderDocumentViewSwitch();

    expect(screen.getByTestId('document-preview')).toBeInTheDocument();
    expect(screen.queryByTestId('representation-view')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('combobox'));

    expect(screen.getByRole('combobox')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.queryByText('mind-map-1')).not.toBeInTheDocument();
    expect(screen.getByTestId('representation-view')).toBeInTheDocument();
    expect(screen.queryByTestId('document-preview')).not.toBeInTheDocument();
    expect(mockHandleTemplateChange).not.toHaveBeenCalled();
  });

  it('opens the menu from the active representation and changes templates', () => {
    renderDocumentViewSwitch();

    fireEvent.click(screen.getByRole('combobox'));
    fireEvent.click(screen.getByRole('combobox'));

    expect(screen.getByRole('combobox')).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    fireEvent.click(screen.getByText('mind-map-1'));

    expect(mockHandleTemplateChange).toHaveBeenCalledWith('mind-map-1');
    expect(screen.getByTestId('representation-view')).toBeInTheDocument();
  });
});

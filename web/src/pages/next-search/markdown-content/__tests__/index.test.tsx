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

import MarkdownContent from '..';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-document-request', () => ({
  useFetchDocumentThumbnailsByIds: () => ({
    setDocumentIds: jest.fn(),
    data: {},
  }),
}));

jest.mock('react-syntax-highlighter', () => ({
  __esModule: true,
  default: () => null,
}));

// react-markdown and the remark/rehype packages are ESM-only and jest does
// not transform node_modules. The production pipeline wraps every text node in
// <custom-typography>; feed the content through that same component.
jest.mock('react-markdown', () => ({
  __esModule: true,
  default: ({ children, components }: any) => {
    const ReactLib = jest.requireActual('react');
    return ReactLib.createElement(
      components['custom-typography'],
      null,
      String(children),
    );
  },
}));

jest.mock('rehype-katex', () => jest.fn());
jest.mock('rehype-raw', () => jest.fn());
jest.mock('unist-util-visit-parents', () => ({ visitParents: jest.fn() }));
jest.mock('@/constants/markdown-remark-plugins', () => ({
  MarkdownRemarkPlugins: [],
}));
jest.mock('@/constants/markdown-rehype-plugins', () => ({
  RehypeSanitizeAssistantMarkdown: jest.fn(),
}));

jest.mock('@/components/svg-icon', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('@/components/image', () => ({
  __esModule: true,
  default: () => null,
  AuthenticatedImg: () => null,
}));

const Reference = {
  chunks: [
    { id: 'chunk-0', content: 'first', document_id: 'doc-0' },
    { id: 'chunk-1', content: 'second', document_id: 'doc-1' },
  ],
  doc_aggs: [],
  total: 2,
} as any;

const renderSummary = (
  content: string,
  { loading = false, reference = Reference } = {},
) =>
  render(
    <MarkdownContent
      content={content}
      loading={loading}
      reference={reference}
    />,
  );

const chipTexts = () =>
  screen.queryAllByRole('button').map((chip) => chip.textContent);

describe('Search summary citations', () => {
  it('numbers the markers that point at a retrieved chunk', () => {
    renderSummary('Second [ID:1], first [ID:0], old ##1$$, bare [0].');

    expect(chipTexts()).toEqual(['[2]', '[1]', '[2]', '[1]']);
  });

  it.each(['[2024]', '[2]', '[a]', '[face]', '[ID:7]'])(
    'keeps %s as text when no chunk matches it',
    (marker) => {
      const { container } = renderSummary(`Policy ${marker} applies [ID:0].`);

      expect(container).toHaveTextContent(`Policy ${marker} applies [1].`);
      expect(chipTexts()).toEqual(['[1]']);
    },
  );

  it('renders only explicit markers until the chunks arrive', () => {
    const { container } = renderSummary('Policy [2024] applies [ID:0].', {
      loading: true,
      reference: {} as any,
    });

    expect(container).toHaveTextContent('Policy [2024] applies [1].');
    expect(chipTexts()).toEqual(['[1]']);
  });
});

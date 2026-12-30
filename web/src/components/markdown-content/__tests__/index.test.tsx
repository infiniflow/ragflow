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

import { fireEvent, render, screen } from '@testing-library/react';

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

jest.mock('@/hooks/use-loading-pause', () => ({
  useLoadingPause: () => false,
}));

// Render the highlighter as a plain <pre>: the assertion targets the code
// string the component hands down, not the highlighting itself.
jest.mock('react-syntax-highlighter', () => ({
  __esModule: true,
  default: ({ children }: any) => {
    const ReactLib = jest.requireActual('react');
    return ReactLib.createElement('pre', null, children);
  },
}));

const mockMarkdownRender = jest.fn();

// react-markdown and the remark/rehype packages are ESM-only and jest does
// not transform node_modules, so the real parser cannot run here. This mock
// reproduces the one behavior the fix depends on: for code content the
// parser passes the source string through literally, entities intact.
jest.mock('react-markdown', () => ({
  __esModule: true,
  default: ({ children, components }: any) => {
    mockMarkdownRender(String(children));
    const ReactLib = jest.requireActual('react');
    return ReactLib.createElement(
      'pre',
      null,
      ReactLib.createElement(
        components.code,
        { className: 'language-text' },
        String(children),
      ),
    );
  },
}));

jest.mock('rehype-katex', () => jest.fn());
jest.mock('rehype-raw', () => jest.fn());
jest.mock('unist-util-visit-parents', () => ({ visitParents: jest.fn() }));
jest.mock('@/constants/markdown-remark-plugins', () => ({
  MarkdownRemarkPlugins: [],
  MarkdownRemarkPluginsLite: [],
}));
jest.mock('@/constants/markdown-rehype-plugins', () => ({
  RehypeSanitizeAssistantMarkdown: jest.fn(),
}));

describe('MarkdownContent', () => {
  it('renders > in code blocks instead of the &gt; entity', () => {
    // The message pipeline escapes standalone angle brackets and restores
    // them as entities; code content must decode them back at render time.
    const { container } = render(
      <MarkdownContent
        content={'```text\n│ 12,000 > 5,000 → 同意并向上推送\n```'}
        loading={false}
        reference={undefined as any}
      />,
    );

    expect(container.textContent).toContain('12,000 > 5,000');
    expect(container.textContent).not.toContain('&gt;');
  });

  it('does not re-render completed prefix blocks when reference chunks update', () => {
    mockMarkdownRender.mockClear();
    const initialRef = { chunks: [], doc_aggs: [], total: 0 };
    const { rerender } = render(
      <MarkdownContent
        content={'Paragraph one.\n\nParagraph two.'}
        loading={false}
        reference={initialRef as any}
      />,
    );

    expect(mockMarkdownRender).toHaveBeenCalledTimes(2);
    mockMarkdownRender.mockClear();

    // Updating reference chunks must NOT bust MarkdownSegmentView memoization.
    const nextRef = {
      chunks: [{ id: 'c1', content: 'chunk 1', document_id: 'd1' }],
      doc_aggs: [],
      total: 1,
    };
    rerender(
      <MarkdownContent
        content={'Paragraph one.\n\nParagraph two.'}
        loading={false}
        reference={nextRef as any}
      />,
    );

    expect(mockMarkdownRender).not.toHaveBeenCalled();
  });

  it('preserves literal <think> and <retrieving> tags as escaped text in structured mode', () => {
    mockMarkdownRender.mockClear();
    render(
      <MarkdownContent
        structured
        content={'Use <think>notes</think> and <retrieving>ctx</retrieving>.'}
        loading={false}
        reference={undefined as any}
      />,
    );

    const rendered = mockMarkdownRender.mock.calls.at(-1)?.[0] ?? '';
    expect(rendered).toContain('&lt;think&gt;notes&lt;/think&gt;');
    expect(rendered).toContain('&lt;retrieving&gt;ctx&lt;/retrieving&gt;');
  });

  it('preserves literal <think> tags inside code blocks in non-structured mode', () => {
    mockMarkdownRender.mockClear();
    render(
      <MarkdownContent
        content={'Inline `<think>` and:\n\n```xml\n<think>\n```'}
        loading={false}
        reference={undefined as any}
      />,
    );

    const combined = mockMarkdownRender.mock.calls.map((c) => c[0]).join('\n');
    expect(combined).toContain('`&lt;think&gt;`');
    expect(combined).toContain('&lt;think&gt;');
  });

  it('renders expanded completed reasoning disclosures through the citation-aware Markdown renderer', () => {
    mockMarkdownRender.mockClear();
    render(
      <MarkdownContent
        content={'<think>Checked [ID:0]</think>\n\nFinal answer'}
        loading={false}
        reference={undefined as any}
      />,
    );

    const toggle = screen
      .getByTestId('reasoning-segment-think')
      .querySelector('button[aria-expanded]') as HTMLButtonElement;
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    mockMarkdownRender.mockClear();

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    expect(mockMarkdownRender).toHaveBeenCalledWith(
      expect.stringContaining('Checked [ID:0]'),
    );
  });
});

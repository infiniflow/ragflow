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
import SyntaxHighlighter from 'react-syntax-highlighter';

import { MarkdownCode, MarkdownPre, MarkdownStreaming } from '../code';

jest.mock('react-syntax-highlighter', () => ({
  __esModule: true,
  default: Object.assign(
    jest.fn(() => null),
    {
      supportedLanguages: ['python', 'javascript'],
    },
  ),
}));

beforeEach(() => {
  jest.clearAllMocks();
});

it.each([
  { language: 'csv', code: 'city,population', streaming: false },
  { language: 'tsv', code: 'city\tpopulation', streaming: false },
  { language: 'unregistered', code: 'sample source', streaming: false },
  { language: 'python', code: 'print(1)', streaming: true },
  { language: 'python', code: 'x'.repeat(8_193), streaming: false },
  { language: 'python', code: 'x\n'.repeat(201), streaming: false },
])(
  'uses exact plain text for restricted code ($language, streaming=$streaming)',
  ({ language, code, streaming }) => {
    const { container } = render(
      <MarkdownStreaming.Provider value={streaming}>
        <MarkdownCode className={'language-' + language}>{code}</MarkdownCode>
      </MarkdownStreaming.Provider>,
    );

    expect(SyntaxHighlighter).not.toHaveBeenCalled();
    expect(container.querySelector('code')?.textContent).toBe(
      code.replace(/\n$/, ''),
    );
  },
);

it('highlights an explicit alias once when other content rerenders', () => {
  const { rerender } = render(
    <MarkdownCode className="language-py">print(1)</MarkdownCode>,
  );

  rerender(<MarkdownCode className="language-py">print(1)</MarkdownCode>);

  expect(SyntaxHighlighter).toHaveBeenCalledTimes(1);
  expect(jest.mocked(SyntaxHighlighter).mock.calls[0]?.[0]).toMatchObject({
    language: 'python',
    children: 'print(1)',
  });
});

it('retains the fenced code shell when a stream switches to highlighting', () => {
  const renderCode = (streaming: boolean) => (
    <MarkdownStreaming.Provider value={streaming}>
      <MarkdownPre>
        <MarkdownCode className="language-py">{'print(1)\n'}</MarkdownCode>
      </MarkdownPre>
    </MarkdownStreaming.Provider>
  );
  const { container, rerender } = render(renderCode(true));
  const shell = container.querySelector('pre');
  expect(shell).not.toBeNull();
  expect(shell?.classList.contains('p-2')).toBe(true);
  expect(shell?.textContent).toBe('print(1)');
  expect(SyntaxHighlighter).not.toHaveBeenCalled();

  rerender(renderCode(false));
  expect(container.querySelector('pre')).toBe(shell);
  expect(jest.mocked(SyntaxHighlighter).mock.calls[0]?.[0]).toMatchObject({
    PreTag: 'span',
    children: 'print(1)',
  });
});

it('highlights exactly 200 lines before the Markdown fence newline', () => {
  const { rerender } = render(
    <MarkdownPre>
      <MarkdownCode className="language-py">{'x\n'.repeat(200)}</MarkdownCode>
    </MarkdownPre>,
  );
  expect(SyntaxHighlighter).toHaveBeenCalledTimes(1);

  jest.clearAllMocks();
  rerender(
    <MarkdownPre>
      <MarkdownCode className="language-py">{'x\n'.repeat(201)}</MarkdownCode>
    </MarkdownPre>,
  );
  expect(SyntaxHighlighter).not.toHaveBeenCalled();
});

it('keeps ordinary inline code inline', () => {
  const { container } = render(<MarkdownCode>inline</MarkdownCode>);
  expect(container.querySelector('pre')).toBeNull();
  expect(container.querySelector('code')?.classList.contains('block')).toBe(
    false,
  );
});

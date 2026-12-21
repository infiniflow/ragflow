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
import { ReasoningSegment, splitReasoningSegments } from '../reasoning-segment';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

describe('splitReasoningSegments', () => {
  it('splits closed think blocks and following answer markdown', () => {
    const segments = splitReasoningSegments(
      '<think>Check table rows</think>\n\nFinal answer here.',
    );

    expect(segments).toEqual([
      { kind: 'think', text: 'Check table rows', closed: true },
      { kind: 'markdown', text: '\n\nFinal answer here.' },
    ]);
  });

  it('captures unclosed streaming think tags', () => {
    const segments = splitReasoningSegments('<think>Still reasoning...');

    expect(segments).toEqual([
      { kind: 'think', text: 'Still reasoning...', closed: false },
    ]);
  });

  it('handles retrieving tags alongside markdown', () => {
    const segments = splitReasoningSegments(
      '<retrieving>Searching docs</retrieving>Answer text',
    );

    expect(segments).toEqual([
      { kind: 'retrieving', text: 'Searching docs', closed: true },
      { kind: 'markdown', text: 'Answer text' },
    ]);
  });

  it('ignores literal <think> tags inside fenced code blocks and inline code spans', () => {
    const md = [
      'Inline `<think>` example.',
      '',
      '```xml',
      '<think>',
      '  <step>sample</step>',
      '```',
      '',
      'Visible paragraph after fence.',
    ].join('\n');

    expect(splitReasoningSegments(md)).toEqual([
      { kind: 'markdown', text: md },
    ]);
  });

  it('matches exact closing backtick run length for inline code spans', () => {
    const single = '`example ``` <think> text`\n\nVisible paragraph.';
    expect(splitReasoningSegments(single)).toEqual([
      { kind: 'markdown', text: single },
    ]);

    const double = 'Example: ``a```b ` <think>hidden</think> c`` done.';
    expect(splitReasoningSegments(double)).toEqual([
      { kind: 'markdown', text: double },
    ]);
  });

  it('ignores reasoning tags inside 4-space indented code blocks', () => {
    const md = 'Example:\n\n    <think>\n    sample\n\nVisible paragraph.';
    expect(splitReasoningSegments(md)).toEqual([
      { kind: 'markdown', text: md },
    ]);

    const retrieving =
      'Example:\n\n    <retrieving>\n    query\n\nVisible paragraph.';
    expect(splitReasoningSegments(retrieving)).toEqual([
      { kind: 'markdown', text: retrieving },
    ]);
  });

  it('preserves exact closing tag offsets when Unicode case-folding changes UTF-16 length', () => {
    expect(splitReasoningSegments('<think>İx</think>Answer')).toEqual([
      { kind: 'think', text: 'İx', closed: true },
      { kind: 'markdown', text: 'Answer' },
    ]);
  });

  it('stops inline backtick matching at blank-line paragraph boundaries', () => {
    const md = 'A `\n\n<think>checking</think>\n\nB `';
    expect(splitReasoningSegments(md)).toEqual([
      { kind: 'markdown', text: 'A `\n\n' },
      { kind: 'think', text: 'checking', closed: true },
      { kind: 'markdown', text: '\n\nB `' },
    ]);
  });

  it('ignores inline backtick fences, escaped backticks, and HTML comments', () => {
    expect(
      splitReasoningSegments('```sample```\n<think>checking</think>'),
    ).toEqual([
      { kind: 'markdown', text: '```sample```\n' },
      { kind: 'think', text: 'checking', closed: true },
    ]);

    expect(splitReasoningSegments('\\`<think>checking</think>\\`')).toEqual([
      { kind: 'markdown', text: '\\`' },
      { kind: 'think', text: 'checking', closed: true },
      { kind: 'markdown', text: '\\`' },
    ]);

    expect(
      splitReasoningSegments(
        '<!-- <think>hidden</think> --><think>real</think>Answer',
      ),
    ).toEqual([
      { kind: 'markdown', text: '<!-- <think>hidden</think> -->' },
      { kind: 'think', text: 'real', closed: true },
      { kind: 'markdown', text: 'Answer' },
    ]);

    const crlfFence =
      '~~~xml\r\n<think>literal</think>\r\n\r\nstill code\r\n~~~';
    expect(splitReasoningSegments(crlfFence)).toEqual([
      { kind: 'markdown', text: crlfFence },
    ]);
  });
});

describe('ReasoningSegment auto-collapse', () => {
  it('opens while unclosed & streaming, then auto-collapses once closed', () => {
    const { rerender } = render(
      <ReasoningSegment
        kind="think"
        text="Reasoning in progress"
        closed={false}
        loading
      />,
    );

    const toggle = screen
      .getByTestId('reasoning-segment-think')
      .querySelector('button[aria-expanded]') as HTMLButtonElement;
    expect(toggle).toHaveAttribute('aria-expanded', 'true');

    rerender(
      <ReasoningSegment
        kind="think"
        text="Reasoning complete"
        closed
        loading
      />,
    );

    expect(toggle).toHaveAttribute('aria-expanded', 'false');
  });

  it('preserves manual user expand after closing', () => {
    const { rerender } = render(
      <ReasoningSegment
        kind="think"
        text="Thought text"
        closed
        loading={false}
      />,
    );

    const toggle = screen
      .getByTestId('reasoning-segment-think')
      .querySelector('button[aria-expanded]') as HTMLButtonElement;
    expect(toggle).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');

    rerender(
      <ReasoningSegment
        kind="think"
        text="Thought text"
        closed
        loading={false}
      />,
    );
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
  });
});

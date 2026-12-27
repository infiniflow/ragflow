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

import { MessageType } from '@/constants/chat';
import type { IReference } from '@/interfaces/database/chat';
import {
  buildMessageListWithUuid,
  buildReferenceObject,
  decodeAngleBracketEntities,
  escapeUnmatchedAngleBrackets,
  mergeAnswerChunk,
  preprocessLaTeX,
  replaceThinkToSection,
  unescapeAngleBrackets,
} from '../chat';

describe('mergeAnswerChunk', () => {
  it.each([
    ['First fact. Second fact.', 'First fact.[ID:0] Second fact.[ID:1]'],
    ['A fact.[ID:0-1]', 'A fact.[ID:0][ID:1]'],
  ])('replaces %s with the final cited answer', (previous, answer) => {
    expect(mergeAnswerChunk(previous, { answer, final: true })).toBe(answer);
  });

  it('keeps streamed thinking when replacing the visible answer', () => {
    const streamed = [
      { start_to_think: true },
      { answer: 'Checking sources.' },
      { end_to_think: true },
      { answer: '## First fact. ' },
      { answer: 'Second fact.' },
    ].reduce(mergeAnswerChunk, '');
    expect(streamed).toBe(
      '<think>Checking sources.</think>\n\n## First fact. Second fact.',
    );
    const answer = mergeAnswerChunk(streamed, {
      answer: '## First fact.[ID:0] Second fact.[ID:1]',
      final: true,
    });

    expect(answer).toBe(
      '<think>Checking sources.</think>\n\n## First fact.[ID:0] Second fact.[ID:1]',
    );
    expect(mergeAnswerChunk(answer, { answer, final: true })).toBe(answer);
  });

  it.each(['', undefined])(
    'keeps the answer for an empty final chunk (%s)',
    (answer) => {
      const previous = '<think>Checking sources.</think>A fact.[ID:0]';
      expect(mergeAnswerChunk(previous, { answer, final: true })).toBe(
        previous,
      );
    },
  );

  it('accepts a single-shot final answer without duplicating a repeated one', () => {
    const chunk = { answer: 'A fact.[ID:0]', final: true };
    const answer = mergeAnswerChunk('', chunk);
    expect(answer).toBe(chunk.answer);
    expect(mergeAnswerChunk(answer, chunk)).toBe(answer);
  });
});

describe('preprocessLaTeX', () => {
  it('converts block \\[ \\] to $$ $$', () => {
    expect(preprocessLaTeX('\\[ x + y \\]')).toBe('$$x + y$$');
  });

  it('converts inline \\( \\) to $ $', () => {
    expect(preprocessLaTeX('\\( a \\)')).toBe('$a$');
  });

  it('does not cut block math at \\right] (Closes #13134)', () => {
    const content =
      '\\[ C_{seq}(y|x) = \\frac{1}{|y|} \\sum_{t=1}^{|y|} \\right] \\]';
    const result = preprocessLaTeX(content);
    expect(result).toContain('\\right]');
    expect(result).toContain('\\frac{1}{|y|}');
    expect(result).toBe(
      '$$ C_{seq}(y|x) = \\frac{1}{|y|} \\sum_{t=1}^{|y|} \\right] $$',
    );
  });

  it('does not cut inline math at \\big) or nested parens', () => {
    const content = '\\( f(x) + \\big) \\)';
    const result = preprocessLaTeX(content);
    expect(result).toContain('\\big)');
    expect(result).toBe('$ f(x) + \\big) $');
  });

  it('handles multiple block equations', () => {
    const content = 'First \\[ a \\] then \\[ b \\right] c \\]';
    const result = preprocessLaTeX(content);
    expect(result).toBe('First $$a$$ then $$ b \\right] c $$');
  });

  it('handles double-escaped inline LaTeX', () => {
    expect(preprocessLaTeX('\\\\(\\\\Delta = b^2\\\\)')).toBe(
      '$\\Delta = b^2$',
    );
  });

  it('handles double-escaped block LaTeX', () => {
    expect(preprocessLaTeX('\\\\[E = mc^2\\\\]')).toBe('$$E = mc^2$$');
  });

  it('decodes HTML entities', () => {
    expect(preprocessLaTeX('a &lt; b &amp; c &gt; d')).toBe('a < b & c > d');
  });

  it('handles mixed double-escaped delimiters with HTML entities', () => {
    expect(preprocessLaTeX('\\\\(x &lt; y\\\\)')).toBe('$x < y$');
  });

  it('passes through already correct single-escaped delimiters unchanged', () => {
    expect(preprocessLaTeX('\\(x = 1\\)')).toBe('$x = 1$');
  });

  it.each([
    ['inline code', "Run `grep '\\(1\\)' a.txt` now"],
    ['inline code with a longer fence', '``a ` \\(1\\)``'],
    ['a fenced block', "```bash\nsed 's/\\(1\\)/\\[2\\]/' a.txt\n```"],
    ['a tilde fence', '~~~\n\\(1\\)\n~~~'],
    ['an indented fence', '1. Step\n\n   ```\n   \\(1\\)\n   ```'],
    ['a fence that is still streaming', '```bash\ngrep \\(1\\)\n'],
    ['escaped brackets in code', '```js\nnew RegExp("\\\\[a\\\\]")\n```'],
    ['a fence containing an opening fence', '```\n```js\n\\(1\\)\n```'],
    ['a fence that opens on a list item', '- ```sh\n  # \\(1\\)\n  ```'],
    ['text that looks like a code marker', '\u27E8CODE0\u27E9 `x`'],
    ['a fence in a quote', '> ```sh\n> # \\(1\\)\n> ```'],
  ])('leaves %s unchanged', (_, content) => {
    expect(preprocessLaTeX(content)).toBe(content);
  });

  it('converts math around code', () => {
    expect(
      preprocessLaTeX('\\(1\\) `\\(2\\)` \\(3\\)\n```\n\\[4\\]\n```\n\\[5\\]'),
    ).toBe('$1$ `\\(2\\)` $3$\n```\n\\[4\\]\n```\n$$5$$');
  });

  it('does not treat unpaired backticks as code', () => {
    expect(preprocessLaTeX('a ` b \\(1\\)\n\nc ` d \\(2\\)')).toBe(
      'a ` b $1$\n\nc ` d $2$',
    );
  });

  it.each([
    ['escaped backticks', 'a \\` \\(1\\) \\`', 'a \\` $1$ \\`'],
    ['a longer closing fence', '~~~\na\n~~~~\n\\(1\\)', '~~~\na\n~~~~\n$1$'],
    [
      'a fence closed after a similar line',
      '~~~\n~~~text\n~~~\n\\(1\\)',
      '~~~\n~~~text\n~~~\n$1$',
    ],
    ['inline code with three backticks', '```x``` \\(1\\)', '```x``` $1$'],
    ['backticks in separate blocks', 'a `\n# \\(1\\)\nb `', 'a `\n# $1$\nb `'],
  ])('converts math next to %s', (_, content, expected) => {
    expect(preprocessLaTeX(content)).toBe(expected);
  });

  it('converts an equation that contains backticks', () => {
    expect(preprocessLaTeX('\\(1 + \\text{`x`}\\)')).toBe('$1 + \\text{`x`}$');
  });

  it('still decodes HTML entities in code', () => {
    expect(preprocessLaTeX('`a &lt; b &amp;&amp; c`')).toBe('`a < b && c`');
  });
});

describe('decodeAngleBracketEntities', () => {
  it('decodes the entities restored by unescapeAngleBrackets', () => {
    expect(decodeAngleBracketEntities('a &lt; b &gt; c')).toBe('a < b > c');
  });

  it('round-trips raw angle brackets through the escape helpers', () => {
    // Code renderers rely on this: unescapeAngleBrackets restores entities
    // (so prose parsing keeps <, > as text), and code content is literal,
    // so the entities must be decoded back at render time.
    const original = 'if (a > b) return a - b < c;';
    const escaped = unescapeAngleBrackets(
      escapeUnmatchedAngleBrackets(original),
    );
    expect(escaped).toBe('if (a &gt; b) return a - b &lt; c;');
    expect(decodeAngleBracketEntities(escaped)).toBe(original);
  });

  it('does not touch &amp; or double-encoded entities', () => {
    expect(decodeAngleBracketEntities('a &amp; b &amp;gt; c')).toBe(
      'a &amp; b &amp;gt; c',
    );
  });

  it.each(['', 'no entities here'])('passes through %j unchanged', (input) => {
    expect(decodeAngleBracketEntities(input)).toBe(input);
  });
});

describe('replaceThinkToSection', () => {
  it('drops an empty think section instead of rendering a bare strip', () => {
    expect(replaceThinkToSection('<think></think>Here is the answer.')).toBe(
      'Here is the answer.',
    );
  });

  it('drops a whitespace-only think section', () => {
    expect(replaceThinkToSection('<think>  \n </think>answer')).toBe('answer');
  });

  it('keeps a non-empty think section as a details block', () => {
    expect(replaceThinkToSection('<think>some reasoning</think>answer')).toBe(
      '<details class="think"><summary>Thinking...</summary>some reasoning</details>answer',
    );
  });

  it('uses the provided summary for non-empty sections', () => {
    expect(
      replaceThinkToSection('<think>reasoning</think>', 'Deep thought'),
    ).toBe(
      '<details class="think"><summary>Deep thought</summary>reasoning</details>',
    );
  });

  it('leaves text without think markers unchanged', () => {
    expect(replaceThinkToSection('plain answer')).toBe('plain answer');
  });
});

describe('message references', () => {
  it('preserves persisted references when assigning message ids', () => {
    const reference: IReference = { chunks: [], doc_aggs: [], total: 0 };
    const messages = buildMessageListWithUuid([
      { role: MessageType.Assistant, content: 'answer', reference },
    ]);
    expect(messages[0].id).toBeTruthy();
    expect(messages[0].reference).toBe(reference);
  });

  it('maps persisted citations and documents for the agent renderer', () => {
    const chunk = {
      id: 'chunk',
      content: null,
      citation_id: 'citation',
      document_id: 'document',
      document_name: 'Document',
      dataset_id: 'dataset',
      image_id: '',
      similarity: 1,
      vector_similarity: 1,
      term_similarity: 1,
      positions: [],
    };
    const document = { doc_id: 'document', doc_name: 'Document', count: 1 };
    const reference = buildReferenceObject({
      chunks: [chunk],
      doc_aggs: [document],
      total: 1,
    });
    expect(reference.chunks.citation).toBe(chunk);
    expect(reference.doc_aggs.document).toBe(document);
    expect(buildReferenceObject()).toEqual({ chunks: {}, doc_aggs: {} });
  });
});

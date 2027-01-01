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
import DOMPurify from 'dompurify';
import type { IReference } from '@/interfaces/database/chat';
import {
  buildMessageListWithUuid,
  buildReferenceObject,
  decodeAngleBracketEntities,
  escapeUnmatchedAngleBrackets,
  mergeAnswerChunk,
  preprocessLaTeX,
  replaceRetrievingToSection,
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
    const original = 'if (a > b) return a - b <c;';
    const escaped = unescapeAngleBrackets(
      escapeUnmatchedAngleBrackets(original),
    );
    expect(escaped).toBe('if (a > b) return a - b &lt;c;');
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

// The text pipeline of the assistant markdown renderers
// (components/next-markdown-content, components/markdown-content and
// pages/next-search/markdown-content).
const renderAssistantText = (content: string) => {
  const sanitized = DOMPurify.sanitize(escapeUnmatchedAngleBrackets(content), {
    ADD_TAGS: ['think', 'section', 'details', 'summary', 'retrieving'],
    ADD_ATTR: ['class'],
  });
  return unescapeAngleBrackets(
    escapeUnmatchedAngleBrackets(
      preprocessLaTeX(
        replaceRetrievingToSection(replaceThinkToSection(sanitized, 'Thought')),
      ),
    ),
  );
};

describe('angle brackets in assistant text (#23551)', () => {
  it.each([
    [
      '<think>Check whether U<Ue holds first.</think>\n\nThe limit is 90 μm [ID:1].',
      '<details class="think"><summary>Thought</summary>Check whether U&lt;Ue holds first.</details>\n\nThe limit is 90 μm [ID:1].',
    ],
    [
      '<think>Speed classes: 100<n≤250, 250<n≤375 r/min.</think>\n\nVertical: 110 μm.',
      '<details class="think"><summary>Thought</summary>Speed classes: 100&lt;n≤250, 250&lt;n≤375 r/min.</details>\n\nVertical: 110 μm.',
    ],
    [
      '<think>Check whether U<Ue</think>\n\nCheck whether U<Ue',
      '<details class="think"><summary>Thought</summary>Check whether U&lt;Ue</details>\n\nCheck whether U&lt;Ue',
    ],
  ])('keeps the answer out of the think block: %j', (content, expected) => {
    expect(renderAssistantText(content)).toBe(expected);
  });

  it.each([
    [
      'When U<Ue and x>3, the limit is 0.05 mm.',
      'When U&lt;Ue and x>3, the limit is 0.05 mm.',
    ],
    [
      'When U<Ue, use table 4.\n\n## Shaft runout\n\n- n>750: separate rule.',
      'When U&lt;Ue, use table 4.\n\n## Shaft runout\n\n- n>750: separate rule.',
    ],
    ['List<Map<String, Object>> list', 'List&lt;Map&lt;String, Object>> list'],
    ['for (i<n && j>m) { swap(); }', 'for (i&lt;n && j>m) { swap(); }'],
    [
      '```c\nif (a<b && c>d) { run(); }\n```',
      '```c\nif (a&lt;b && c>d) { run(); }\n```',
    ],
    ['a <!b and c> d', 'a &lt;!b and c> d'],
    ['x<a/b>y', 'x&lt;a/b>y'],
    ['a </b and c> d', 'a &lt;/b and c> d'],
    ['A<B and C>D; <B>x</B>', 'A&lt;B and C>D; <b>x</b>'],
    [
      '<configuration><name>x</name></configuration>',
      '&lt;configuration>&lt;name>x&lt;/name>&lt;/configuration>',
    ],
    ['Use &lt;b&gt; for bold.', 'Use &lt;b> for bold.'],
  ])('shows %j literally', (content, expected) => {
    expect(renderAssistantText(content)).toBe(expected);
  });

  it('keeps the code text intact for the code renderers', () => {
    const code = 'if (a<b && c>d) { run(); }';
    expect(decodeAngleBracketEntities(renderAssistantText(code))).toBe(code);
  });

  it('leaves a Markdown autolink for the Markdown parser', () => {
    expect(
      renderAssistantText('See <https://example.com/docs> for details.'),
    ).toBe('See <https://example.com/docs> for details.');
  });

  it.each([
    [
      'H<sub>2</sub>O, x<sup>2</sup><br>next line',
      'H<sub>2</sub>O, x<sup>2</sup><br>next line',
    ],
    ['<b>bold</b> and <i>italic</i>', '<b>bold</b> and <i>italic</i>'],
    [
      '<table><tr><td>90</td></tr></table>',
      '<table><tbody><tr><td>90</td></tr></tbody></table>',
    ],
    [
      '<table><tr><td>a < b</td></tr></table>',
      '<table><tbody><tr><td>a < b</td></tr></tbody></table>',
    ],
    [
      '<b>Note:</b> when U<Ue, see <a href="https://example.com">table 4</a>.',
      '<b>Note:</b> when U&lt;Ue, see <a href="https://example.com">table 4</a>.',
    ],
    [
      '<think>Compare <b>A</b> and <i>B</i>.</think>\n\nDone.',
      '<details class="think"><summary>Thought</summary>Compare <b>A</b> and <i>B</i>.</details>\n\nDone.',
    ],
    ['<p>first paragraph', '<p>first paragraph</p>'],
    ['one<br/>two<hr />three', 'one<br>two<hr>three'],
    ['When n<375 and x>3.', 'When n<375 and x>3.'],
    ['$a < b$, a <-> b, a <= b', '$a < b$, a <-> b, a <= b'],
    ['$a < b$ and $c > d$', '$a < b$ and $c > d$'],
    ['$0 < x < 1$', '$0 < x < 1$'],
    ['&gt; not a quote', '&gt; not a quote'],
    ['line\n> not a quote', 'line\n&gt; not a quote'],
    ['<!-- note -->Visible', 'Visible'],
    ['<main>Content</main>', '<main>Content</main>'],
    ['<article>Body</article>', '<article>Body</article>'],
    ['<nav>Menu</nav>', '<nav>Menu</nav>'],
    ['<footer>End</footer>', '<footer>End</footer>'],
    ['  > indented quote', '  &gt; indented quote'],
    ['<br>\n> quote', '<br>\n&gt; quote'],
    ['<br>> mid', '<br>> mid'],
    [
      '<a href="https://example.com" title="a<b">link</a>',
      '<a href="https://example.com" title="a<b">link</a>',
    ],
    [
      '<img src="a.png" alt="a > b"> caption',
      '<img src="a.png" alt="a > b"> caption',
    ],
  ])('keeps rendering %j as before', (content, expected) => {
    expect(renderAssistantText(content)).toBe(expected);
  });
});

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
import { getAgentCopyText } from '../agent-copy';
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

describe('getAgentCopyText', () => {
  const reference: IReference = {
    chunks: ['0000123456789012', 'b3e178620da1fc42'].map((id, index) => ({
      id,
      document_id: String(index),
      document_name: id,
      content: null,
      dataset_id: '',
      image_id: '',
      similarity: 1,
      vector_similarity: 1,
      term_similarity: 1,
      positions: [],
    })),
    doc_aggs: [
      { doc_id: '1', doc_name: 'B', count: 1, url: 'https://example.org/b' },
      { doc_id: '0', doc_name: 'A', count: 1, url: 'https://example.org/a' },
    ],
    total: 2,
  };

  it('lists each cited marker once in answer order', () => {
    const text = 'First [ID:1], then [0], again [ID:1].';
    expect(getAgentCopyText(text, reference)).toBe(
      text +
        '\n\n- [ID:1] <https://example.org/b>\n- [0] <https://example.org/a>',
    );
  });

  it('keeps SQL table markers in the answer and lists their canonical links once', () => {
    const text = '| Result |\n| --- |\n| Row ##1$$ |\n\nAlso ##0$$ and [ID:1].';
    expect(getAgentCopyText(text, reference)).toBe(
      text +
        '\n\n- [ID:1] <https://example.org/b>\n- [ID:0] <https://example.org/a>',
    );
  });

  it('includes sources from referenced footnotes after the main text', () => {
    const text = 'Fact [^1] and [ID:1].\n\n[^1]: [ID:0]';
    expect(getAgentCopyText(text, reference)).toBe(
      text +
        '\n\n- [ID:1] <https://example.org/b>\n- [ID:0] <https://example.org/a>',
    );
  });

  it('ignores unused footnotes and literal markers in referenced notes', () => {
    const text =
      'Fact [^1].\n\n[^1]: Example `[ID:1]`.\n\n[^2]: Unused [ID:0].';
    expect(getAgentCopyText(text, reference)).toBe(text);
  });

  it.each([
    ['```python\nprint(1)', '```'],
    ['````js\n```', '````'],
    ['  ~~~~sql\r\nSELECT 1\r\n    ~~~~', '~~~~'],
    ['~~~', '~~~'],
    ['```\n```\n~~~js\n[ID:1]', '~~~'],
    ['$$\nx[1]', '$$'],
  ])(
    'closes a trailing open fence before the source list in %j',
    (block, fence) => {
      const text = 'Fact [ID:0].\n\n' + block;
      expect(getAgentCopyText(text, reference)).toBe(
        text + '\n' + fence + '\n\n- [ID:0] <https://example.org/a>',
      );
    },
  );

  it.each([
    '```js\n[ID:1]\n  ````',
    '~~~sql\r\n[ID:1]\r\n~~~',
    '    ```\n    [ID:1]',
    '> ```python\n> [ID:1]',
    '- ```js\n  [ID:1]',
    '$$\nx[1]\n$$',
  ])('leaves closed or contained blocks alone in %j', (block) => {
    const text = 'Fact [ID:0].\n\n' + block;
    expect(getAgentCopyText(text, reference)).toBe(
      text + '\n\n- [ID:0] <https://example.org/a>',
    );
  });

  it('leaves an unfinished fence untouched without a usable source', () => {
    const text = 'Unknown [ID:99].\n\n```js\n[ID:1]';
    expect(getAgentCopyText(text, reference)).toBe(text);
  });

  it('uses the original fence offset after normalizing a legacy marker', () => {
    const text = 'Fact ##0$$.\n\n~~~js\n[ID:1]';
    expect(getAgentCopyText(text, reference)).toBe(
      text + '\n~~~\n\n- [ID:0] <https://example.org/a>',
    );
  });

  it.each([
    '<!-- note',
    '<PRE class="code">example',
    '  <textarea>\nnotes',
    '<style>\n.note {}',
    '<script type="application/json">\n{}',
    '<?processing',
    '<!DOCTYPE html',
    '<![CDATA[text >',
    '<div><pre>partial',
    '<div><script type="application/json">{}',
    '<div>\n<style>.note {}',
    '<section><textarea>draft',
    '<div><code>partial',
  ])('puts sources first without completing unfinished HTML in %j', (html) => {
    const text = 'Fact [ID:0].\n\n' + html;
    expect(getAgentCopyText(text, reference)).toBe(
      '- [ID:0] <https://example.org/a>\n\n' + text,
    );
  });

  it.each([
    '<!-- done -->',
    '<pre>example</PRE>',
    '<textarea>done</textarea>',
    '<style></style>',
    '<script type="application/json">{}</script>',
    '<?processing?>',
    '<!DOCTYPE html>',
    '<![CDATA[text]]>',
    '<div>',
    '<details>',
    '<div><pre>done</pre></div>',
    '<div><script type="application/json">{}</script></div>',
    '<div title="&lt;script&gt;">plain text</div>',
  ])('keeps a blank-line boundary after %j', (html) => {
    const text = 'Fact [ID:0].\n\n' + html;
    expect(getAgentCopyText(text, reference)).toBe(
      text + '\n\n- [ID:0] <https://example.org/a>',
    );
  });

  it.each(['style', 'script', 'iframe', 'title', 'template', 'textarea'])(
    'ignores the contents of <%s> but keeps following citations',
    (tag) => {
      const text = `<${tag}>[ID:0]</${tag}> Real [ID:1]`;
      expect(getAgentCopyText(text, reference)).toBe(
        text + '\n\n- [ID:1] <https://example.org/b>',
      );
    },
  );

  it.each([
    'Example: ``[ID:0]``.',
    '```a ` b [ID:0]```',
    'Example: ``a ` b\n##0$$``.',
    'Example:\n\n    [ID:0]',
    'Example:\n\n\t[ID:0]',
    '    [ID:0]',
    '>     [ID:0]',
    '````js\n```\n[ID:0]\n````',
    '~~~\n##0$$\n~~~',
  ])('ignores code but keeps a following citation in %j', (example) => {
    const text = example + '\n\nSee [ID:1].';
    expect(getAgentCopyText(text, reference)).toBe(
      text.trim() + '\n\n- [ID:1] <https://example.org/b>',
    );
  });

  it('resolves opaque IDs in saved messages and skips hidden or missing citations', () => {
    const text = 'Answer [ID:0000123456789012] [ID:99]';
    expect(
      getAgentCopyText(
        '<think>[ID:b3e178620da1fc42]</think>' + text,
        buildReferenceObject(reference),
      ),
    ).toBe(text + '\n\n- [ID:0000123456789012] <https://example.org/a>');
  });

  it('keeps a valid source when another citation has no URL', () => {
    const text = 'See [ID:b3e178620da1fc42] and [ID:0].';
    const doc_aggs = [reference.doc_aggs[0]];
    expect(getAgentCopyText(text, { ...reference, doc_aggs })).toBe(
      text + '\n\n- [ID:b3e178620da1fc42] <https://example.org/b>',
    );
  });

  it('leaves code and existing Markdown links alone', () => {
    const text =
      '`items[0]` and [1](https://example.com/wiki_(A))\n\n```\n[ID:0]\n```';
    expect(getAgentCopyText(text, reference)).toBe(text);
  });

  it('skips nested markers in link labels and image descriptions', () => {
    const text =
      '[read [ID:0]](https://example.org) ![figure ##1$$](image.png)';
    expect(getAgentCopyText(text, reference)).toBe(text);
  });

  it.each([
    'Example <code>[ID:0]</code>.',
    'Read <a href="/docs"><strong>##0$$</strong></a>.',
    '<pre>[ID:0]</pre>',
    '<div title="[ID:0]"><!-- [ID:0] --><script>[ID:0]</script></div>',
    'Split [ID:<code>0</code>] and [ID:<a href="/">0</a>].',
    'Math \\[ID:0\\].',
  ])('ignores non-prose markers in %j', (text) => {
    expect(getAgentCopyText(text, reference)).toBe(text);
  });

  it('finds citations in HTML block text in order, excluding code and links', () => {
    const text =
      '<div><code>[ID:0]</code><a href="/">[0]</a>Answer [ID:1] <b>##0$$</b></div>';
    expect(getAgentCopyText(text, reference)).toBe(
      text +
        '\n\n- [ID:1] <https://example.org/b>\n- [ID:0] <https://example.org/a>',
    );
  });

  it('matches escaped brackets without changing the original Markdown', () => {
    const text = 'Answer \\[ID:0] and \\[ID:1].';
    expect(getAgentCopyText(text, reference)).toBe(
      text +
        '\n\n- [ID:0] <https://example.org/a>\n- [ID:1] <https://example.org/b>',
    );
  });

  it.each([
    'Answer &#91;ID:0&#93;.',
    'Answer &lbrack;ID:0&rbrack;.',
    '<p>Answer &#x5b;ID:0&#x5d;.</p>',
  ])('resolves entity-encoded citations without rewriting %j', (text) => {
    expect(getAgentCopyText(text, reference)).toBe(
      text + '\n\n- [ID:0] <https://example.org/a>',
    );
  });

  it('keeps entity-encoded markers in code, links and math literal', () => {
    const marker = '&#91;ID:0&#93;';
    const text = `<code>${marker}</code> <a href="/">${marker}</a> $${marker}$`;
    expect(getAgentCopyText(text, reference)).toBe(text);
  });

  it.each([
    'Math $\\[ID:0]$.',
    'Math $x[0]$ and $$[ID:0]$$.',
    '$$\n[ID:0]\n$$',
    'Formula:\n$$$\nx\n\n[ID:0]\n$$$$',
    'Math \\(x[0]\\).',
    '\\[\nx[0]\n\\]',
    'Split [ID:$x$0].',
  ])('excludes math but keeps the prose citation after %j', (example) => {
    const text = example + '\n\nSee \\[ID:1].';
    expect(getAgentCopyText(text, reference)).toBe(
      text + '\n\n- [ID:1] <https://example.org/b>',
    );
  });

  it('preserves citations between escaped dollar signs', () => {
    const text = 'Costs \\$5 [ID:0] to \\$10.';
    expect(getAgentCopyText(text, reference)).toBe(
      text + '\n\n- [ID:0] <https://example.org/a>',
    );
  });

  it('does not start math in code or hide a citation after an unmatched dollar', () => {
    const text = 'Use `$` for dollars. Pay $5 [ID:0].';
    expect(getAgentCopyText(text, reference)).toBe(
      text + '\n\n- [ID:0] <https://example.org/a>',
    );
  });

  it.each([2, 4096])(
    'keeps an unmatched run of %i dollars literal',
    (width) => {
      const text = 'Math ' + '$'.repeat(width) + '[ID:0]$.';
      expect(getAgentCopyText(text, reference)).toBe(
        text + '\n\n- [ID:0] <https://example.org/a>',
      );
    },
  );

  it('waits for an equally wide closing run even in long inline math', () => {
    const text = 'Math $$x $ [ID:0]' + 'y'.repeat(8192) + '$$ and [ID:1].';
    expect(getAgentCopyText(text, reference)).toBe(
      text + '\n\n- [ID:1] <https://example.org/b>',
    );
  });

  it('keeps the answer unchanged without a usable source URL', () => {
    const text = 'Answer [ID:0]';
    expect(getAgentCopyText('<think>hidden</think>' + text)).toBe(text);
    for (const url of [
      undefined,
      '/files/1',
      'javascript:alert(1)',
      'https://',
      'https://[',
      'https://user:pass@example.org',
      'https://example.org/a\n- [0] <https://example.org/b>',
    ]) {
      const doc = { ...reference.doc_aggs[1], url };
      expect(getAgentCopyText(text, { ...reference, doc_aggs: [doc] })).toBe(
        text,
      );
    }
  });
});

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

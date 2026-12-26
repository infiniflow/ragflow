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

import { splitMarkdownBlocks } from '../split-markdown-blocks';

describe('splitMarkdownBlocks', () => {
  it('splits paragraphs and tables on blank lines', () => {
    const md = [
      '第一段结论：查不到 LB99 号柱。',
      '',
      '| 编号 | 型号 |',
      '| --- | --- |',
      '| LB1 | GH280B/8.0 |',
      '',
      '补充说明：存在无前缀 99 号柱。',
    ].join('\n');

    expect(splitMarkdownBlocks(md)).toEqual([
      '第一段结论：查不到 LB99 号柱。',
      '| 编号 | 型号 |\n| --- | --- |\n| LB1 | GH280B/8.0 |',
      '补充说明：存在无前缀 99 号柱。',
    ]);
  });

  it('never splits blank lines inside fenced code blocks', () => {
    const md = [
      '前导说明',
      '',
      '```ts',
      'const a = 1;',
      '',
      'const b = 2;',
      '```',
      '',
      '后续说明',
    ].join('\n');

    expect(splitMarkdownBlocks(md)).toEqual([
      '前导说明',
      '```ts\nconst a = 1;\n\nconst b = 2;\n```',
      '后续说明',
    ]);
  });

  it('keeps unclosed streaming code fences intact as a single trailing block', () => {
    const md = '说明文字\n\n```python\ndef foo():\n\n    return 1';

    expect(splitMarkdownBlocks(md)).toEqual([
      '说明文字',
      '```python\ndef foo():\n\n    return 1',
    ]);
  });

  it('never splits blank lines inside display math blocks', () => {
    const md = '公式如下：\n\n$$\na = b\n\nc = d\n$$\n\n结论。';

    expect(splitMarkdownBlocks(md)).toEqual([
      '公式如下：',
      '$$\na = b\n\nc = d\n$$',
      '结论。',
    ]);
  });

  it('keeps content intact when reference-style link definitions are present', () => {
    const md = 'See [docs][1].\n\n[1]: https://example.com';

    expect(splitMarkdownBlocks(md)).toEqual([md]);
  });

  it('keeps loose ordered lists and indented sub-items in one block while splitting following paragraphs', () => {
    const md = [
      '1. 第一项',
      '',
      '   - 缩进说明',
      '',
      '2. 第二项',
      '',
      '总结段落。',
    ].join('\n');

    expect(splitMarkdownBlocks(md)).toEqual([
      '1. 第一项\n\n   - 缩进说明\n\n2. 第二项',
      '总结段落。',
    ]);
  });

  it('keeps multi-paragraph blockquotes intact while splitting following paragraphs', () => {
    const md = ['> 第一段引用', '', '> 第二段引用', '', '正文内容。'].join(
      '\n',
    );

    expect(splitMarkdownBlocks(md)).toEqual([
      '> 第一段引用\n\n> 第二段引用',
      '正文内容。',
    ]);
  });

  it('ignores <table> and <details> mentions inside inline backtick code spans', () => {
    const md = [
      'Use `<table>` or `<details>` carefully in raw HTML.',
      '',
      'Second paragraph should still split into its own block.',
    ].join('\n');

    expect(splitMarkdownBlocks(md)).toEqual([
      'Use `<table>` or `<details>` carefully in raw HTML.',
      'Second paragraph should still split into its own block.',
    ]);
  });

  it('recognizes reference definitions without whitespace after the colon', () => {
    const md = 'Read [docs].\n\n[docs]:https://example.com';

    expect(splitMarkdownBlocks(md)).toEqual([md]);
  });

  it('keeps supported raw HTML containers intact across blank lines', () => {
    const md = 'Intro\n\n<ul>\n\n<li>one</li>\n\n</ul>\n\nOutro';

    expect(splitMarkdownBlocks(md)).toEqual([
      'Intro',
      '<ul>\n\n<li>one</li>\n\n</ul>',
      'Outro',
    ]);
  });

  it('preserves blank lines inside 4-space indented code blocks', () => {
    const md = 'Example:\n\n    first\n\n    second\n\nDone.';

    expect(splitMarkdownBlocks(md)).toEqual([
      'Example:',
      '    first\n\n    second',
      'Done.',
    ]);
  });

  it('keeps multi-line HTML comments spanning blank lines intact', () => {
    const md = '<!--\n\ninternal note\n\n-->\n\nAnswer text.';

    expect(splitMarkdownBlocks(md)).toEqual([
      '<!--\n\ninternal note\n\n-->',
      'Answer text.',
    ]);
  });

  it('keeps display-math fences longer than two dollars intact across blank lines', () => {
    const md = 'Intro\n\n$$$\nx = 1\n\ny = 2\n$$$\n\nOutro';

    expect(splitMarkdownBlocks(md)).toEqual([
      'Intro',
      '$$$\nx = 1\n\ny = 2\n$$$',
      'Outro',
    ]);
  });

  it('keeps semantic HTML containers like <article> intact across blank lines', () => {
    const md = 'Intro\n\n<article>\n\n<p>one</p>\n\n</article>\n\nOutro';

    expect(splitMarkdownBlocks(md)).toEqual([
      'Intro',
      '<article>\n\n<p>one</p>\n\n</article>',
      'Outro',
    ]);
  });

  it('does not close a fenced code block on a tab-indented fence marker', () => {
    const md = '~~~\n\t~~~\n\nstill code\n~~~\n\nAfter';

    expect(splitMarkdownBlocks(md)).toEqual([
      '~~~\n\t~~~\n\nstill code\n~~~',
      'After',
    ]);
  });

  it('preserves display math blocks whose opening fence carries metadata', () => {
    const md = 'Intro\n\n$$ label\nx = 1\n\ny = 2\n$$\n\nOutro';

    expect(splitMarkdownBlocks(md)).toEqual([
      'Intro',
      '$$ label\nx = 1\n\ny = 2\n$$',
      'Outro',
    ]);
  });

  it('keeps blockquote-nested reference definitions in the same document', () => {
    const md = 'Read [docs].\n\n> [docs]: /guide';

    expect(splitMarkdownBlocks(md)).toEqual([md]);
  });

  it('handles double-backslash display math, EOL list markers, and inline triple-backticks', () => {
    expect(
      splitMarkdownBlocks('Intro\n\n\\\\[\na = 1\n\nb = 2\n\\\\]\n\nOutro'),
    ).toEqual(['Intro', '\\\\[\na = 1\n\nb = 2\n\\\\]', 'Outro']);

    expect(splitMarkdownBlocks('-\n  first\n\n  second\n\nOutro')).toEqual([
      '-\n  first\n\n  second',
      'Outro',
    ]);

    expect(splitMarkdownBlocks('```sample```\n\nNext paragraph')).toEqual([
      '```sample```',
      'Next paragraph',
    ]);

    const crlfFence =
      '~~~xml\r\n<think>literal</think>\r\n\r\nstill code\r\n~~~\r\n\r\nAfter';
    expect(splitMarkdownBlocks(crlfFence)).toEqual([
      '~~~xml\r\n<think>literal</think>\r\n\r\nstill code\r\n~~~\r',
      'After',
    ]);
  });
});

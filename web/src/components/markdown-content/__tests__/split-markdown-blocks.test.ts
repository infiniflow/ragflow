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
});

import {
  escapeUnmatchedAngleBrackets,
  removeThinkSection,
  replaceThinkToSection,
  unescapeAngleBrackets,
} from '../chat';

it('keeps an unclosed reasoning section collapsible', () => {
  expect(replaceThinkToSection('<think>暂时分析中', '思考')).toBe(
    '<details class="think"><summary>思考</summary>暂时分析中</details>',
  );
});

it.each(['===', '~~~'])(
  'does not consume the text after a fenced think example',
  (fence) => {
    const marker = fence === '===' ? String.fromCharCode(96).repeat(3) : fence;
    const content = [marker + 'html', '<think>', marker, '示例后的正文'].join(
      '\n',
    );
    expect(replaceThinkToSection(content)).toBe(content);
    expect(removeThinkSection(content)).toBe(content);
    expect(unescapeAngleBrackets(escapeUnmatchedAngleBrackets(content))).toBe(
      content.replace('<think>', '&lt;think&gt;'),
    );
  },
);

it.each([
  '- ~~~xml\n  <think>\n  ~~~\n\n正文',
  '10. ~~~xml\n    <think>\n    ~~~\n\n正文',
  '> ~~~xml\n> <think>\n> ~~~\n\n正文',
  '> - ~~~xml\n>   <think>\n>   ~~~\n\n正文',
  '- ~~~xml\n  > <think>\n  ~~~\n\n正文',
  '- ~~~xml\n\t<think>\n  ~~~\n\n正文',
  '- > ~~~xml\n  > <think>\n  > ~~~\n\n正文',
  '10. > ~~~xml\n    > <think>\n    > ~~~\n\n正文',
  '> - > ~~~xml\n>   > <think>\n>   > ~~~\n\n正文',
  '> ~~~xml\n> <think>\n\n正文',
])('leaves think tags literal in nested fences: %s', (content) => {
  expect(replaceThinkToSection(content)).toBe(content);
  expect(removeThinkSection(content)).toBe(content);
  const escaped = unescapeAngleBrackets(escapeUnmatchedAngleBrackets(content));
  expect(escaped).toContain('&lt;think&gt;');
  expect(escaped).toContain('正文');
});

it('recognizes real thinking after a fence that ended with its list item', () => {
  const content = '- ~~~xml\n  <think>\n\n<think>实际思考</think>\n正文';
  expect(replaceThinkToSection(content)).toContain(
    '<details class="think"><summary>Thinking...</summary>实际思考</details>',
  );
});

it('ends a fence on list outdent when its opener was a continuation line', () => {
  const item = '- 一项说明\n\n  ~~~xml\n  <think>\n\n';
  const content = item + '<think>实际思考</think>\n\n正文';
  expect(replaceThinkToSection(content)).toBe(
    item +
      '<details class="think"><summary>Thinking...</summary>实际思考</details>\n\n正文',
  );
  expect(removeThinkSection(content)).toBe(item + '\n\n正文');
});

it('recognizes thought outside the list when the fence followed a Tab', () => {
  const prefix = '-\t~~~xml\n  ';
  const content = prefix + '<think>实际思考</think>\n\n正文';
  expect(replaceThinkToSection(content)).toBe(
    prefix +
      '<details class="think"><summary>Thinking...</summary>实际思考</details>\n\n正文',
  );
  expect(removeThinkSection(content)).toBe(prefix + '\n\n正文');
});

it('does not close a real reasoning block at a fenced example', () => {
  const text = '<think>解释如下\n~~~xml\n</think>\n~~~\n说明</think>\n正文';
  expect(replaceThinkToSection(text, '思考')).toBe(
    '<details class="think"><summary>思考</summary>解释如下\n~~~xml\n</think>\n~~~\n说明</details>\n正文',
  );
});

it('protects an unfinished tag without consuming later prose', () => {
  expect(
    unescapeAngleBrackets(
      escapeUnmatchedAngleBrackets('<b\n不能丢失的正文\n> <em>合法标签</em>'),
    ),
  ).toBe('&lt;b\n不能丢失的正文\n&gt; <em>合法标签</em>');
});

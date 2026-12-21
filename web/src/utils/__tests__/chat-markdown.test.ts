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
import {
  buildMessageListWithUuid,
  escapeUnmatchedAngleBrackets,
  mergeAnswerChunk,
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

it('keeps the final answer outside a fence left open by streamed reasoning', () => {
  const content = [
    { start_to_think: true },
    { answer: 'Source checks.\n\n~~~xml\n</think>\n' },
    { end_to_think: true },
    { answer: 'Initial answer.' },
    { final: true, answer: 'Final answer.' },
  ].reduce(mergeAnswerChunk, '');

  expect(removeThinkSection(content)).toBe('Final answer.');
  expect(replaceThinkToSection(content, 'Thinking')).toBe(
    '<details class="think"><summary>Thinking</summary>Source checks.\n\n~~~xml\n</think>\n~~~\n</details>\n\nFinal answer.',
  );
});

it('does not preserve literal fence tags as streamed reasoning on final replacement', () => {
  const previous = '~~~xml\n<think>Only a code example</think>\n~~~';
  expect(
    mergeAnswerChunk(previous, { final: true, answer: 'Final answer.' }),
  ).toBe('Final answer.');
});

it.each([
  '- - -\n  ~~~xml\n<think>literal</think>\n  ~~~\n\n正文',
  '> ~~~xml\r\n> <think>literal</think>\r\n> ~~~\r\n\r\n正文',
])(
  'preserves fenced examples across thematic breaks and CRLF: %s',
  (content) => {
    expect(removeThinkSection(content)).toBe(content);
    expect(replaceThinkToSection(content)).toBe(content);
  },
);

it.each([
  '<a\nhref="https://example.com">link</a>',
  '<a title="Source"\r\nhref="https://example.com"\r\n>link</a>',
])('preserves complete tags with a multiline attribute: %s', (content) => {
  expect(unescapeAngleBrackets(escapeUnmatchedAngleBrackets(content))).toBe(
    content,
  );
});

it('retains prose after an unfinished tag on a preceding line', () => {
  const content = '<b\nAdditional prose stays visible.\n> <em>aside</em>';
  expect(unescapeAngleBrackets(escapeUnmatchedAngleBrackets(content))).toBe(
    '&lt;b\nAdditional prose stays visible.\n&gt; <em>aside</em>',
  );
});

it.each([
  'Reasoning\n~~~xml\nexample\n~~~',
  'Reasoning\n~~~xml\nexample\n',
  'Reasoning\r\n~~~xml\r\nexample\r\n~~~',
])('keeps the end event off the delimiter line for %j', (reasoning) => {
  const streamed = [
    { start_to_think: true },
    { answer: reasoning },
    { end_to_think: true },
    { answer: 'Draft answer.' },
  ].reduce(mergeAnswerChunk, '');

  expect(removeThinkSection(streamed)).toBe('Draft answer.');
  const completed = mergeAnswerChunk(streamed, {
    answer: 'Final answer.',
    final: true,
  });
  expect(removeThinkSection(completed)).toBe('Final answer.');
  expect(replaceThinkToSection(completed)).toContain(
    '</details>\n\nFinal answer.',
  );
  expect(replaceThinkToSection(completed)).toContain('example');
});

it.each([
  '<think>Reasoning\n~~~xml\nexample\n</think>Final answer.',
  '<think>Reasoning\n~~~xml\nexample\n~~~</think>Final answer.',
])('recovers the answer when loading a saved legacy reply: %j', (content) => {
  const [message] = buildMessageListWithUuid([
    { id: 'stored-answer', role: MessageType.Assistant, content },
  ]);

  expect(message.id).toBe('stored-answer');
  expect(removeThinkSection(message.content)).toBe('Final answer.');
  expect(replaceThinkToSection(message.content)).toContain(
    '</details>\n\nFinal answer.',
  );
});

it.each(['~~~', String.fromCharCode(96).repeat(3)])(
  'keeps exactly one closed fence when legacy reasoning starts with %s',
  (fence) => {
    const opening = '<think>' + fence + 'xml\nexample\n';
    const [message] = buildMessageListWithUuid([
      {
        id: 'stored-answer',
        role: MessageType.Assistant,
        content: opening + fence + '</think>Final answer.',
      },
    ]);

    expect(message.content).toBe(
      opening + fence + '\n</think>\n\nFinal answer.',
    );
    expect(removeThinkSection(message.content)).toBe('Final answer.');
  },
);

it('closes an unfinished fence immediately after the stored reasoning wrapper', () => {
  const opening = '<think>~~~xml\nexample\n';
  const [message] = buildMessageListWithUuid([
    {
      role: MessageType.Assistant,
      content: opening + '</think>Final answer.',
    },
  ]);

  expect(message.content).toBe(opening + '~~~\n</think>\n\nFinal answer.');
  expect(removeThinkSection(message.content)).toBe('Final answer.');
});

it.each([
  '~~~xml\n<think>example</think>\n~~~\nFinal answer.',
  '<think>Reasoning\n~~~xml\n</think>\n~~~\n</think>Final answer.',
  '<think>Reasoning\n~~~xml\n</think>\n</think>Ambiguous text.',
])('does not reinterpret literal or ambiguous history: %j', (content) => {
  const [message] = buildMessageListWithUuid([
    { role: MessageType.Assistant, content },
  ]);

  expect(message.content).toBe(content);
});

it('does not reinterpret an incomplete or structured historical turn', () => {
  const content = '<think>Reasoning\n~~~xml\nexample\n</think>Possible answer.';
  const messages = buildMessageListWithUuid([
    { role: MessageType.Assistant, content, phase: 'running' },
    { role: MessageType.Assistant, content, turn_view_version: 1 },
    { role: MessageType.User, content },
  ]);

  expect(messages.map((message) => message.content)).toEqual([
    content,
    content,
    content,
  ]);
});

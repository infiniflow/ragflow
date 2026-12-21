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

import { remarkCurrencyAmounts } from '../markdown-remark-plugins';

type Root = import('mdast').Root;
type Processor = import('unified').Processor;
type VFile = import('vfile').VFile;

jest.mock('remark-breaks', () => jest.fn());
jest.mock('remark-gfm', () => jest.fn());
jest.mock('remark-math', () => jest.fn());
jest.mock('unist-util-visit', () => ({
  visit: (
    tree: { children: { type: string; children: { type: string }[] }[] },
    type: string,
    visitor: (child: unknown, index: number, parent: unknown) => void,
  ) => {
    for (const parent of tree.children) {
      if (parent.type !== 'paragraph') continue;
      parent.children.forEach((child, index) => {
        if (child.type === type) visitor(child, index, parent);
      });
    }
  },
}));

function transformPair(source: string, normalizedValue?: string) {
  const start = source.indexOf('$');
  const end = source.indexOf('$', start + 1) + 1;
  const point = (offset: number) => ({ line: 1, column: offset + 1, offset });
  const paragraph: Extract<Root['children'][number], { type: 'paragraph' }> = {
    type: 'paragraph',
    children: [
      {
        type: 'inlineMath',
        value: normalizedValue ?? source.slice(start + 1, end - 1),
        position: { start: point(start), end: point(end) },
      },
    ],
  };
  const tree: Root = { type: 'root', children: [paragraph] };
  const transform = remarkCurrencyAmounts.call({} as Processor);
  transform?.(tree, { toString: () => source } as VFile, () => undefined);
  return paragraph.children[0];
}

it.each([
  '营收 $100万，净利 $200万',
  '成本 $100M，预算 $200M',
  '成本 $100k，预算 $200B',
  '价格 $100（含税），折扣后 $80',
  '区间 $100-$200 元',
  '报价 $100, $200',
  '报价 $100 (incl. tax), $80 (discount)',
  '报价 $100 / $200',
  'Cost $100bn and budget $200bn.',
  '$100M (incl. tax), $80M (discount)',
  '$100M (incl. 5% tax), $80M',
  '$100M (discount) $80M',
  '$100M/year and $200M/year',
  '$100M / year, $200M / year',
  '$100 for A and $200 for B',
  '$1,234.50; $2,000.00',
  '$100 和 $200',
])('restores monetary delimiters as literal text in %s', (source) => {
  const start = source.indexOf('$');
  const end = source.indexOf('$', start + 1) + 1;
  expect(transformPair(source)).toEqual({
    type: 'text',
    value: source.slice(start, end),
  });
});

it.each([
  '计算 $2+2$ 后填写 4',
  '$100$200',
  '公式 $2m$3是下一项',
  '$2m-1$3',
  '$2m/3$4',
  '$2m / 3$4',
  '$2m/x$4',
  '$2m (x + 1)$3',
  '$2m (xy + 1)$3',
  '$2m (xy)$3',
  '$2m (xy/2)$3',
  '求解 $100x$ 后填写答案',
  '计算 $x^2 + 1$ 再核对美元金额',
])('keeps an actual inline formula in %s', (source) => {
  expect(transformPair(source).type).toBe('inlineMath');
});

it('restores normalized inline content without the next blockquote marker', () => {
  const source = '> $100 for A\n> and $200 for B';
  // remark-math removes the blockquote continuation prefix from node.value.
  expect(transformPair(source, '100 for A\nand ')).toEqual({
    type: 'text',
    value: '$100 for A\nand $',
  });
});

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

import { collectWikiOutlinks } from './wiki-outlinks';

// The editor registers Mermaid nodes, but no diagrams are rendered here.
jest.mock('mermaid', () => ({}));

it('keeps the encoded C# target when the previous page linked to C', () => {
  const body = '[C](concept/c#) [C#](/concept/c%23)';
  const links = collectWikiOutlinks(body, ['concept/c']);
  expect(links).toEqual(['concept/c', 'concept/c#']);
  expect(collectWikiOutlinks(body, links)).toEqual(links);
});

it('keeps escaped and verbatim targets distinct across saves', () => {
  const body = '[Decoded](/topic/a%23b) [Literal](artifact/d/topic/a%23b)';
  const links = collectWikiOutlinks(body, ['topic/a%23b']);
  expect(links).toEqual(['topic/a#b', 'topic/a%23b']);
  expect(collectWikiOutlinks(body, links)).toEqual(links);
});

it('refreshes typed targets from edited Markdown without indexing examples', () => {
  const body = [
    '[C#](artifact/d/concept/c#)',
    '[C# again](concept/c%23)',
    '[Alice](entity/person/Alice#bio)',
    '[Literal](entity/person/Alice%23bio)',
    '[External](https://example.org/topic/external)',
    '```',
    '[Example](topic/example)',
    '```',
  ].join('\n\n');
  expect(
    collectWikiOutlinks(body, [
      'topic/old',
      'concept/c#',
      'entity/person/Alice',
      'entity/person/Alice#bio',
    ]),
  ).toEqual(['concept/c#', 'entity/person/Alice', 'entity/person/Alice#bio']);
  expect(collectWikiOutlinks('No links', ['topic/old'])).toEqual([]);
});

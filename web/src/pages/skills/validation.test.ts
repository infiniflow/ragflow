/** @jest-environment node */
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

import { parseFrontmatter } from './validation';

it.each([
  [
    '>-\n  Use these tools: search\n  and retrieve.',
    'Use these tools: search and retrieve.',
  ],
  ['>\n  First\n  line\n\n  Next', 'First line\nNext\n'],
  ['|\n  One\n  ---\n  name: still text', 'One\n---\nname: still text\n'],
  ['Search documents', 'Search documents'],
])('parses SKILL.md description %j', (value, description) => {
  const result = parseFrontmatter(
    `---\nname: demo\ndescription: ${value}\ntags: [docs]\n---\n# Body`.replaceAll(
      '\n',
      '\r\n',
    ),
  );
  expect(result).toEqual({
    valid: true,
    metadata: { name: 'demo', description, tags: ['docs'] },
    body: '# Body',
  });
});

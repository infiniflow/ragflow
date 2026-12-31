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

import { readFileSync } from 'fs';
import { resolve } from 'path';
import {
  goAgentToolNames,
  isTinyFishOperator,
  isTinyFishToolRecord,
} from './tinyfish-tool-name';

function goMapKeys(source: string, name: string) {
  const start = source.indexOf(`var ${name} = map[string]`);
  const end = source.indexOf('\n}\n', start);
  return [...source.slice(start, end).matchAll(/^\t"([a-z0-9_]+)":/gm)].map(
    (match) => match[1],
  );
}

describe('goAgentToolNames', () => {
  it('matches the Go tool registry and its Canvas aliases', () => {
    const source = readFileSync(
      resolve(__dirname, '../../../../../internal/agent/tool/registry.go'),
      'utf8',
    );
    const goNames = new Set([
      ...goMapKeys(source, 'registry'),
      ...goMapKeys(source, 'canvasToolNames'),
    ]);

    expect(goNames.size).toBeGreaterThan(0);
    expect([...goAgentToolNames].sort()).toEqual([...goNames].sort());
  });
});

describe('isTinyFishToolRecord', () => {
  it.each([
    [{ component_name: 'TinyFishSearch' }, true],
    [{ component_name: ' tinyfish ' }, true],
    [{ component_name: 'CustomSearch', function_name: 'tinyfish' }, true],
    [
      { component_name: 'Bing', params: { function_name: 'tinyfish_search' } },
      true,
    ],
    [{ component_name: 'Retrieval', function_name: 'tinyfish' }, false],
    [{ component_name: 'OctenSearch', function_name: 'tinyfish' }, false],
    [{ component_name: 'Bing', function_name: 'web_lookup' }, false],
  ])('%j -> %s', (tool, expected) => {
    expect(isTinyFishToolRecord(tool)).toBe(expected);
  });

  it('accepts the TinyFish aliases', () => {
    expect(isTinyFishOperator('tinyfish_search')).toBe(true);
    expect(isTinyFishOperator('TinyFishSearch')).toBe(true);
    expect(isTinyFishOperator('octen')).toBe(false);
  });
});

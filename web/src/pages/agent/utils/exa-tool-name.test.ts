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

import { isExaOperator, isExaToolRecord } from './exa-tool-name';

describe('isExaOperator', () => {
  it.each(['ExaSearch', 'exasearch', 'exa', ' exa_search ', 'EXA'])(
    'accepts the Exa alias %p',
    (name) => {
      expect(isExaOperator(name)).toBe(true);
    },
  );

  it.each(['exa_contents', 'execute_sql', 'exesql', '', undefined, 5])(
    'rejects %p',
    (name) => {
      expect(isExaOperator(name)).toBe(false);
    },
  );
});

describe('isExaToolRecord', () => {
  it.each([
    [{ component_name: 'ExaSearch' }, true],
    [{ component_name: 'CustomSearch', function_name: 'exa' }, true],
    [{ component_name: 'Agent', function_name: 'exa' }, false],
    [{ component_name: ' agent ', function_name: 'exa' }, false],
    [{ tool_name: 'Agent', function_name: 'exa' }, true],
    [{ name: 'Agent', function_name: 'exa' }, true],
    [{ component_name: 'Retrieval', function_name: 'exa' }, false],
  ])('%j -> %s', (tool, expected) => {
    expect(isExaToolRecord(tool)).toBe(expected);
  });
});

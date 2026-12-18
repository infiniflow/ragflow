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

import { isOneCLIOperator, isOneCLIToolRecord } from './onecli-tool-name';

describe('isOneCLIOperator', () => {
  it.each(['OneCLIRequest', 'onecli_request', ' onecli ', 'ONECLI'])(
    'accepts the OneCLI alias %p',
    (name) => {
      expect(isOneCLIOperator(name)).toBe(true);
    },
  );

  it.each(['octen', 'onecli_search', '', undefined, 5])(
    'rejects %p',
    (name) => {
      expect(isOneCLIOperator(name)).toBe(false);
    },
  );
});

describe('isOneCLIToolRecord', () => {
  it.each([
    [{ component_name: 'OneCLIRequest' }, true],
    [{ component_name: ' onecli ' }, true],
    [{ name: 'onecli_request' }, true],
    [{ component_name: 'CustomCall', function_name: 'onecli' }, true],
    [
      { component_name: 'Bing', params: { function_name: 'onecli_request' } },
      true,
    ],
    [{ component_name: 'Retrieval', function_name: 'onecli' }, false],
    [{ component_name: 'TinyFishSearch', function_name: 'onecli' }, false],
    [{ component_name: 'Bing', function_name: 'api_call' }, false],
  ])('%j -> %s', (tool, expected) => {
    expect(isOneCLIToolRecord(tool)).toBe(expected);
  });
});

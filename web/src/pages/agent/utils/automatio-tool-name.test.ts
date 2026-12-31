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

import {
  isAutomatioOperator,
  isAutomatioToolRecord,
} from './automatio-tool-name';

describe('isAutomatioOperator', () => {
  it.each(['AutomatioSearch', 'automatio', ' automatio_search '])(
    'accepts the Automatio alias %p',
    (name) => {
      expect(isAutomatioOperator(name)).toBe(true);
    },
  );

  it.each(['automatio_read', 'google', '', undefined, 5])(
    'rejects %p',
    (name) => {
      expect(isAutomatioOperator(name)).toBe(false);
    },
  );
});

describe('isAutomatioToolRecord', () => {
  it.each([
    [{ component_name: 'AutomatioSearch' }, true],
    [{ component_name: 'CustomSearch', function_name: 'automatio' }, true],
    [{ component_name: 'Agent', function_name: 'automatio' }, false],
    [{ component_name: 'Retrieval', function_name: 'automatio' }, false],
  ])('%j -> %s', (tool, expected) => {
    expect(isAutomatioToolRecord(tool)).toBe(expected);
  });
});

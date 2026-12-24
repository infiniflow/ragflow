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

import { BeginQueryType } from '../../constant';
import { BeginQuery } from '../../interface';
import { formatBeginParameterValue } from './format-begin-parameter';

const param = (type: BeginQueryType, value: unknown): BeginQuery =>
  ({ key: 'key', name: 'name', type, value }) as BeginQuery;

describe('formatBeginParameterValue', () => {
  it.each([
    [undefined, '—'],
    [null, '—'],
    ['', '—'],
  ])('shows a placeholder for an empty value %s', (value, expected) => {
    expect(formatBeginParameterValue(param(BeginQueryType.Line, value))).toBe(
      expected,
    );
  });

  it('renders scalar values as text', () => {
    expect(formatBeginParameterValue(param(BeginQueryType.Line, 'Paris'))).toBe(
      'Paris',
    );
    expect(formatBeginParameterValue(param(BeginQueryType.Boolean, true))).toBe(
      'true',
    );
  });

  it('lists the names of the uploaded files', () => {
    const value = [
      { id: 'f1', name: 'a.pdf' },
      { id: 'f2', name: 'b.pdf' },
    ];

    expect(formatBeginParameterValue(param(BeginQueryType.File, value))).toBe(
      'a.pdf, b.pdf',
    );
  });

  it('falls back to the placeholder when the uploaded files have no name', () => {
    expect(
      formatBeginParameterValue(param(BeginQueryType.File, [{ id: 'f1' }])),
    ).toBe('—');
  });

  it('serializes object values', () => {
    expect(
      formatBeginParameterValue(
        param(BeginQueryType.Object, { city: 'Paris' }),
      ),
    ).toBe('{"city":"Paris"}');
  });
});

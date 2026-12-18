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

import { renderHook } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { useWatchFormChange } from '../use-watch-change';

const mockUpdateNodeForm = jest.fn();

jest.mock('../../../store', () => ({
  __esModule: true,
  default: (selector: any) => selector({ updateNodeForm: mockUpdateNodeForm }),
}));

test('exposes webhook section fields as Begin output references', () => {
  renderHook(() => {
    const form = useForm<Record<string, any>>({
      defaultValues: {
        mode: 'Webhook',
        schema: {
          headers: [{ key: 'x-request-id', type: 'string', required: true }],
          query: [{ key: 'q', type: 'string', required: false }],
          body: [{ key: 'value', type: 'string', required: false }],
        },
      },
    });
    useWatchFormChange('Begin', form);
  });
  expect(mockUpdateNodeForm).toHaveBeenCalledWith(
    'Begin',
    expect.objectContaining({
      outputs: {
        'headers.x-request-id': { type: 'string' },
        'query.q': { type: 'string' },
        'body.value': { type: 'string' },
      },
    }),
  );
});

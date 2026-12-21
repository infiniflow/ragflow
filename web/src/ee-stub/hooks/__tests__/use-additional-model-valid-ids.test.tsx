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

import { act, renderHook } from '@testing-library/react';
import { useAdditionalModelValidIds } from '../use-additional-model-valid-ids';

const groupRef = 'gp-0123456789abcdef0123456789abcdef';
const directModel = {
  model_id: 'model-1',
  status: 'active',
  instance_status: 'active',
  model_type: ['chat'],
  name: 'gpt-4',
  provider_id: 'provider-1',
  provider_name: 'OpenAI',
  instance_id: 'instance-1',
  instance_name: 'default',
};

describe('OSS useAdditionalModelValidIds', () => {
  it('keeps group ids empty and follows only direct model readiness', async () => {
    const { result, rerender } = renderHook(
      ({ modelsFetched }) =>
        useAdditionalModelValidIds({
          modelTypes: ['chat'],
          models: [directModel],
          modelsFetched,
          enabled: true,
        }),
      { initialProps: { modelsFetched: false } },
    );

    expect(result.current.isSettled).toBe(false);
    expect(result.current.validIds).toEqual(new Set());
    expect(result.current.getPendingMessage(groupRef)).toBeUndefined();

    rerender({ modelsFetched: true });
    expect(result.current.isSettled).toBe(true);
    expect(result.current.validIds).toEqual(new Set());
    expect(result.current.getPendingMessage(groupRef)).toBeUndefined();

    await act(async () => {
      await expect(
        result.current.resolveValidIds([directModel]),
      ).resolves.toEqual(new Set());
    });
  });
});

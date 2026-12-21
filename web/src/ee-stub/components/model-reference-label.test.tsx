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

import { render, screen } from '@testing-library/react';
import { ModelReferenceLabel } from './model-reference-label';

jest.mock('@/components/llm-select/llm-label', () => ({
  __esModule: true,
  default: ({
    value,
    resourceTenantId,
  }: {
    value?: string;
    resourceTenantId?: string;
  }) => (
    <span data-testid="direct-label" data-owner={resourceTenantId}>
      {value}
    </span>
  ),
}));

describe('OSS ModelReferenceLabel', () => {
  it('delegates group-shaped values to the direct model label', () => {
    const groupRef = 'gp-0123456789abcdef0123456789abcdef';
    render(<ModelReferenceLabel value={groupRef} ownerTenantId="owner-1" />);

    expect(screen.getByTestId('direct-label')).toHaveTextContent(groupRef);
    expect(screen.getByTestId('direct-label')).toHaveAttribute(
      'data-owner',
      'owner-1',
    );
  });
});

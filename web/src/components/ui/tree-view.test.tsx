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

import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TreeView } from './tree-view';

describe('TreeView split-click disclosure', () => {
  it('rotates the disclosure chevron when a branch expands', async () => {
    render(
      <TreeView
        data={{
          id: 'parent',
          name: 'Parent',
          hasChildren: true,
          children: [{ id: 'child', name: 'Child' }],
        }}
        expandOnRowClick={false}
      />,
    );

    const disclosure = screen.getByRole('button');
    expect(disclosure.querySelector('svg')).toHaveClass('rotate-0');

    fireEvent.click(disclosure);

    await waitFor(() => {
      expect(disclosure.querySelector('svg')).toHaveClass('rotate-90');
    });
  });

  it('respects reduced motion for the row-click disclosure chevron', () => {
    render(
      <TreeView
        data={{
          id: 'parent',
          name: 'Parent',
          hasChildren: true,
          children: [{ id: 'child', name: 'Child' }],
        }}
      />,
    );

    const chevron = screen.getByRole('button').querySelector('svg');
    expect(chevron).toHaveClass('ease-out', 'motion-reduce:transition-none');
  });
});

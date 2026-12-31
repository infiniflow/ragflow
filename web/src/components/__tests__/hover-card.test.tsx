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

import { render } from '@testing-library/react';

import {
  HoverCard,
  HoverCardContent,
  HoverCardTrigger,
} from '../ui/hover-card';

describe('HoverCard portal', () => {
  it('portals HoverCardContent to document.body outside a clipping container', () => {
    const { container } = render(
      <div data-testid="clipping-container" style={{ overflow: 'hidden' }}>
        <HoverCard open>
          <HoverCardTrigger>Trigger</HoverCardTrigger>
          <HoverCardContent>Hover content</HoverCardContent>
        </HoverCard>
      </div>,
    );

    const wrapper = document.body.querySelector(
      '[data-radix-popper-content-wrapper]',
    );
    expect(wrapper).toHaveTextContent('Hover content');
    expect(wrapper?.parentElement).toBe(document.body);
    expect(container.contains(wrapper)).toBe(false);
  });
});

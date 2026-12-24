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

jest.mock('@/constants/build-target', () => ({
  IS_DESKTOP_BUILD: true,
}));

import { IntegrationChildren, NavItems, NavItemKey } from './navigation';

describe('desktop navigation', () => {
  it('hides Studio, Library and Team', () => {
    const keys = NavItems.map((item) => item.key);
    expect(keys).not.toContain(NavItemKey.Studio);
    expect(keys).not.toContain(NavItemKey.Library);
    expect(keys).not.toContain(NavItemKey.Team);
    expect(keys).toEqual(
      expect.arrayContaining([
        NavItemKey.Home,
        NavItemKey.Context,
        NavItemKey.Application,
      ]),
    );
  });

  it('hides Data Source and Chat Channel integration entries', () => {
    const keys = IntegrationChildren.map((item) => item.key);
    expect(keys).not.toContain('data-source');
    expect(keys).not.toContain('chat-channel');
    expect(keys).toEqual(expect.arrayContaining(['model', 'mcp']));
  });
});

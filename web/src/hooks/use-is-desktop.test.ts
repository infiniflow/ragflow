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
  filterIntegrationChildrenForDesktop,
  filterNavItemsForDesktop,
  IntegrationChildren,
  NavItems,
  NavItemKey,
} from '@/layouts/components/app-sidebar/navigation';
import { isServerOnlyDesktopPath } from './use-is-desktop';

describe('runtime desktop fallback', () => {
  it('leaves nav items unchanged when not desktop (server unaffected)', () => {
    expect(filterNavItemsForDesktop(NavItems, false)).toBe(NavItems);
    expect(
      filterIntegrationChildrenForDesktop(IntegrationChildren, false),
    ).toBe(IntegrationChildren);
  });

  it('filters Studio, Library and Team when desktop backend is detected at runtime', () => {
    const keys = filterNavItemsForDesktop(NavItems, true).map((x) => x.key);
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
    const ik = filterIntegrationChildrenForDesktop(
      IntegrationChildren,
      true,
    ).map((x) => x.key);
    expect(ik).not.toContain('data-source');
    expect(ik).not.toContain('chat-channel');
    expect(ik).toContain('model');
  });

  it('recognizes server-only paths but never dataset file routes', () => {
    for (const p of [
      '/agents',
      '/agents/123',
      '/agent/123',
      '/files',
      '/files/folder/1',
      '/team',
      '/user-setting/team',
      '/integrations/data-source',
      '/integrations/chat-channel',
    ]) {
      expect(isServerOnlyDesktopPath(p)).toBe(true);
    }
    for (const ok of [
      '/datasets',
      '/dataset/files/123',
      '/chats',
      '/user-setting/profile',
      '/integrations/model',
      '/integrations/mcp',
    ]) {
      expect(isServerOnlyDesktopPath(ok)).toBe(false);
    }
  });
});

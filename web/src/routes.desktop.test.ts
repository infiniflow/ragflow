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

import { Routes, routers } from './routes.desktop';

describe('desktop route table', () => {
  const paths = routers.routes.map((route) => route.path);
  const childrenOf = (path: string) =>
    routers.routes.find((route) => route.path === path)?.children ?? [];

  it('does not expose login, admin, channel, data source or Studio pages', () => {
    expect(paths).not.toContain('/login');
    expect(paths).not.toContain('/login-next');
    expect(paths).not.toContain(Routes.Admin);
    const allPaths: string[] = [];
    const walk = (routes: typeof routers.routes) => {
      routes.forEach((route) => {
        if (route.path) allPaths.push(route.path);
        if (route.children) walk(route.children);
      });
    };
    walk(routers.routes);
    expect(allPaths).not.toContain(Routes.Agents);
    expect(allPaths).not.toContain(Routes.Agent);
    expect(allPaths).not.toContain(`${Routes.Agent}/:id`);
    expect(allPaths).not.toContain(Routes.AgentVersionHistory);
    expect(allPaths).not.toContain(Routes.AgentSetting);
    expect(allPaths).not.toContain(Routes.AgentExplore);
    expect(allPaths).not.toContain(Routes.AgentTemplates);
    expect(allPaths.some((path) => path.includes('/agent-log-page'))).toBe(
      false,
    );
    expect(allPaths).not.toContain(Routes.CompilationTemplatesEditNext);
    expect(allPaths).not.toContain(
      `${Routes.CompilationTemplatesEditNext}/:id`,
    );
    expect(allPaths).not.toContain(`${Routes.Pipeline}/:id`);
    expect(allPaths).not.toContain(Routes.DataflowResult);
    expect(allPaths).toContain(Routes.Datasets);
    expect(allPaths).toContain(Routes.Memories);
    expect(allPaths).toContain(Routes.Chats);
    expect(allPaths).toContain(Routes.Searches);
    expect(allPaths.some((path) => path.includes('/data-source'))).toBe(false);
    expect(allPaths.some((path) => path.includes('/chat-channel'))).toBe(false);
    expect(allPaths.some((path) => path.includes('/agent-templates'))).toBe(
      false,
    );
    expect(allPaths).not.toContain(Routes.Team);
    expect(allPaths).not.toContain(Routes.Files);
    expect(allPaths).not.toContain(Routes.Skills);
    expect(allPaths.some((path) => path.includes('/data-source'))).toBe(false);
    expect(allPaths.some((path) => path.includes('/chat-channel'))).toBe(false);
  });

  it('keeps account preferences including the working-directory setting', () => {
    const settings = childrenOf(Routes.UserSetting);
    expect(settings).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          path: `${Routes.UserSetting}${Routes.Preferences}`,
        }),
      ]),
    );
  });
});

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

import { Routes, routers } from './routes';

describe('standalone page routes', () => {
  it('renders settings outside the global root layout', () => {
    const settingsRoute = routers.routes.find(
      (route) => route.path === Routes.UserSetting,
    );
    const globalRootRoute = routers.routes.find(
      (route) =>
        route.path === Routes.Root &&
        route.children?.some((child) => child.path === Routes.Agents),
    );

    expect(settingsRoute).toBeDefined();
    expect(globalRootRoute).toBeDefined();
    expect(
      globalRootRoute?.children?.some(
        (route) => route.path === Routes.UserSetting,
      ) ?? false,
    ).toBe(false);
  });

  it('registers Profile and Preferences as Account child routes', () => {
    const settingsRoute = routers.routes.find(
      (route) => route.path === Routes.UserSetting,
    );

    expect(settingsRoute?.children).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          path: `${Routes.UserSetting}/profile`,
        }),
        expect.objectContaining({
          path: `${Routes.UserSetting}${Routes.Preferences}`,
        }),
        expect.objectContaining({
          path: Routes.UserSetting,
          element: expect.anything(),
        }),
      ]),
    );
  });

  it('renders agent templates outside the global root layout', () => {
    const templatesRoute = routers.routes.find(
      (route) => route.path === Routes.AgentTemplates,
    );
    const globalRootRoute = routers.routes.find(
      (route) =>
        route.path === Routes.Root &&
        route.children?.some((child) => child.path === Routes.Agents),
    );

    expect(templatesRoute).toBeDefined();
    expect(globalRootRoute).toBeDefined();
    expect(
      globalRootRoute?.children?.some(
        (route) => route.path === Routes.AgentTemplates,
      ) ?? false,
    ).toBe(false);
  });
});

describe('agent editor routes', () => {
  it('registers Version history under the agent layout', () => {
    const editorRootRoute = routers.routes.find(
      (route) =>
        route.path === Routes.Root &&
        route.children?.some((child) => child.path === Routes.Agent),
    );
    const agentRoute = editorRootRoute?.children?.find(
      (route) => route.path === Routes.Agent,
    );
    const agentLayoutRoute = agentRoute?.children?.find(
      (route) => route.path === `${Routes.Agent}/:id`,
    );

    expect(
      agentLayoutRoute?.children?.some(
        (route) => route.path === Routes.AgentVersionHistory,
      ),
    ).toBe(true);
  });
});

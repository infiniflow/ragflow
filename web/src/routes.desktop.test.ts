import { Routes, routers } from './routes.desktop';

describe('desktop route table', () => {
  const paths = routers.routes.map((route) => route.path);
  const childrenOf = (path: string) =>
    routers.routes.find((route) => route.path === path)?.children ?? [];

  it('does not expose login, admin, channel, data source or workflow pages', () => {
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
    expect(allPaths).toContain(Routes.Agents);
    expect(allPaths).toContain(Routes.Agent);
    expect(allPaths).toContain(`${Routes.Agent}/:id`);
    expect(allPaths).toContain(Routes.AgentVersionHistory);
    expect(allPaths).toContain(Routes.AgentSetting);
    expect(allPaths).not.toContain(Routes.AgentExplore);
    expect(allPaths).not.toContain(Routes.AgentTemplates);
    expect(allPaths.some((path) => path.includes('/agent-log-page'))).toBe(
      false,
    );
    expect(allPaths).toContain(Routes.CompilationTemplatesEditNext);
    expect(allPaths).toContain(`${Routes.CompilationTemplatesEditNext}/:id`);
    expect(allPaths).toContain(`${Routes.Pipeline}/:id`);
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

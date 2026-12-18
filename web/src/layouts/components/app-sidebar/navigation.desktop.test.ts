jest.mock('@/constants/build-target', () => ({
  IS_DESKTOP_BUILD: true,
}));

import { IntegrationChildren, NavItems, NavItemKey } from './navigation';

describe('desktop navigation', () => {
  it('keeps Studio but hides Library and Team', () => {
    const keys = NavItems.map((item) => item.key);
    expect(keys).toContain(NavItemKey.Studio);
    expect(keys).not.toContain(NavItemKey.Library);
    expect(keys).not.toContain(NavItemKey.Team);
    expect(keys).toEqual(
      expect.arrayContaining([NavItemKey.Home, NavItemKey.Context]),
    );
  });

  it('hides Data Source and Chat Channel integration entries', () => {
    const keys = IntegrationChildren.map((item) => item.key);
    expect(keys).not.toContain('data-source');
    expect(keys).not.toContain('chat-channel');
    expect(keys).toEqual(expect.arrayContaining(['model', 'mcp']));
  });
});

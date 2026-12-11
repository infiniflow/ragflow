import { Authorization } from '@/constants/authorization';
import { storeAuthorizationFromSsoLogin } from '../authorization-util';

describe('storeAuthorizationFromSsoLogin', () => {
  beforeEach(() => {
    localStorage.clear();
    document.cookie = 'ragflow_auth=sso-token; path=/';
  });

  afterEach(() => {
    document.cookie = 'ragflow_auth=; path=/; max-age=0';
    window.history.replaceState(null, '', '/');
  });

  it('stores the auth cookie and removes the marker after an SSO redirect', () => {
    window.history.replaceState(null, '', '/?sso_login=1&keep=1');

    storeAuthorizationFromSsoLogin();

    expect(localStorage.getItem(Authorization)).toBe('sso-token');
    expect(window.location.search).toBe('?keep=1');
  });

  it('ignores the cookie and an auth parameter without the marker', () => {
    window.history.replaceState(null, '', '/search/share?auth=beta-token');

    storeAuthorizationFromSsoLogin();

    expect(localStorage.getItem(Authorization)).toBeNull();
    expect(window.location.search).toBe('?auth=beta-token');
  });
});

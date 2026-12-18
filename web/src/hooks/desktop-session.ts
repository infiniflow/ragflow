import { useCallback } from 'react';

/**
 * Desktop session seam for `use-login-request`. Desktop has no login page and
 * owns a local workspace identity, so logout/login mutations are not shipped
 * in the desktop bundle. Server builds keep the real hooks through the alias
 * in vite.config.ts.
 */
export const useLogout = () => {
  const logout = useCallback(async () => 0, []);
  return { data: undefined, loading: false, logout };
};

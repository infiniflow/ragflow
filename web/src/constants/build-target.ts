/**
 * Build/runtime target. Vite injects __DESKTOP_TARGET__ for both desktop builds
 * and desktop dev sessions so runtime flags stay in sync with the route alias.
 * Jest leaves it undefined and falls back to the Vite mode.
 */
export const IS_DESKTOP_BUILD =
  typeof __DESKTOP_TARGET__ !== 'undefined'
    ? __DESKTOP_TARGET__
    : import.meta.env.MODE === 'desktop';

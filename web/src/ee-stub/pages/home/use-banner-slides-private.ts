/**
 * Enterprise home banner. The enterprise build replaces this with the
 * operator-configured carousel; open source returns null so the shared hook
 * keeps reading the bundled home-banner.json.
 */
import type { HomeBannerSlide } from '@/utils/home-banner';

export function useEnterpriseBannerSlides(): HomeBannerSlide[] | null {
  return null;
}

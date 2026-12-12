import { useQuery } from '@tanstack/react-query';

import { useEnterpriseBannerSlides } from '@/ee/pages/home/use-banner-slides-private';
import {
  type HomeBannerSlide,
  buildHomeBannerAssetUrl,
  parseHomeBannerSlides,
} from '@/utils/home-banner';

export { buildHomeBannerAssetUrl } from '@/utils/home-banner';
export type { BannerLocalizedText, HomeBannerSlide } from '@/utils/home-banner';

export const HomeKeys = {
  bannerSlides: () => ['home', 'banner-slides'] as const,
};

const EmptyBannerSlides: HomeBannerSlide[] = [];

async function fetchHomeBannerSlides(signal: AbortSignal) {
  const response = await fetch(buildHomeBannerAssetUrl('home-banner.json'), {
    cache: 'no-store',
    signal,
  });

  if (!response.ok) {
    throw new Error(`Failed to load home banner: ${response.status}`);
  }

  return parseHomeBannerSlides(await response.json());
}

export function useBannerSlides() {
  // The enterprise overlay owns operator-configured slides. Undefined means it
  // is still loading; null means it has nothing usable, so the bundled JSON
  // stays the fallback. A configured empty array intentionally renders nothing.
  const enterpriseSlides = useEnterpriseBannerSlides();
  const isLoadingEnterprise = enterpriseSlides === undefined;
  const { data } = useQuery({
    queryKey: HomeKeys.bannerSlides(),
    queryFn: ({ signal }) => fetchHomeBannerSlides(signal),
    retry: false,
    enabled: !isLoadingEnterprise && enterpriseSlides === null,
  });

  if (isLoadingEnterprise) {
    return EmptyBannerSlides;
  }

  return enterpriseSlides ?? data ?? EmptyBannerSlides;
}

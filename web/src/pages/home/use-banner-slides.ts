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

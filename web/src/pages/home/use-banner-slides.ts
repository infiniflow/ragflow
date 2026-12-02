import { useQuery } from '@tanstack/react-query';

export type BannerLocalizedText = {
  zh: string;
  en: string;
};

export type HomeBannerSlide = {
  id: string;
  image?: string;
  title: BannerLocalizedText;
  description: BannerLocalizedText;
};

export const HomeKeys = {
  bannerSlides: () => ['home', 'banner-slides'] as const,
};

const HomeBannerBaseUrl = import.meta.env.BASE_URL || '/';
const EmptyBannerSlides: HomeBannerSlide[] = [];

export function buildHomeBannerAssetUrl(assetPath: string) {
  return `${HomeBannerBaseUrl}${assetPath.replace(/^\/+/, '')}`;
}

function isLocalizedText(value: unknown): value is BannerLocalizedText {
  if (!value || typeof value !== 'object') return false;

  const text = value as Record<string, unknown>;
  return typeof text.zh === 'string' && typeof text.en === 'string';
}

function parseHomeBannerSlides(payload: unknown): HomeBannerSlide[] {
  if (!payload || typeof payload !== 'object') return [];

  const slides = (payload as { slides?: unknown }).slides;
  if (!Array.isArray(slides)) return [];

  return slides.filter((slide): slide is HomeBannerSlide => {
    if (!slide || typeof slide !== 'object') return false;

    const candidate = slide as Record<string, unknown>;
    return (
      typeof candidate.id === 'string' &&
      candidate.id.length > 0 &&
      (candidate.image === undefined ||
        (typeof candidate.image === 'string' && candidate.image.length > 0)) &&
      isLocalizedText(candidate.title) &&
      isLocalizedText(candidate.description)
    );
  });
}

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
  const { data } = useQuery({
    queryKey: HomeKeys.bannerSlides(),
    queryFn: ({ signal }) => fetchHomeBannerSlides(signal),
    retry: false,
  });

  return data ?? EmptyBannerSlides;
}

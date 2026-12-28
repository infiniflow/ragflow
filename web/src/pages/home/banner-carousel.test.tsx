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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';
import Autoplay from 'embla-carousel-autoplay';
import useEmblaCarousel from 'embla-carousel-react';
import { BannerCarousel } from './banner-carousel';
import { NextBanner } from './banner';

jest.mock('embla-carousel-autoplay', () => ({
  __esModule: true,
  default: jest.fn(),
}));

jest.mock('embla-carousel-react', () => ({
  __esModule: true,
  default: jest.fn(),
}));

jest.mock('@/ee/pages/home/use-banner-slides-private', () => ({
  useEnterpriseBannerSlides: () => null,
}));

let mockLanguage = 'en-US';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: { number: number }) =>
      options ? `${key} ${options.number}` : key,
    i18n: { language: mockLanguage, resolvedLanguage: mockLanguage },
  }),
}));

const mockAutoplay = jest.mocked(Autoplay);
const mockUseEmblaCarousel = jest.mocked(useEmblaCarousel);
const mockFetch = jest.fn();

type MockCarouselEvent = 'select' | 'reInit';
type MockCarouselListener = (api: unknown) => void;

const mockCarouselListeners: Record<
  MockCarouselEvent,
  Set<MockCarouselListener>
> = {
  select: new Set(),
  reInit: new Set(),
};

const mockEmblaApi = {
  canScrollPrev: jest.fn(),
  canScrollNext: jest.fn(),
  selectedScrollSnap: jest.fn(),
  scrollPrev: jest.fn(),
  scrollNext: jest.fn(),
  scrollTo: jest.fn(),
  on: jest.fn((event: MockCarouselEvent, listener: MockCarouselListener) => {
    mockCarouselListeners[event].add(listener);
  }),
  off: jest.fn((event: MockCarouselEvent, listener: MockCarouselListener) => {
    mockCarouselListeners[event].delete(listener);
  }),
};

const DefaultSlides = [
  {
    id: 'compilation',
    image: 'home-banner/compilation.svg',
    title: { zh: '知识编排', en: 'Knowledge orchestration' },
    description: { zh: '连接知识与智能体', en: 'Connect knowledge and agents' },
  },
  {
    id: 'retrieval',
    image: '/home-banner/retrieval.svg',
    title: { zh: '可靠检索', en: 'Grounded retrieval' },
    description: {
      zh: '每个回答都有据可循',
      en: 'Answers grounded in evidence',
    },
  },
];

function mockBannerResponse(slides: unknown = DefaultSlides) {
  mockFetch.mockResolvedValue({
    ok: true,
    status: 200,
    json: jest.fn().mockResolvedValue({ slides }),
  } as unknown as Response);
}

function renderWithQueryClient(children: React.ReactNode) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });

  return render(
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>,
  );
}

beforeEach(() => {
  jest.clearAllMocks();
  mockCarouselListeners.select.clear();
  mockCarouselListeners.reInit.clear();
  mockLanguage = 'en-US';
  globalThis.fetch = mockFetch as unknown as typeof fetch;
  mockAutoplay.mockReturnValue({ name: 'autoplay' } as never);
  mockUseEmblaCarousel.mockReturnValue([jest.fn(), mockEmblaApi] as never);
  mockEmblaApi.canScrollPrev.mockReturnValue(true);
  mockEmblaApi.canScrollNext.mockReturnValue(true);
  mockEmblaApi.selectedScrollSnap.mockReturnValue(0);
});

describe('home banner carousel', () => {
  it('loads localized slides with base-aware no-store fetch and enables autoplay and dots', async () => {
    mockLanguage = 'fr-FR';
    mockBannerResponse();

    renderWithQueryClient(<NextBanner />);

    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
      'header.welcome RAGFlow',
    );
    expect(
      await screen.findByRole('region', { name: 'home.banner' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Knowledge orchestration')).toBeInTheDocument();
    expect(
      screen.getByRole('img', { name: 'Knowledge orchestration' }),
    ).toHaveAttribute('src', '/home-banner/compilation.svg');
    expect(
      screen.getByRole('img', { name: 'Grounded retrieval' }),
    ).toHaveAttribute('src', '/home-banner/retrieval.svg');
    expect(mockFetch).toHaveBeenCalledWith(
      '/home-banner.json',
      expect.objectContaining({
        cache: 'no-store',
        signal: expect.any(AbortSignal),
      }),
    );
    expect(mockAutoplay).toHaveBeenCalledWith({
      delay: 5000,
      stopOnInteraction: false,
      stopOnMouseEnter: true,
    });
    expect(mockUseEmblaCarousel).toHaveBeenCalledWith(
      expect.objectContaining({ loop: true }),
      [expect.any(Object)],
    );

    fireEvent.click(screen.getByRole('button', { name: 'home.slide 2' }));
    expect(mockEmblaApi.scrollTo).toHaveBeenCalledWith(1);
  });

  it('uses Chinese for zh locales and disables dots and autoplay for one slide', async () => {
    mockLanguage = 'zh-CN';
    mockBannerResponse([DefaultSlides[0]]);

    renderWithQueryClient(<BannerCarousel />);

    expect(await screen.findByText('知识编排')).toBeInTheDocument();
    expect(
      screen.queryByText('Knowledge orchestration'),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /home\.slide/ }),
    ).not.toBeInTheDocument();
    expect(mockAutoplay).not.toHaveBeenCalled();
    expect(mockUseEmblaCarousel).toHaveBeenCalledWith(
      expect.objectContaining({ loop: false }),
      [],
    );
  });

  it('renders a text-only slide when the manifest omits the image', async () => {
    const { id, title, description } = DefaultSlides[0];
    const textOnlySlide = { id, title, description };
    mockBannerResponse([textOnlySlide]);

    renderWithQueryClient(<BannerCarousel />);

    expect(
      await screen.findByText('Knowledge orchestration'),
    ).toBeInTheDocument();
    expect(screen.queryByRole('img')).not.toBeInTheDocument();
  });

  it('drops the image but keeps the text when the image fails to load', async () => {
    mockBannerResponse([DefaultSlides[0]]);

    renderWithQueryClient(<BannerCarousel />);

    fireEvent.error(await screen.findByRole('img'));

    await waitFor(() =>
      expect(screen.queryByRole('img')).not.toBeInTheDocument(),
    );
    expect(screen.getByText('Knowledge orchestration')).toBeInTheDocument();
  });

  it('keeps the welcome heading and renders no slides when loading fails', async () => {
    mockFetch.mockRejectedValue(new Error('offline'));

    renderWithQueryClient(<NextBanner />);

    await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(1));
    expect(
      screen.queryByRole('region', { name: 'home.banner' }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
      'header.welcome RAGFlow',
    );
  });

  it('tracks selection and removes select and reInit listeners with the same callbacks', async () => {
    mockBannerResponse();
    const { unmount } = renderWithQueryClient(<BannerCarousel />);

    await screen.findByRole('button', { name: 'home.slide 2' });
    await waitFor(() =>
      expect(mockEmblaApi.selectedScrollSnap).toHaveBeenCalled(),
    );

    const selectListener = mockEmblaApi.on.mock.calls
      .filter(([event]) => event === 'select')
      .at(-1)?.[1];
    const reInitListener = mockEmblaApi.on.mock.calls
      .filter(([event]) => event === 'reInit')
      .at(-1)?.[1];

    if (!selectListener || !reInitListener) {
      throw new Error('Carousel listeners were not registered');
    }

    act(() => {
      mockEmblaApi.selectedScrollSnap.mockReturnValue(1);
      selectListener(mockEmblaApi);
    });
    expect(
      screen.getByRole('button', { name: 'home.slide 2' }),
    ).toHaveAttribute('aria-pressed', 'true');

    unmount();
    expect(mockEmblaApi.off).toHaveBeenCalledWith('select', selectListener);
    expect(mockEmblaApi.off).toHaveBeenCalledWith('reInit', reInitListener);
  });

  it('passes the query abort signal through to the runtime fetch', async () => {
    mockFetch.mockReturnValue(new Promise(() => {}));
    const { unmount } = renderWithQueryClient(<BannerCarousel />);

    await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(1));
    const signal = mockFetch.mock.calls[0][1].signal as AbortSignal;
    expect(signal.aborted).toBe(false);

    unmount();
    await waitFor(() => expect(signal.aborted).toBe(true));
  });
});

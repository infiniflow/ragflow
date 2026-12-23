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

import { Button } from '@/components/ui/button';
import {
  Carousel,
  CarouselContent,
  CarouselItem,
  type CarouselApi,
} from '@/components/ui/carousel';
import { cn } from '@/lib/utils';
import Autoplay from 'embla-carousel-autoplay';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { buildHomeBannerAssetUrl, useBannerSlides } from './use-banner-slides';

const BannerAutoplayDelay = 5000;

enum BannerLanguage {
  Chinese = 'zh',
  English = 'en',
}

type BannerSlideProps = {
  image?: string;
  title: string;
  description: string;
};

function BannerSlide({ image, title, description }: BannerSlideProps) {
  const [imageFailed, setImageFailed] = useState(false);
  const imageUrl = image ? buildHomeBannerAssetUrl(image) : undefined;
  const showImage = Boolean(imageUrl) && !imageFailed;

  const handleImageError = useCallback(() => {
    setImageFailed(true);
  }, []);

  return (
    <div
      className={cn(
        'grid h-full min-h-[200px] min-w-0 grid-rows-[minmax(0,1fr)_auto] overflow-hidden rounded-xl border border-border-default bg-bg-input sm:grid-rows-1',
        showImage && 'sm:grid-cols-[minmax(0,7fr)_minmax(0,3fr)]',
      )}
    >
      <div className="order-2 flex min-w-0 flex-col justify-center gap-2 p-5 sm:order-1 sm:gap-3 sm:px-8 lg:px-10">
        <h2 className="line-clamp-2 break-words bg-accent-gradient bg-clip-text text-5xl font-bold leading-tight text-transparent">
          {title}
        </h2>
        <p className="line-clamp-2 break-words text-base font-normal leading-normal text-text-disabled">
          {description}
        </p>
      </div>
      {showImage && (
        <div className="order-1 min-h-0 overflow-hidden py-2.5 pr-10 sm:order-2">
          <img
            src={imageUrl!}
            alt={title}
            className="size-full max-h-[180px] object-cover"
            onError={handleImageError}
          />
        </div>
      )}
    </div>
  );
}

type BannerDotProps = {
  index: number;
  label: string;
  selected: boolean;
  onSelect: (index: number) => void;
};

function BannerDot({ index, label, selected, onSelect }: BannerDotProps) {
  const handleClick = useCallback(() => {
    onSelect(index);
  }, [index, onSelect]);

  return (
    <Button
      type="button"
      variant="static"
      size="auto"
      className="size-7 rounded-full p-0 hover:bg-bg-card focus-visible:bg-bg-card focus-visible:ring-2 focus-visible:ring-accent-primary"
      aria-label={label}
      aria-pressed={selected}
      onClick={handleClick}
    >
      <span
        className={cn(
          'block h-1.5 rounded-full transition-all',
          selected ? 'w-6 bg-accent-primary' : 'w-1.5 bg-border-button',
        )}
      />
    </Button>
  );
}

export function BannerCarousel() {
  const slides = useBannerSlides();
  const { t, i18n } = useTranslation();
  const [carouselApi, setCarouselApi] = useState<CarouselApi>();
  const [selectedIndex, setSelectedIndex] = useState(0);
  const hasMultipleSlides = slides.length > 1;
  const language = i18n.resolvedLanguage ?? i18n.language;
  const textLanguage = language
    ?.toLowerCase()
    .startsWith(BannerLanguage.Chinese)
    ? BannerLanguage.Chinese
    : BannerLanguage.English;

  const carouselOptions = useMemo(
    () => ({ loop: hasMultipleSlides }),
    [hasMultipleSlides],
  );
  const autoplayPlugins = useMemo(
    () =>
      hasMultipleSlides
        ? [
            Autoplay({
              delay: BannerAutoplayDelay,
              stopOnInteraction: false,
              stopOnMouseEnter: true,
            }),
          ]
        : [],
    [hasMultipleSlides],
  );

  useEffect(() => {
    if (!carouselApi) return;

    const updateSelectedSlide = () => {
      setSelectedIndex(carouselApi.selectedScrollSnap());
    };

    updateSelectedSlide();
    carouselApi.on('select', updateSelectedSlide);
    carouselApi.on('reInit', updateSelectedSlide);

    return () => {
      carouselApi.off('select', updateSelectedSlide);
      carouselApi.off('reInit', updateSelectedSlide);
    };
  }, [carouselApi]);

  const handleDotSelect = useCallback(
    (index: number) => {
      carouselApi?.scrollTo(index);
    },
    [carouselApi],
  );

  if (slides.length === 0) return null;

  return (
    <Carousel
      opts={carouselOptions}
      plugins={autoplayPlugins}
      setApi={setCarouselApi}
      className="w-full"
      aria-label={t('home.banner')}
    >
      <CarouselContent className="ml-0">
        {slides.map((slide, index) => (
          <CarouselItem
            key={slide.id}
            className="pl-0"
            aria-label={t('home.slide', { number: index + 1 })}
          >
            <BannerSlide
              image={slide.image}
              title={slide.title[textLanguage]}
              description={slide.description[textLanguage]}
            />
          </CarouselItem>
        ))}
      </CarouselContent>
      {hasMultipleSlides && (
        <div className="mt-3 flex items-center justify-center gap-1">
          {slides.map((slide, index) => (
            <BannerDot
              key={slide.id}
              index={index}
              label={t('home.slide', { number: index + 1 })}
              selected={selectedIndex === index}
              onSelect={handleDotSelect}
            />
          ))}
        </div>
      )}
    </Carousel>
  );
}

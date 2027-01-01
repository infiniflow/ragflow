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

import Image, { useDocumentImageUrl } from '@/components/image';
import FileIcon from '@/components/file-icon';
import PdfSheet from '@/components/pdf-drawer';
import {
  Carousel,
  type CarouselApi,
  CarouselContent,
  CarouselItem,
  CarouselNext,
  CarouselPrevious,
} from '@/components/ui/carousel';
import { ChunkReferenceImages } from '@/components/chunk-images';
import { useSetModalState } from '@/hooks/common-hooks';
import { IReferenceChunk } from '@/interfaces/database/chat';
import { buildCitationDisplayMap, resolveCitationChunk } from '@/utils/chat';
import useSize from 'ahooks/lib/useSize';
import clamp from 'lodash/clamp';
import findLast from 'lodash/findLast';
import { RotateCw, ZoomIn, ZoomOut } from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import { PhotoProvider, PhotoView } from 'react-photo-view';
import { Button } from '../ui/button';
type ReferenceOpenHandler = (
  documentId: string,
  chunk: IReferenceChunk,
) => void;

type IProps = {
  referenceChunks?: IReferenceChunk[] | Record<string, IReferenceChunk>;
  messageContent: string;
  onOpenReference?: ReferenceOpenHandler;
};

type ImageItem = {
  id: string;
  documentId: string;
  documentName: string;
  index: number;
  chunk: IReferenceChunk;
};

// Default columns per breakpoint: 1 / 2 / 3 / 4 / 6, matching the item basis
// classes below. When every image fits in one row, enlarge each card up to 2x.
const ImageCarouselBreakpoints = [
  { minWidth: 0, columns: 1 },
  { minWidth: 384, columns: 2 },
  { minWidth: 448, columns: 3 },
  { minWidth: 512, columns: 4 },
  { minWidth: 672, columns: 6 },
];

/**
 * ImagePhotoView renders an image with PhotoView preview wrapper.
 * Only wraps with PhotoView when the image URL is ready to prevent
 * PhotoView from registering an empty src which causes blank preview.
 *
 * @param id - The image identifier used to fetch the image
 * @param documentId - The document identifier for the image
 * @param index - The display index of the image in the list
 */
function ImagePhotoView({
  id,
  documentId,
  documentName,
  index,
  chunk,
  onOpenReference,
}: ImageItem & { onOpenReference?: ReferenceOpenHandler }) {
  const src = useDocumentImageUrl(id, documentId);
  const { visible, showModal, hideModal } = useSetModalState();
  const handlePreviewClick = (event: MouseEvent<HTMLButtonElement>) => {
    event.stopPropagation();
    if (onOpenReference) {
      onOpenReference(documentId, chunk);
    } else {
      showModal();
    }
  };

  const card = (
    <div className="relative">
      <div className="relative">
        <Image
          id={id}
          documentId={documentId}
          className="h-40 w-full rounded-xs"
          label={`[${index + 1}]`}
        />
      </div>
      <Button
        variant="outline"
        size="auto"
        title={documentName}
        onClick={handlePreviewClick}
        className="mt-2 h-6 w-full min-w-0 justify-start gap-1 rounded-full border-border-button bg-bg-card px-1.5 text-xs font-normal text-text-secondary hover:border-border-button hover:bg-bg-base hover:text-text-primary hover:shadow-[0_2px_2px_0_rgba(0,0,0,0.15)] focus-visible:border-border-button focus-visible:bg-bg-base focus-visible:text-text-primary [&_img]:!size-3 [&_svg]:!size-3"
      >
        <span className="flex shrink-0 items-center">
          <FileIcon id={documentId} name={documentName} width={12}></FileIcon>
        </span>
        <span className="min-w-0 flex-1 truncate text-left">
          {documentName}
        </span>
      </Button>
    </div>
  );

  return (
    <div className="relative">
      {/* Keep the sheet outside PhotoView: portal events still bubble through
          the React tree, so a close click inside the sheet would open preview. */}
      {src ? <PhotoView src={src}>{card}</PhotoView> : card}
      {visible && !onOpenReference && (
        <PdfSheet
          visible={visible}
          hideModal={hideModal}
          documentId={documentId}
          chunk={chunk}
        ></PdfSheet>
      )}
    </div>
  );
}

function ImageCarousel({
  images,
  onOpenReference,
}: {
  images: ImageItem[];
  onOpenReference?: ReferenceOpenHandler;
}) {
  const wrapperRef = useRef<HTMLDivElement>(null);
  const wrapperWidth = useSize(wrapperRef)?.width ?? 0;
  const [api, setApi] = useState<CarouselApi>();
  const [canScroll, setCanScroll] = useState(false);

  useEffect(() => {
    if (!api) return;
    const updateCanScroll = () => {
      setCanScroll(api.canScrollPrev() || api.canScrollNext());
    };
    updateCanScroll();
    api.on('reInit', updateCanScroll);
    api.on('select', updateCanScroll);
    return () => {
      api.off('reInit', updateCanScroll);
      api.off('select', updateCanScroll);
    };
  }, [api]);

  const defaultBasis =
    1 /
    (findLast(ImageCarouselBreakpoints, (b) => wrapperWidth >= b.minWidth)
      ?.columns ?? 1);
  const itemStyle = wrapperWidth
    ? {
        flexBasis: `${clamp(1 / images.length, defaultBasis, 2 * defaultBasis) * 100}%`,
      }
    : undefined;

  return (
    <PhotoProvider
      toolbarRender={({ rotate, onRotate, scale, onScale }) => {
        return (
          <>
            <RotateCw
              className="mr-4 cursor-pointer text-text-disabled hover:text-text-primary"
              onClick={() => onRotate(rotate + 90)}
            />
            <ZoomIn
              className="mr-4 cursor-pointer text-text-disabled hover:text-text-primary"
              onClick={() => onScale(scale + 1)}
            />
            <ZoomOut
              className="cursor-pointer text-text-disabled hover:text-text-primary"
              onClick={() => onScale(scale - 1)}
            />
          </>
        );
      }}
    >
      <div ref={wrapperRef} className="w-full">
        <Carousel
          className="w-full"
          setApi={setApi}
          opts={{
            align: 'start',
            containScroll: 'trimSnaps',
          }}
        >
          <CarouselContent>
            {images.map(({ id, documentId, documentName, index, chunk }) => (
              <CarouselItem
                key={index}
                style={itemStyle}
                className="
                basis-full
                @sm:basis-1/2
                @md:basis-1/3
                @lg:basis-1/4
                @2xl:basis-1/6
                "
              >
                <ImagePhotoView
                  id={id}
                  documentId={documentId}
                  documentName={documentName}
                  index={index}
                  chunk={chunk}
                  onOpenReference={onOpenReference}
                ></ImagePhotoView>
              </CarouselItem>
            ))}
          </CarouselContent>
          {canScroll && (
            <>
              <CarouselPrevious className="z-10 -left-3 top-20" />
              <CarouselNext className="z-10 -right-3 top-20" />
            </>
          )}
        </Carousel>
      </div>
    </PhotoProvider>
  );
}

export function ReferenceImageList({
  referenceChunks,
  messageContent,
  onOpenReference,
}: IProps) {
  const { images, cited } = useMemo(() => {
    // The marker itself selects the chunk: plain-chat numeric markers index
    // the retrieved chunks array (chip renders n + 1); agent [ID:<chunkId>]
    // markers match the chunk's own id. Either way a citation lands on its
    // own chunk regardless of the payload's retrieval order.
    const keyToPosition = buildCitationDisplayMap(messageContent);

    const cited: IReferenceChunk[] = [];
    const images: ImageItem[] = [];
    for (const [key, position] of keyToPosition) {
      const chunk = resolveCitationChunk(referenceChunks, key);
      if (!chunk) continue;
      if (chunk.image_refs?.length) cited.push(chunk);
      if (
        !chunk.image_id ||
        !chunk.document_id ||
        chunk.image_refs?.some((ref) => ref.image_id === chunk.image_id)
      )
        continue;
      images.push({
        id: chunk.image_id,
        documentId: chunk.document_id,
        documentName: chunk.document_name,
        index: typeof key === 'number' ? key : position,
        chunk,
      });
    }
    images.sort((a, b) => a.index - b.index);
    return { images, cited };
  }, [messageContent, referenceChunks]);

  const imageCount = images.length;

  return (
    <>
      {imageCount > 0 && (
        <section className="@container w-full">
          <ImageCarousel images={images} onOpenReference={onOpenReference} />
        </section>
      )}
      <ChunkReferenceImages chunks={cited} />
    </>
  );
}

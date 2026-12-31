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

import {
  buildDocumentImageUrl,
  useAuthenticatedImageUrl,
} from '@/components/image';
import { TableChunkPattern, sanitizeChunkText } from '@/utils/dom-util';
import { Button } from '@/components/ui/button';
import type { IReferenceChunk } from '@/interfaces/database/chat';
import type { IChunkImageRef } from '@/interfaces/database/dataset';
import {
  Fragment,
  useEffect,
  useRef,
  useState,
  type MouseEvent,
  type ReactNode,
  type SyntheticEvent,
} from 'react';
import { useTranslation } from 'react-i18next';
import { PhotoProvider, PhotoView } from 'react-photo-view';

interface ChunkImagesProps {
  content: string;
  refs?: IChunkImageRef[];
  documentId?: string;
  chunkId?: string;
  showExcerpt?: boolean;
  children?: ReactNode;
}

function stopClick(event: MouseEvent) {
  event.stopPropagation();
}

function ChunkImage({
  url,
  caption,
  showCaption,
}: {
  url: string;
  caption?: string;
  showCaption?: boolean;
}) {
  const target = useRef<HTMLSpanElement>(null);
  const [failedSrc, setFailedSrc] = useState<string>();
  const [visible, setVisible] = useState(
    () => typeof IntersectionObserver === 'undefined',
  );
  useEffect(() => {
    if (!target.current) return;
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting) {
          observer.disconnect();
          setVisible(true);
        }
      },
      { rootMargin: '160px' },
    );
    observer.observe(target.current);
    return () => observer.disconnect();
  }, []);
  const { src, status } = useAuthenticatedImageUrl(visible ? url : null);
  const { t } = useTranslation();
  const label = caption || t('chunk.documentFigure');
  if (!visible)
    return <span ref={target} aria-hidden className="inline-block size-28" />;
  if (status === 'error' || (src && failedSrc === src)) {
    return (
      <span className="text-sm text-text-secondary">
        {t('chunk.figureUnavailable')}
      </span>
    );
  }
  if (!src) return <span aria-hidden className="inline-block size-28" />;

  return (
    <figure className="min-w-0 max-w-full">
      <PhotoView src={src}>
        <Button
          type="button"
          variant="ghost"
          size="auto"
          aria-label={label}
          onClick={stopClick}
        >
          <img
            src={src}
            alt={label}
            onError={() => setFailedSrc(src)}
            loading="lazy"
            className="max-h-28 max-w-full rounded object-contain"
          />
        </Button>
      </PhotoView>
      {showCaption && caption && (
        <figcaption className="mt-1 break-words text-sm text-text-secondary">
          {caption}
        </figcaption>
      )}
    </figure>
  );
}

const thumbnailBatch = 4;

function Thumbnails({
  refs,
  imageUrl,
  showCaption,
}: {
  refs: IChunkImageRef[];
  imageUrl: (ref: IChunkImageRef) => string;
  showCaption?: boolean;
}) {
  const { t } = useTranslation();
  const [count, setCount] = useState(thumbnailBatch);
  return (
    <div className="my-2 flex flex-wrap items-center gap-2">
      {refs.slice(0, count).map((ref) => (
        <ChunkImage
          key={ref.image_id}
          url={imageUrl(ref)}
          caption={ref.caption}
          showCaption={showCaption}
        />
      ))}
      {count < refs.length && (
        <Button
          type="button"
          variant="ghost"
          onClick={(event: MouseEvent) => {
            event.stopPropagation();
            setCount((previous) => previous + thumbnailBatch);
          }}
        >
          {t('common.viewMore')}
        </Button>
      )}
    </div>
  );
}

function AnchoredImages({
  content,
  refs,
}: {
  content: string;
  refs: (IChunkImageRef & { src: string })[];
}) {
  const text = Array.from(content);
  const ordered = [...refs].sort(
    (left, right) => left.text_offset - right.text_offset,
  );
  const clamp = (offset: number) => Math.max(0, Math.min(offset, text.length));
  return (
    <div className="whitespace-pre-wrap break-words">
      {ordered.map((ref, index) => {
        const start = clamp(ordered[index - 1]?.text_offset ?? 0);
        const offset = clamp(ref.text_offset);
        const before = text.slice(start, offset).join('');
        return (
          <Fragment key={ref.image_id}>
            {before}
            <div className="my-2 whitespace-normal">
              <ChunkImage
                url={ref.src}
                caption={ref.caption}
                showCaption={!!ref.caption && !content.includes(ref.caption)}
              />
            </div>
          </Fragment>
        );
      })}
      {text.slice(clamp(ordered.at(-1)?.text_offset ?? 0)).join('')}
    </div>
  );
}

export function ChunkImages({
  content,
  refs,
  documentId,
  chunkId,
  showExcerpt,
  children,
}: ChunkImagesProps) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(false);

  if (!refs?.length || !documentId || !chunkId) {
    return children;
  }
  const resolveURL = (ref: IChunkImageRef) =>
    buildDocumentImageUrl(ref.image_id, documentId, { chunkId });

  function handleToggle(event: SyntheticEvent<HTMLDetailsElement>) {
    setExpanded(event.currentTarget.open);
  }

  // A text offset can land inside a tag. Let the normal table renderer
  // handle the complete markup and place its figures after it.
  const table = TableChunkPattern.test(content);
  const inline =
    (!showExcerpt || expanded) &&
    (table ? (
      <>
        {showExcerpt || !children ? (
          <div
            className="max-w-full overflow-x-auto"
            dangerouslySetInnerHTML={{ __html: sanitizeChunkText(content) }}
          />
        ) : (
          children
        )}
        <Thumbnails refs={refs} imageUrl={resolveURL} showCaption />
      </>
    ) : (
      <AnchoredImages
        content={content}
        refs={refs.map((ref) => ({ ...ref, src: resolveURL(ref) }))}
      />
    ));

  return (
    <PhotoProvider>
      {showExcerpt ? (
        <>
          {(!table || !expanded) && (
            <>
              {children}
              <Thumbnails refs={refs} imageUrl={resolveURL} />
            </>
          )}
          <details onToggle={handleToggle}>
            <summary
              className="cursor-pointer text-sm text-text-secondary"
              onClick={stopClick}
            >
              {t('chunk.fullFigureContent')}
            </summary>
            {inline}
          </details>
        </>
      ) : (
        inline
      )}
    </PhotoProvider>
  );
}

export function ChunkReferenceImages({
  chunks,
}: {
  chunks?: IReferenceChunk[] | Record<string, IReferenceChunk>;
}) {
  const sources = new Map<
    string,
    {
      id: string;
      documentId: string;
      name: string;
      refs: Map<string, IChunkImageRef>;
    }
  >();
  for (const chunk of Object.values(chunks ?? {})) {
    const id = chunk.chunk_id || chunk.id;
    const documentId = chunk.document_id || chunk.doc_id;
    if (!id || !documentId || !chunk.image_refs?.length) {
      continue;
    }
    const sourceKey = JSON.stringify([documentId, id]);
    const source = sources.get(sourceKey) ?? {
      id,
      documentId,
      name: chunk.document_name || chunk.docnm_kwd || documentId,
      refs: new Map<string, IChunkImageRef>(),
    };
    for (const ref of chunk.image_refs) {
      const previous = source.refs.get(ref.image_id);
      if (
        !previous ||
        (ref.match_rank ?? Infinity) < (previous.match_rank ?? Infinity)
      ) {
        source.refs.set(ref.image_id, ref);
      }
    }
    sources.set(sourceKey, source);
  }
  if (!sources.size) {
    return null;
  }
  return (
    <PhotoProvider>
      <div className="mt-3 flex flex-col gap-3">
        {Array.from(sources, ([key, source]) => (
          <div key={key} className="min-w-0">
            <p className="break-words text-sm text-text-secondary">
              {source.name}
            </p>
            <Thumbnails
              refs={Array.from(source.refs.values()).sort(
                (a, b) =>
                  (a.match_rank || Infinity) - (b.match_rank || Infinity),
              )}
              imageUrl={(ref) =>
                buildDocumentImageUrl(ref.image_id, source.documentId, {
                  chunkId: source.id,
                })
              }
              showCaption
            />
          </div>
        ))}
      </div>
    </PhotoProvider>
  );
}

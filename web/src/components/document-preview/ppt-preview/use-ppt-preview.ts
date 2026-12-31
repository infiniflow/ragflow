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

import message from '@/components/ui/message';
import request from '@/utils/request';
import { useSize, useUnmount } from 'ahooks';
import { init } from 'pptx-preview';
import { useEffect, useLayoutEffect, useRef } from 'react';
import { getPptContentWidth, rescalePptSlides } from './utils';

export function usePptPreview(url: string) {
  const containerRef = useRef<HTMLDivElement>(null);
  const size = useSize(containerRef);
  const previewerRef = useRef<ReturnType<typeof init> | null>(null);

  useEffect(() => {
    const container = containerRef.current;
    if (!url || !container) return;

    let cancelled = false;
    previewerRef.current?.destroy();
    previewerRef.current = null;
    container.innerHTML = '';
    container.scrollTop = 0;

    const loadPreview = async () => {
      try {
        const res = await request(url, {
          method: 'GET',
          responseType: 'blob',
          onError: () => {
            message.error('Document parsing failed');
            console.error('Error loading document:', url);
          },
        });
        if (cancelled || !containerRef.current) return;

        const buffer = await res.data.arrayBuffer();
        if (cancelled || !containerRef.current) return;

        // pptx-preview renders slides at a fixed pixel width, then CSS scaling
        // handles subsequent container resizes without re-parsing the file.
        const pptxPreviewer = init(container, {
          width: getPptContentWidth(container),
          mode: 'list',
        });
        previewerRef.current = pptxPreviewer;
        await pptxPreviewer.preview(buffer);

        if (cancelled || previewerRef.current !== pptxPreviewer) return;
        rescalePptSlides(container, getPptContentWidth(container));
      } catch {
        if (!cancelled) message.error('ppt parse failed');
      }
    };

    loadPreview();

    return () => {
      cancelled = true;
    };
  }, [url]);

  useLayoutEffect(() => {
    const container = containerRef.current;
    if (!container || !size?.width) return;
    rescalePptSlides(container, getPptContentWidth(container));
  }, [size?.width]);

  useUnmount(() => {
    previewerRef.current?.destroy();
    previewerRef.current = null;
  });

  return { containerRef };
}

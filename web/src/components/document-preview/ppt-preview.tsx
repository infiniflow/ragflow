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
import classNames from 'classnames';
import { init } from 'pptx-preview';
import { useEffect, useRef } from 'react';
interface PptPreviewerProps {
  className?: string;
  url: string;
}

export const PptPreviewer: React.FC<PptPreviewerProps> = ({
  className,
  url,
}) => {
  // const url = useGetDocumentUrl();
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!url) return;
    let cancelled = false;

    const fetchDocument = async () => {
      const res = await request(url, {
        method: 'GET',
        responseType: 'blob',
        onError: () => {
          message.error('Document parsing failed');
          console.error('Error loading document:', url);
        },
      });
      try {
        const arrayBuffer = await res.data.arrayBuffer();
        if (cancelled || !containerRef.current) return;
        // init() always appends a fresh wrapper; clear any previous render so
        // React StrictMode's double-invoked effect doesn't stack two containers.
        containerRef.current.innerHTML = '';
        const width = containerRef.current.clientWidth - 50;
        const height = containerRef.current.clientHeight - 50;
        const pptxPreviewer = init(containerRef.current, { width, height });
        pptxPreviewer.preview(arrayBuffer);
      } catch {
        message.error('ppt parse failed');
      }
    };

    fetchDocument();

    return () => {
      cancelled = true;
    };
  }, [url]);

  return (
    <div
      ref={containerRef}
      className={classNames(
        'relative w-full h-full p-4 bg-background-paper border border-border-normal rounded-md ppt-previewer',
        // Preserve the slide renderer's image dimensions inside its crop boxes.
        '[&_.pptx-preview-slide-wrapper_img]:max-w-none [&_.pptx-preview-slide-wrapper_img]:[height:revert-layer]',
        className,
      )}
    />
  );
};

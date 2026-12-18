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
import { Spin } from '@/components/ui/spin';
import request from '@/utils/request';
import { decodeBlobText } from '@/utils/file-util';
import { useVirtualizer } from '@tanstack/react-virtual';
import classNames from 'classnames';
import { useEffect, useMemo, useRef, useState } from 'react';

type TxtPreviewerProps = { className?: string; url: string };

// Same failure mode as large PDFs: painting a multi-MB plain text node keeps
// growing the render tree until the tab crashes. Above this size the file is
// shown as a virtualized line window instead of one <pre> block.
const VIRTUALIZE_CHAR_THRESHOLD = 500_000;

// JSON.parse over a multi-MB text file is a main-thread stall, and business
// error payloads are always small; only probe bounded input.
const BUSINESS_ERROR_PROBE_LIMIT = 64_000;

export const TxtPreviewer = ({ className, url }: TxtPreviewerProps) => {
  // const url = useGetDocumentUrl();
  const [loading, setLoading] = useState(false);
  const [data, setData] = useState<string>('');
  const scrollRef = useRef<HTMLDivElement>(null);

  const lines = useMemo(
    () => (data.length > VIRTUALIZE_CHAR_THRESHOLD ? data.split('\n') : null),
    [data],
  );

  const virtualizer = useVirtualizer({
    count: lines?.length ?? 0,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 20,
    overscan: 12,
  });

  // Business errors come back as HTTP 200 JSON bodies (e.g.
  // {"code":102,"message":"document not found"}). Detect that shape and
  // surface the message instead of painting raw JSON as file content.
  const extractBusinessError = (text: string): string | null => {
    if (text.length > BUSINESS_ERROR_PROBE_LIMIT) return null;
    try {
      const parsed = JSON.parse(text) as {
        code?: unknown;
        message?: unknown;
      };
      if (
        parsed &&
        typeof parsed === 'object' &&
        typeof parsed.code === 'number' &&
        parsed.code !== 0 &&
        typeof parsed.message === 'string'
      ) {
        return parsed.message;
      }
    } catch {
      // Plain text document content.
    }
    return null;
  };

  useEffect(() => {
    if (!url) {
      setLoading(false);
      setData('');
      return;
    }
    let cancelled = false;
    const fetchTxt = async () => {
      setLoading(true);
      const res = await request(url, {
        method: 'GET',
        responseType: 'blob',
        onError: (err: any) => {
          if (cancelled) return;
          message.error('Failed to load file');
          console.error('Error loading file:', err);
        },
      });
      if (cancelled) return;
      // Handles UTF-8/UTF-16 (BOM) as well as GB2312/GBK files
      const text = await decodeBlobText(res.data);
      if (cancelled) return;
      const businessError = extractBusinessError(text);
      if (businessError) {
        message.error(businessError);
        setData('');
        setLoading(false);
        return;
      }
      setData(text);
      setLoading(false);
    };
    fetchTxt();
    return () => {
      cancelled = true;
    };
  }, [url]);
  return (
    <div
      ref={scrollRef}
      className={classNames(
        'relative w-full h-full p-4 overflow-auto bg-background-paper border border-border-normal rounded-md',
        className,
      )}
    >
      {loading && (
        <div className="absolute inset-0 flex items-center justify-center">
          <Spin />
        </div>
      )}

      {!loading && lines && (
        <div
          className="p-2 font-mono text-sm"
          style={{
            position: 'relative',
            height: virtualizer.getTotalSize(),
          }}
        >
          {virtualizer.getVirtualItems().map((virtualItem) => (
            <div
              key={virtualItem.key}
              data-index={virtualItem.index}
              ref={virtualizer.measureElement}
              className="whitespace-pre-wrap break-words"
              style={{
                position: 'absolute',
                top: 0,
                left: 0,
                width: '100%',
                transform: `translateY(${virtualItem.start}px)`,
              }}
            >
              {lines[virtualItem.index]}
            </div>
          ))}
        </div>
      )}

      {!loading && !lines && (
        <pre className="whitespace-pre-wrap p-2 ">{data}</pre>
      )}
    </div>
  );
};

// --- enterprise overlay note ---
// Upstream-file edits in this OSS-synced file:
// 1. Line-level virtualization for multi-MB text files (tab-crash fix).
// 2. Business-error JSON probe now skipped above 64KB to avoid a main-thread
//    parse stall. Re-apply on upstream re-sync if dropped.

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
import { MarkdownRemarkPluginsLite } from '@/constants/markdown-remark-plugins';
import { cn } from '@/lib/utils';
import FileError from '@/pages/document-viewer/file-error';
import request from '@/utils/request';
import { useVirtualizer } from '@tanstack/react-virtual';
import React, { useEffect, useMemo, useRef, useState } from 'react';
import ReactMarkdown from 'react-markdown';
import type { PluggableList } from 'unified';

interface MdProps {
  // filePath: string;
  className?: string;
  url: string;
}

// A single very large markdown tree renders thousands of DOM nodes at once
// and can crash the tab (same failure mode as large PDFs). Above this size
// the document is split into top-level blocks and only the visible window is
// mounted, the way the chunk list virtualizes its cards.
const VIRTUALIZE_CHAR_THRESHOLD = 200_000;
const VIRTUALIZE_BLOCK_THRESHOLD = 80;

const LIST_LINE_RE = /^\s*(?:[-*+]|\d+[.)])\s/;
const CODE_FENCE_RE = /^\s{0,3}(`{3,}|~{3,})/;

// Split at blank lines that terminate a top-level block. Blanks inside fenced
// code, loose lists, and lazy-continued paragraphs are kept so each fragment
// parses exactly like the corresponding region of the original document.
export function splitMarkdownBlocks(text: string): string[] {
  const lines = text.split('\n');
  const blocks: string[] = [];
  let current: string[] = [];
  let fenceChar = '';

  const flush = () => {
    if (current.length) {
      blocks.push(current.join('\n'));
      current = [];
    }
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const fence = line.match(CODE_FENCE_RE);
    if (fence) {
      if (!fenceChar) {
        fenceChar = fence[1][0];
      } else if (line.trim().startsWith(fenceChar.repeat(3))) {
        fenceChar = '';
      }
    }
    if (!fenceChar && line.trim() === '') {
      let j = i + 1;
      while (j < lines.length && lines[j].trim() === '') j++;
      const next = lines[j];
      const listBlock = current.length > 0 && LIST_LINE_RE.test(current[0]);
      const continuesList =
        listBlock &&
        next !== undefined &&
        (LIST_LINE_RE.test(next) || /^\s{2,}\S/.test(next));
      if (!continuesList) {
        flush();
        continue;
      }
    }
    current.push(line);
  }
  flush();
  return blocks;
}

const PROSE_CLASSES =
  "prose max-w-none dark:prose-invert prose-headings:text-text-primary prose-p:text-text-primary prose-strong:text-text-primary prose-li:text-text-primary prose-blockquote:text-text-secondary prose-blockquote:border-border-secondary prose-a:text-accent-primary prose-a:no-underline hover:prose-a:underline prose-code:bg-bg-elevated prose-code:rounded prose-code:px-1.5 prose-code:py-0.5 prose-code:before:content-[''] prose-code:after:content-[''] prose-pre:bg-bg-elevated prose-th:bg-bg-elevated prose-th:text-text-primary prose-td:text-text-primary prose-hr:border-border-secondary";

const MdContent: React.FC<MdProps> = ({ url, className }) => {
  const [content, setContent] = useState<string>('');
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(Boolean(url));
  const scrollRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!url) {
      return;
    }

    let cancelled = false;

    const fetchMarkdown = async () => {
      try {
        const res = await request(url, {
          method: 'GET',
          responseType: 'blob',
          onError: (err: unknown) => {
            console.error('Error loading markdown file:', err);
          },
        });
        if (cancelled) return;

        const blob = res.data;
        const text = await blob.text();
        if (cancelled) return;
        setContent(text);
      } catch (err: unknown) {
        if (cancelled) return;
        const messageText =
          err instanceof Error ? err.message : 'Failed to fetch markdown file';
        setError(messageText);
        message.error('Failed to load file');
      } finally {
        if (!cancelled) {
          setLoading(false);
        }
      }
    };

    fetchMarkdown();
    return () => {
      cancelled = true;
    };
  }, [url]);

  const blocks = useMemo(() => {
    if (content.length < VIRTUALIZE_CHAR_THRESHOLD) return null;
    const parts = splitMarkdownBlocks(content);
    return parts.length > VIRTUALIZE_BLOCK_THRESHOLD ? parts : null;
  }, [content]);

  const virtualizer = useVirtualizer({
    count: blocks?.length ?? 0,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 80,
    overscan: 6,
  });

  if (error) return <FileError>{error}</FileError>;

  return (
    <div
      ref={scrollRef}
      style={{ padding: 4, overflow: 'scroll' }}
      className={cn(
        className,
        'markdown-body relative h-[calc(100vh - 200px)]',
      )}
    >
      {loading && (
        <div className="absolute inset-0 flex items-center justify-center">
          <Spin />
        </div>
      )}
      {!loading && blocks && (
        <article
          className={PROSE_CLASSES}
          style={{ position: 'relative', height: virtualizer.getTotalSize() }}
        >
          {virtualizer.getVirtualItems().map((virtualItem) => (
            <div
              key={virtualItem.key}
              data-index={virtualItem.index}
              ref={virtualizer.measureElement}
              style={{
                position: 'absolute',
                top: 0,
                left: 0,
                width: '100%',
                transform: `translateY(${virtualItem.start}px)`,
              }}
            >
              <ReactMarkdown
                remarkPlugins={MarkdownRemarkPluginsLite as PluggableList}
              >
                {blocks[virtualItem.index]}
              </ReactMarkdown>
            </div>
          ))}
        </article>
      )}
      {!loading && !blocks && (
        <article className={PROSE_CLASSES}>
          <ReactMarkdown
            remarkPlugins={MarkdownRemarkPluginsLite as PluggableList}
          >
            {content}
          </ReactMarkdown>
        </article>
      )}
    </div>
  );
};

export const Md: React.FC<MdProps> = (props) => (
  <MdContent key={props.url} {...props} />
);

export default Md;

// --- enterprise overlay note ---
// Upstream-file edits in this OSS-synced file: block-level virtualization
// (splitMarkdownBlocks + react-virtual) so large .md previews render a window
// of blocks instead of the whole tree and crash the tab. Re-apply on upstream
// re-sync if dropped.

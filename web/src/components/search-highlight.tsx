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

import { cn } from '@/lib/utils';
import { escapeRegExp } from 'lodash';
import { Fragment, useMemo } from 'react';

type SearchHighlightProps = {
  text?: string | null;
  query: string;
  className?: string;
};

export function SearchHighlight({
  text,
  query,
  className,
}: SearchHighlightProps) {
  const safeText = text ?? '';

  const parts = useMemo(() => {
    const trimmedQuery = query.trim();
    if (!trimmedQuery) {
      return [{ text: safeText, highlight: false }];
    }

    const regex = new RegExp(`(${escapeRegExp(trimmedQuery)})`, 'gi');
    return safeText.split(regex).map((part) => ({
      text: part,
      highlight: part.toLowerCase() === trimmedQuery.toLowerCase(),
    }));
  }, [safeText, query]);

  return (
    <span className={cn('inline', className)}>
      {parts.map((part, index) =>
        part.highlight ? (
          <mark
            key={index}
            className="rounded-sm bg-accent-primary/25 text-inherit"
          >
            {part.text}
          </mark>
        ) : (
          <Fragment key={index}>{part.text}</Fragment>
        ),
      )}
    </span>
  );
}

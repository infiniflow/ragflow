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

import { Logs } from 'lucide-react';
import { useLayoutEffect, useMemo, useRef } from 'react';
import { useTranslation } from 'react-i18next';

import { cn } from '@/lib/utils';

import { parseProgressMsg } from './utils/parse-progress-msg';

interface IProgressLogPanelProps {
  progressMsg?: string;
  className?: string;
}

export function ProgressLogPanel({
  progressMsg,
  className,
}: IProgressLogPanelProps) {
  const { t } = useTranslation();
  const listRef = useRef<HTMLDivElement>(null);
  const entries = useMemo(() => parseProgressMsg(progressMsg), [progressMsg]);

  // Depend on progressMsg itself (not entries.length): backend head-trimming
  // can keep the line count unchanged while the content has changed.
  useLayoutEffect(() => {
    const el = listRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
  }, [progressMsg]);

  return (
    <div className={cn('flex min-h-0 flex-col gap-2', className)}>
      <div className="flex items-center gap-2 text-text-primary">
        <Logs className="size-5" />
        <span>{t('knowledgeCompilation.log')}</span>
      </div>
      <div
        ref={listRef}
        className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto scrollbar-auto"
      >
        {entries.map((entry) => (
          <div
            key={entry.key}
            className="flex items-center gap-2 rounded-lg border border-border-button bg-bg-card px-3 py-2"
          >
            <span
              className={cn(
                'size-2 shrink-0 rounded-full',
                entry.isError
                  ? 'bg-state-error'
                  : entry.isWarning
                    ? 'bg-state-warning'
                    : 'bg-state-success',
              )}
            />
            <span
              className={cn('break-all text-sm', {
                'text-state-error': entry.isError,
                'text-state-warning': entry.isWarning && !entry.isError,
                'text-text-primary': !entry.isError && !entry.isWarning,
              })}
            >
              {entry.text}
            </span>
          </div>
        ))}
      </div>
    </div>
  );
}

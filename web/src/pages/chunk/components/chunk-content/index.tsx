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
import 'katex/dist/katex.min.css';
import { useMemo, useState, type MouseEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { ChunkTextMode } from '../../constant';
import { renderChunkContent } from './render-content';
import styles from './index.module.less';

type Props = { content: string; textMode: ChunkTextMode };

export default function ChunkContent({ content, textMode }: Props) {
  const { t } = useTranslation();
  // A changed string resets the view synchronously, including same-id updates.
  // Unmounting a virtual row also returns it to rendered mode.
  const [view, setView] = useState({
    source: content,
    raw: false,
    expanded: false,
  });
  if (view.source !== content)
    setView({ source: content, raw: false, expanded: false });
  const raw = view.source === content && view.raw;
  const expanded =
    textMode === ChunkTextMode.Full ||
    (view.source === content && view.expanded);
  const result = useMemo(() => {
    try {
      return renderChunkContent(content, t('chunk.formulaFailed'));
    } catch {
      return null;
    }
  }, [content, t]);
  const handleViewToggle = (event: MouseEvent<HTMLButtonElement>) => {
    event.stopPropagation();
    setView({ ...view, raw: !raw });
  };
  const handleExpandToggle = (event: MouseEvent<HTMLButtonElement>) => {
    event.stopPropagation();
    setView({ ...view, expanded: !expanded });
  };
  return (
    <div className={styles.container}>
      <div className="flex flex-wrap gap-1 mb-1">
        <Button
          size="sm"
          variant="ghost"
          aria-pressed={raw}
          onClick={handleViewToggle}
        >
          {t(raw ? 'chunk.renderedView' : 'chunk.originalView')}
        </Button>
        {!raw && textMode === ChunkTextMode.Ellipse && (
          <Button
            size="sm"
            variant="ghost"
            aria-expanded={expanded}
            onClick={handleExpandToggle}
          >
            {t(expanded ? 'chunk.collapseContent' : 'chunk.expandContent')}
          </Button>
        )}
      </div>
      {(!result || result.failures > 0) && (
        <p
          role="status"
          className="text-sm text-text-secondary mb-1 break-words"
        >
          {t(result ? 'chunk.formulaFailed' : 'chunk.contentFailed')}
        </p>
      )}
      {raw || !result ? (
        <pre
          className={`${styles.original} ${!raw && !expanded ? styles.collapsed : ''}`}
          data-chunk-original
        >
          {content}
        </pre>
      ) : (
        <div
          data-chunk-rendered
          className={`${styles.rendered} ${expanded ? '' : styles.collapsed}`}
          dangerouslySetInnerHTML={{ __html: result.html }}
        />
      )}
    </div>
  );
}

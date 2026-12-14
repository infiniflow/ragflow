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

import { useIsDarkTheme } from '@/components/theme-provider';
import { Button } from '@/components/ui/button';
import { useSetModalState, useTranslate } from '@/hooks/common-hooks';
import { Loader2 } from 'lucide-react';
import {
  lazy,
  Suspense,
  useCallback,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import BackendServiceApi, { type ApiServiceInfo } from './backend-service-api';
import MarkdownToc from './markdown-toc';

const LazyMarkdownPreview = lazy(() => import('./progressive-markdown'));

const removeFrontmatter = (content: string): string => {
  const lines = content.split('\n');
  if (lines[0]?.trim() === '---') {
    const endIndex = lines.slice(1).findIndex((line) => line.trim() === '---');
    if (endIndex !== -1) {
      return lines.slice(endIndex + 2).join('\n');
    }
  }
  return content;
};

interface ApiContentProps {
  source: string;
  additionalSource?: string;
  service?: ApiServiceInfo;
  renderApiKeyModal: (hideModal: () => void) => ReactNode;
  footer?: ReactNode;
}

const ApiContent = ({
  source,
  additionalSource,
  service,
  renderApiKeyModal,
  footer,
}: ApiContentProps) => {
  const { t } = useTranslate('setting');

  const {
    visible: apiKeyVisible,
    hideModal: hideApiKeyModal,
    showModal: showApiKeyModal,
  } = useSetModalState();

  const {
    visible: tocVisible,
    hideModal: hideToc,
    showModal: showToc,
  } = useSetModalState();

  const isDarkTheme = useIsDarkTheme();

  const cleanDoc = useMemo(
    () =>
      additionalSource
        ? `${removeFrontmatter(source).trimEnd()}\n\n${removeFrontmatter(additionalSource)}`
        : removeFrontmatter(source),
    [source, additionalSource],
  );

  // Ref wrapping the lazily-mounted markdown preview. The TOC scopes its heading
  // queries to this element, and only mounts once the preview is actually in the
  // DOM (not while its lazy chunk is still suspended).
  const previewRef = useRef<HTMLElement | null>(null);
  const [previewMounted, setPreviewMounted] = useState(false);
  const setPreviewRef = useCallback((el: HTMLDivElement | null) => {
    previewRef.current = el;
    setPreviewMounted(el !== null);
  }, []);

  return (
    <div className="flex h-full min-h-0 w-full min-w-0 flex-col">
      <BackendServiceApi show={showApiKeyModal} service={service} />

      <div className="text-left py-4">
        <Button onClick={tocVisible ? hideToc : showToc}>
          {tocVisible ? t('hideToc') : t('showToc')}
        </Button>
      </div>
      <section className="flex flex-col gap-2 pb-5 flex-1 min-h-0 overflow-auto mb-4">
        {tocVisible && previewMounted && <MarkdownToc container={previewRef} />}
        <Suspense
          fallback={
            <div className="flex justify-center py-10">
              <Loader2 className="size-5 animate-spin text-text-secondary" />
            </div>
          }
        >
          <div ref={setPreviewRef}>
            <LazyMarkdownPreview source={cleanDoc} isDarkTheme={isDarkTheme} />
          </div>
        </Suspense>
      </section>
      {footer}
      {apiKeyVisible && renderApiKeyModal(hideApiKeyModal)}
    </div>
  );
};

export default ApiContent;

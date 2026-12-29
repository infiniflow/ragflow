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
import { decodeBlobText } from '@/utils/file-util';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { PreviewError, PreviewLoading } from './preview-feedback';
import { SandboxedHtml } from './sandboxed-html';
import { usePreviewFile } from './use-preview-file';

type HtmlPreviewerProps = {
  className?: string;
  url: string;
};

type HtmlDecodeState = {
  source: ArrayBuffer | null;
  html: string | null;
  decoding: boolean;
  error: string;
};

export function HtmlPreviewer({ className, url }: HtmlPreviewerProps) {
  const { t } = useTranslation();
  const { data, loading, error } = usePreviewFile(url);
  const [decoded, setDecoded] = useState<HtmlDecodeState>({
    source: null,
    html: null,
    decoding: false,
    error: '',
  });

  // Reset during render when a new response arrives. This avoids a second
  // render caused by synchronously clearing state inside the decode effect.
  if (decoded.source !== data) {
    setDecoded({
      source: data,
      html: null,
      decoding: data !== null,
      error: '',
    });
  }

  useEffect(() => {
    if (!data) return;
    let cancelled = false;

    decodeBlobText(data)
      .then((html) => {
        if (!cancelled) {
          setDecoded({ source: data, html, decoding: false, error: '' });
        }
      })
      .catch((decodeFailure: unknown) => {
        if (cancelled) return;
        setDecoded({
          source: data,
          html: null,
          decoding: false,
          error:
            decodeFailure instanceof Error
              ? decodeFailure.message
              : t('common.documentPreview.decodeFailed'),
        });
      });

    return () => {
      cancelled = true;
    };
  }, [data, t]);

  const displayError = error || decoded.error;

  return (
    <div
      className={cn(
        'relative h-full min-h-0 w-full overflow-hidden rounded-md border border-border-normal bg-background-paper',
        className,
      )}
    >
      {(loading || decoded.decoding) && <PreviewLoading />}
      {displayError ? (
        <PreviewError>{displayError}</PreviewError>
      ) : (
        decoded.html !== null && (
          <SandboxedHtml
            html={decoded.html}
            title={t('common.documentPreview.htmlTitle')}
          />
        )
      )}
    </div>
  );
}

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
import { decodeBlobText, formatBytes } from '@/utils/file-util';
import dayjs from 'dayjs';
import { Paperclip } from 'lucide-react';
import PostalMime, {
  type Address,
  type Attachment,
  type Email,
  type Mailbox,
} from 'postal-mime';
import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { v4 as uuid } from 'uuid';
import { PreviewError, PreviewLoading } from './preview-feedback';
import { SandboxedHtml } from './sandboxed-html';
import { usePreviewFile } from './use-preview-file';

function formatMailbox(mailbox: Mailbox): string {
  if (!mailbox.name) return mailbox.address;
  return `${mailbox.name} <${mailbox.address}>`;
}

function formatAddress(address?: Address): string {
  if (!address) return '';
  if (address.group) {
    return `${address.name}: ${address.group.map(formatMailbox).join(', ')}`;
  }
  return formatMailbox(address);
}

function formatAddresses(addresses?: Address[]): string {
  return addresses?.map(formatAddress).filter(Boolean).join(', ') ?? '';
}

function formatEmailDate(value?: string): string {
  if (!value) return '';
  const date = dayjs(value);
  return date.isValid() ? date.format('YYYY-MM-DD HH:mm:ss') : value;
}

function getAttachmentSize(attachment: Attachment): number {
  return typeof attachment.content === 'string'
    ? new TextEncoder().encode(attachment.content).byteLength
    : attachment.content.byteLength;
}

type EmlPreviewerProps = {
  className?: string;
  url: string;
};

type EmailParseState = {
  source: ArrayBuffer | null;
  email: Email | null;
  rawSource: string | null;
  parsing: boolean;
  parseFallback: boolean;
  error: string;
};

function createEmailParseState(source: ArrayBuffer | null): EmailParseState {
  return {
    source,
    email: null,
    rawSource: null,
    parsing: source !== null,
    parseFallback: false,
    error: '',
  };
}

export function EmlPreviewer({ className, url }: EmlPreviewerProps) {
  const { t } = useTranslation();
  const { data, loading, error: fetchError } = usePreviewFile(url);
  const [parsed, setParsed] = useState<EmailParseState>(() =>
    createEmailParseState(null),
  );

  if (parsed.source !== data) {
    setParsed(createEmailParseState(data));
  }

  useEffect(() => {
    if (!data) return;
    let cancelled = false;

    const parseEmail = async () => {
      try {
        const email = await PostalMime.parse(data, {
          rfc822Attachments: true,
        });
        if (!cancelled) {
          setParsed({
            ...createEmailParseState(data),
            email,
            parsing: false,
          });
        }
      } catch {
        try {
          const rawSource = await decodeBlobText(data);
          if (!cancelled) {
            setParsed({
              ...createEmailParseState(data),
              rawSource,
              parsing: false,
              parseFallback: true,
            });
          }
        } catch (decodeFailure: unknown) {
          if (cancelled) return;
          setParsed({
            ...createEmailParseState(data),
            parsing: false,
            error:
              decodeFailure instanceof Error
                ? decodeFailure.message
                : t('common.documentPreview.decodeFailed'),
          });
        }
      }
    };

    void parseEmail();
    return () => {
      cancelled = true;
    };
  }, [data, t]);

  const { email, rawSource, parsing, parseFallback } = parsed;
  const displayError = fetchError || parsed.error;
  const headerRows = email
    ? [
        {
          label: t('common.documentPreview.from'),
          value: formatAddress(email.from),
        },
        {
          label: t('common.documentPreview.to'),
          value: formatAddresses(email.to),
        },
        {
          label: t('common.documentPreview.cc'),
          value: formatAddresses(email.cc),
        },
        {
          label: t('common.documentPreview.date'),
          value: formatEmailDate(email.date),
        },
      ].filter((row) => row.value)
    : [];

  // Attachments may share a file name and Content-ID, so each parsed list gets
  // its own stable ids instead of a name- or index-derived key.
  const attachmentRows = useMemo(
    () =>
      email?.attachments.map((attachment) => ({
        attachment,
        key: uuid(),
      })) ?? [],
    [email],
  );

  return (
    <div
      className={cn(
        'relative h-full min-h-0 w-full overflow-auto rounded-md border border-border-normal bg-background-paper',
        className,
      )}
    >
      {(loading || parsing) && <PreviewLoading />}
      {displayError ? (
        <PreviewError>{displayError}</PreviewError>
      ) : (
        <>
          {parseFallback && (
            <div
              role="status"
              className="border-b border-border-normal p-3 text-sm text-text-secondary"
            >
              {t('common.documentPreview.emailParseFallback')}
            </div>
          )}

          {rawSource !== null && (
            <pre className="whitespace-pre-wrap break-words p-4 text-sm text-text-primary">
              {rawSource}
            </pre>
          )}

          {email && (
            <>
              <header className="space-y-3 border-b border-border-normal p-4">
                <h2 className="break-words text-base font-semibold text-text-primary">
                  {email.subject || t('common.documentPreview.noSubject')}
                </h2>
                <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-sm">
                  {headerRows.map((row) => (
                    <div
                      key={row.label}
                      className="col-span-2 grid grid-cols-subgrid"
                    >
                      <dt className="text-text-secondary">{row.label}</dt>
                      <dd className="min-w-0 break-words text-text-primary">
                        {row.value}
                      </dd>
                    </div>
                  ))}
                </dl>
              </header>

              {email.html ? (
                <SandboxedHtml
                  html={email.html}
                  title={t('common.documentPreview.emailHtmlTitle')}
                  className="h-[60vh] min-h-80"
                />
              ) : (
                <pre className="whitespace-pre-wrap break-words p-4 text-sm text-text-primary">
                  {email.text || t('common.documentPreview.emptyEmailBody')}
                </pre>
              )}

              {attachmentRows.length > 0 && (
                <section className="border-t border-border-normal p-4">
                  <h3 className="mb-2 flex items-center gap-2 text-sm font-medium text-text-primary">
                    <Paperclip className="size-4" />
                    {t('common.documentPreview.attachments', {
                      count: attachmentRows.length,
                    })}
                  </h3>
                  <ul className="space-y-2">
                    {attachmentRows.map(({ attachment, key }) => (
                      <li
                        key={key}
                        className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm"
                      >
                        <span className="min-w-0 break-words text-text-primary">
                          {attachment.filename ||
                            t('common.documentPreview.unnamedAttachment')}
                        </span>
                        <span className="text-text-secondary">
                          {attachment.mimeType} ·{' '}
                          {formatBytes(getAttachmentSize(attachment))}
                        </span>
                      </li>
                    ))}
                  </ul>
                </section>
              )}
            </>
          )}
        </>
      )}
    </div>
  );
}

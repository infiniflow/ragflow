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

import DocumentPreview from '@/components/document-preview';
import SvgIcon from '@/components/svg-icon';
import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import { ResizableHandle, ResizablePanel } from '@/components/ui/resizable';
import {
  useGetChunkHighlights,
  useGetDocumentUrl,
} from '@/hooks/use-document-request';
import { getExtension } from '@/utils/document-util';
import { X } from 'lucide-react';
import { Fragment } from 'react';
import type { RefObject } from 'react';
import { useTranslation } from 'react-i18next';
import type { IReferenceChunk } from '@/interfaces/database/chat';
import { useReferencePanelSlide } from './use-reference-panel-slide';

export type ChatReference = {
  documentId: string;
  chunk: IReferenceChunk;
};

type ChatReferencePanelProps = {
  reference: ChatReference;
  onClose: () => void;
};

export function ChatReferencePanel({
  reference,
  onClose,
}: ChatReferencePanelProps) {
  const { t } = useTranslation();
  const { documentId, chunk } = reference;
  const fileName = chunk.document_name || chunk.docnm_kwd || '';
  const getDocumentUrl = useGetDocumentUrl(documentId);
  const url = getDocumentUrl(documentId);
  const { highlights, setWidthAndHeight } = useGetChunkHighlights(chunk);
  const fileType = getExtension(fileName || 'pdf');
  const positions = Array.isArray(chunk?.positions) ? chunk.positions : [];

  return (
    <aside
      className="flex h-full w-full min-w-[400px] flex-col bg-bg-base"
      aria-label={fileName}
      data-testid="chat-reference-panel"
    >
      <div className="flex h-14 shrink-0 items-center gap-2 px-5">
        <SvgIcon name={`file-icon/${getExtension(fileName)}`} width={16} />
        <TruncatedText
          as="h3"
          className="min-w-0 flex-1 truncate text-base text-text-primary"
          tooltip={fileName}
        >
          {fileName}
        </TruncatedText>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="shrink-0"
          onClick={onClose}
          aria-label={t('common.close')}
          data-testid="chat-reference-panel-close"
        >
          <X className="size-4" />
        </Button>
      </div>
      <div className="relative min-h-0 flex-1">
        <div className="absolute inset-0 overflow-hidden [&>section]:h-full [&>section]:min-h-0">
          {url && documentId ? (
            <DocumentPreview
              className="h-full w-full !border-0 p-0 [&_.PdfHighlighter]:overflow-x-hidden"
              fileType={fileType || 'pdf'}
              highlights={highlights}
              setWidthAndHeight={setWidthAndHeight}
              url={url}
              positions={positions}
              pdfScaleValue="page-width"
            />
          ) : null}
        </div>
      </div>
    </aside>
  );
}

type ResizableReferencePanelProps = {
  reference: ChatReference;
  defaultSize: number;
  minSize: number;
  maxSize: number;
  containerRef: RefObject<HTMLDivElement | null>;
  onClose: () => void;
};

export function ResizableReferencePanel({
  reference,
  defaultSize,
  minSize,
  maxSize,
  containerRef,
  onClose,
}: ResizableReferencePanelProps) {
  const { measureRef, overrideFlexGrow } = useReferencePanelSlide({
    defaultSize,
    containerRef,
  });

  return (
    <Fragment>
      <ResizableHandle
        aria-label="Resize reference panel"
        className="bg-border-button"
      />
      <ResizablePanel
        defaultSize={defaultSize}
        minSize={minSize}
        maxSize={maxSize}
        className="min-h-0 min-w-0 overflow-hidden"
        style={
          overrideFlexGrow === null ? undefined : { flexGrow: overrideFlexGrow }
        }
      >
        <div ref={measureRef} className="h-full w-full">
          <ChatReferencePanel reference={reference} onClose={onClose} />
        </div>
      </ResizablePanel>
    </Fragment>
  );
}

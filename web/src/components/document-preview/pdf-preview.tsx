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

import type { PDFDocumentProxy } from 'pdfjs-dist';
import { memo, useEffect, useRef, useState } from 'react';
import {
  AreaHighlight,
  Highlight,
  IHighlight,
  PdfHighlighter,
  PdfLoader,
  Popup,
} from 'react-pdf-highlighter';

import { Spin } from '@/components/ui/spin';
// import FileError from '@/pages/document-viewer/file-error';
import { Authorization } from '@/constants/authorization';
import { cn } from '@/lib/utils';
import { getSourceLocatePageNumber } from '@/ee/utils/source-locate-private';
import FileError from '@/pages/document-viewer/file-error';
import { getAuthorization } from '@/utils/authorization-util';
import { useCatchDocumentError } from './hooks';
type PdfLoaderProps = React.ComponentProps<typeof PdfLoader> & {
  httpHeaders?: Record<string, string>;
  standardFontDataUrl?: string;
  // PdfLoader spreads its props straight into pdf.js getDocument, so these
  // are real pdf.js parameters: skip the full-document auto prefetch on long
  // PDFs (falls back to a single full download when the server has no Range
  // support, so it is safe either way).
  disableAutoFetch?: boolean;
  rangeChunkSize?: number;
};

const Loader = PdfLoader as React.ComponentType<PdfLoaderProps>;
export type PdfPageLocator = (
  pdf: PDFDocumentProxy,
  signal: AbortSignal,
) => Promise<number | undefined>;

export interface IProps {
  highlights?: IHighlight[];
  locatePage?: PdfPageLocator;
  setWidthAndHeight?: (width: number, height: number) => void;
  url: string;
  className?: string;
  pdfScaleValue?: string;
}
const HighlightPopup = ({
  comment,
}: {
  comment: { text: string; emoji: string };
}) =>
  comment.text ? (
    <div className="Highlight__popup">
      {comment.emoji} {comment.text}
    </div>
  ) : null;

// Reporting the page size to the parent must happen after commit, not inside
// the render function: the parent stores it in state, and calling it mid-render
// re-entered this render on every update (page unresponsive on large PDFs).
const PageSizeReporter = ({
  pdfDocument,
  pageNumber,
  setWidthAndHeight,
}: {
  pdfDocument: PDFDocumentProxy;
  pageNumber: number;
  setWidthAndHeight?: (width: number, height: number) => void;
}) => {
  useEffect(() => {
    if (!setWidthAndHeight) return;
    let cancelled = false;
    pdfDocument.getPage(pageNumber).then(
      (page) => {
        if (cancelled) return;
        const viewport = page.getViewport({ scale: 1 });
        setWidthAndHeight(viewport.width, viewport.height);
      },
      () => {},
    );
    return () => {
      cancelled = true;
    };
  }, [pdfDocument, pageNumber, setWidthAndHeight]);
  return null;
};

// TODO: merge with DocumentPreviewer
const PdfPreview = ({
  highlights: state,
  locatePage,
  setWidthAndHeight,
  url,
  className,
  pdfScaleValue,
}: IProps) => {
  // const url = useGetDocumentUrl();

  const ref = useRef<(highlight: IHighlight) => void>(() => {});
  const error = useCatchDocumentError(url);
  const highlighterRef = useRef<PdfHighlighter<IHighlight>>(null);
  const [readyPDF, setReadyPDF] = useState<{
    url: string;
    document: PDFDocumentProxy;
  }>();
  useEffect(() => {
    const viewer = highlighterRef.current?.viewer;
    if (!locatePage || !viewer || readyPDF?.url !== url) return;

    const controller = new AbortController();
    void locatePage(readyPDF.document, controller.signal).then(
      (pageNumber) => {
        if (
          !controller.signal.aborted &&
          pageNumber !== undefined &&
          Number.isInteger(pageNumber) &&
          pageNumber >= 1 &&
          pageNumber <= viewer.pagesCount
        ) {
          viewer.scrollPageIntoView({ pageNumber });
        }
      },
      () => {},
    );
    return () => controller.abort();
  }, [locatePage, readyPDF, url]);

  const resetHash = () => {};

  useEffect(() => {
    let timer = null;
    if (state?.length && state?.length > 0) {
      timer = setTimeout(() => {
        ref?.current(state[0]);
      }, 100);
    }
    return () => {
      if (timer) clearTimeout(timer);
    };
  }, [state]);

  // Large-PDF page eviction. pdf.js keeps every page it has rendered (canvas
  // ~8MB each plus its text layer) alive for the whole document lifetime, so
  // jumping between chunk positions across a big PDF eventually crashes the
  // tab. After scrolling settles, reset pages outside a window around the
  // viewport; pdf.js re-renders them on demand when scrolled back into view.
  useEffect(() => {
    const viewer = highlighterRef.current?.viewer;
    if (!viewer || readyPDF?.url !== url) return;

    const RENDERING_FINISHED = 3;
    const KEEP_WINDOW = 8;
    const container = viewer.container;
    let timer: ReturnType<typeof setTimeout> | null = null;

    const evictDistantPages = () => {
      timer = null;
      // _getVisiblePages is pdf.js internals but the only reliable way to
      // know which pages sit in the viewport after a scroll settles.
      const visible = (
        viewer as unknown as {
          _getVisiblePages?: () => {
            first: number | null;
            last: number | null;
          };
        }
      )._getVisiblePages?.();
      const anchor =
        visible?.first && visible?.last
          ? Math.round((visible.first + visible.last) / 2)
          : viewer.currentPageNumber;
      if (!anchor) return;
      for (let i = 0; i < viewer.pagesCount; i++) {
        const pageNumber = i + 1;
        if (
          pageNumber >= anchor - KEEP_WINDOW &&
          pageNumber <= anchor + KEEP_WINDOW
        ) {
          continue;
        }
        const pageView = viewer.getPageView(i) as
          | { renderingState: number; reset?: () => void }
          | undefined;
        // Only drop fully rendered pages; in-flight renders are handled by
        // the rendering queue itself.
        if (pageView?.reset && pageView.renderingState === RENDERING_FINISHED) {
          pageView.reset();
        }
      }
    };

    const onScroll = () => {
      if (timer) clearTimeout(timer);
      timer = setTimeout(evictDistantPages, 500);
    };
    container.addEventListener('scroll', onScroll);
    return () => {
      container.removeEventListener('scroll', onScroll);
      if (timer) clearTimeout(timer);
    };
  }, [readyPDF, url]);

  const httpHeaders = {
    [Authorization]: getAuthorization(),
  };

  return (
    <div
      className={cn(
        'relative size-full rounded overflow-hidden',
        '[&_.pdfViewer.removePageBorders_.page]:last-of-type:mb-0',
        className,
      )}
    >
      <Loader
        key={locatePage ? url : undefined}
        url={url}
        httpHeaders={httpHeaders}
        beforeLoad={
          <div className="absolute inset-0 flex items-center justify-center">
            <Spin />
          </div>
        }
        workerSrc="/pdfjs-dist/pdf.worker.min.js"
        cMapUrl="/pdfjs-dist/cmaps/"
        cMapPacked={true}
        standardFontDataUrl="/pdfjs-dist/standard_fonts/"
        disableAutoFetch={true}
        rangeChunkSize={64 * 1024}
        errorMessage={<FileError>{error}</FileError>}
      >
        {(pdfDocument) => {
          return (
            <>
              <PageSizeReporter
                pdfDocument={pdfDocument}
                pageNumber={getSourceLocatePageNumber(state)}
                setWidthAndHeight={setWidthAndHeight}
              />
              <PdfHighlighter
                ref={highlighterRef}
                pdfDocument={pdfDocument}
                pdfScaleValue={pdfScaleValue}
                enableAreaSelection={(event) => event.altKey}
                onScrollChange={resetHash}
                scrollRef={(scrollTo) => {
                  ref.current = scrollTo;
                  if (locatePage) setReadyPDF({ url, document: pdfDocument });
                }}
                onSelectionFinished={() => null}
                highlightTransform={(
                  highlight,
                  index,
                  setTip,
                  hideTip,
                  _viewportToScaled,
                  _screenshot,
                  isScrolledTo,
                ) => {
                  const isTextHighlight = !(
                    highlight.content && highlight.content.image
                  );

                  const component = isTextHighlight ? (
                    <Highlight
                      isScrolledTo={isScrolledTo}
                      position={highlight.position}
                      comment={highlight.comment}
                    />
                  ) : (
                    <AreaHighlight
                      isScrolledTo={isScrolledTo}
                      highlight={highlight}
                      onChange={() => {}}
                    />
                  );

                  return (
                    <Popup
                      popupContent={<HighlightPopup {...highlight} />}
                      onMouseOver={(popupContent) =>
                        setTip(highlight, () => popupContent)
                      }
                      onMouseOut={hideTip}
                      key={index}
                    >
                      {component}
                    </Popup>
                  );
                }}
                highlights={state || []}
              />
            </>
          );
        }}
      </Loader>
    </div>
  );
};

export default memo(PdfPreview);
export { PdfPreview };

// --- enterprise overlay note ---
// Upstream-file edits in this OSS-synced file (beyond the existing locatePage
// support): disableAutoFetch/rangeChunkSize Loader passthrough and scroll-based
// eviction of off-viewport page canvases, to bound renderer memory on large
// PDFs (tab-crash fix). The page-size report to the parent was also moved out
// of the render function into a post-commit effect (PageSizeReporter), because
// calling the parent setter mid-render caused a render/state-update loop that
// froze the tab. Re-apply on upstream re-sync if dropped.

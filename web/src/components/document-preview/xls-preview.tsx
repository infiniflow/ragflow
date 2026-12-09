import classNames from 'classnames';
import { useEffect, useRef, useState } from 'react';
import { utils } from 'xlsx';
import { PreviewError, PreviewLoading } from './preview-feedback';
import { usePreviewFile } from './use-preview-file';

interface XlsEditor {
  isDocumentLoadComplete: boolean;
  asc_getWorksheetsCount(): number;
  asc_showWorksheet(index: number): void;
  asc_findCell(reference: string): void;
}

const ViewerPath = '/xls-viewer/7c70631bdb50-xls-v6/editor.html';

export function XlsPreview({
  url,
  className,
  positions,
}: {
  url: string;
  className?: string;
  positions?: number[][];
}) {
  const { data, loading, error } = usePreviewFile(url);
  const frame = useRef<HTMLIFrameElement>(null);
  const [opened, setOpened] = useState(false);
  const [viewerError, setViewerError] = useState('');

  useEffect(() => {
    if (!data) return;
    const viewer = frame.current?.contentWindow;
    if (!viewer) return;
    let sent = false;
    const probe = window.setInterval(
      () => viewer.postMessage({ type: 'document:get-state' }, location.origin),
      300,
    );
    const timeout = window.setTimeout(() => {
      window.clearInterval(probe);
      setViewerError('Excel preview failed to load');
    }, 60000);
    function receive(event: MessageEvent) {
      if (event.origin !== location.origin || event.source !== viewer) return;
      switch (event.data?.type) {
        case 'document:ready':
        case 'document:state':
          if (sent) return;
          sent = true;
          window.clearInterval(probe);
          window.clearTimeout(timeout);
          viewer?.postMessage(
            {
              id: 'preview',
              type: 'document:open-buffer',
              payload: {
                fileName: 'document.xls',
                buffer: data,
                readonly: true,
              },
            },
            location.origin,
          );
          break;
        case 'document:opened':
          setOpened(true);
          break;
        case 'document:error':
          setViewerError(event.data.payload?.message || 'Excel preview failed');
          break;
      }
    }
    window.addEventListener('message', receive);
    return () => {
      window.clearInterval(probe);
      window.clearTimeout(timeout);
      window.removeEventListener('message', receive);
    };
  }, [data]);

  useEffect(() => {
    if (!opened || !positions?.length) return;
    const locate = () => {
      const inner =
        frame.current?.contentDocument?.querySelector<HTMLIFrameElement>(
          'iframe[name="frameEditor"]',
        );
      const api = (
        inner?.contentWindow as
          | (Window & { Asc?: { editor?: XlsEditor } })
          | null
      )?.Asc?.editor;
      if (!api?.isDocumentLoadComplete) return false;
      const ranges = positions.filter(
        (p) =>
          p.length >= 5 &&
          p.slice(0, 5).every((v) => Number.isInteger(v) && v > 0) &&
          p[0] <= api.asc_getWorksheetsCount() &&
          p[1] <= p[2] &&
          p[3] <= p[4] &&
          p[2] <= 65536 &&
          p[4] <= 256,
      );
      if (!ranges.length) return true;
      const sheet = ranges[0][0];
      api.asc_showWorksheet(sheet - 1);
      api.asc_findCell(
        ranges
          .filter((p) => p[0] === sheet)
          .map(([, r1, r2, c1, c2]) =>
            utils.encode_range({
              s: { r: r1 - 1, c: c1 - 1 },
              e: { r: r2 - 1, c: c2 - 1 },
            }),
          )
          .join(','),
      );
      return true;
    };
    if (locate()) return;
    const timer = window.setInterval(() => {
      if (locate()) window.clearInterval(timer);
    }, 200);
    return () => window.clearInterval(timer);
  }, [opened, positions]);

  if (error || viewerError)
    return <PreviewError>{error || viewerError}</PreviewError>;
  return (
    <div className={classNames('relative h-full w-full', className)}>
      {loading && <PreviewLoading />}
      {data && (
        <iframe
          ref={frame}
          title="Excel"
          className="h-full w-full border-0"
          src={
            ViewerPath +
            '?embed=1&readonly=1&embedOrigin=' +
            encodeURIComponent(location.origin)
          }
        />
      )}
    </div>
  );
}

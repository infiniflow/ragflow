import { SelectWithSearch } from '@/components/originui/select-with-search';
import { Panel } from '@xyflow/react';
import { GripHorizontal } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import {
  CANVAS_HEADER_HEIGHT,
  useDraggablePanel,
} from '../hooks/use-draggable-panel';
import {
  CanvasLayoutAlgorithm,
  useCanvasEdgeRoute,
} from '../utils/canvas-edge-route';

export function CanvasLayoutPanel({ onArrange }: { onArrange: () => void }) {
  const { t } = useTranslation();
  const settings = useCanvasEdgeRoute((state) => state.settings);
  const setSettings = useCanvasEdgeRoute((state) => state.setSettings);
  const { panelRef, panelStyle, handleProps } = useDraggablePanel();

  return (
    <Panel
      ref={panelRef}
      position="top-right"
      data-testid="canvas-layout-panel"
      // The page header (Save draft / Publish / Run ...) is overlaid on top of the
      // canvas, so the panel opens below it. The background is a solid theme
      // color so the canvas never shows through.
      style={{
        top: CANVAS_HEADER_HEIGHT - 12,
        backgroundColor: 'var(--bg-base)',
        ...panelStyle,
      }}
      className="nodrag nopan nowheel m-3 w-60 space-y-3 rounded-lg border border-border-button !bg-bg-base p-3 text-xs text-text-primary opacity-100 shadow-md backdrop-blur-none"
    >
      <div
        {...handleProps}
        data-testid="canvas-layout-panel-handle"
        className="-mx-3 -mt-3 flex cursor-grab touch-none select-none items-center justify-between rounded-t-lg border-b border-border-button px-3 py-2 text-text-secondary active:cursor-grabbing"
      >
        <span className="font-medium text-text-primary">
          {t('flow.layoutPanel')}
        </span>
        <GripHorizontal className="size-4" aria-hidden />
      </div>
      <label className="block space-y-1">
        <span className="text-text-secondary">{t('flow.layoutAlgorithm')}</span>
        <SelectWithSearch
          options={[
            { label: 'ELK', value: 'elk' },
            { label: 'Dagre', value: 'dagre' },
          ]}
          value={settings.algorithm}
          onChange={(value) => {
            if (value === 'elk' || value === 'dagre') {
              setSettings({ algorithm: value as CanvasLayoutAlgorithm });
              onArrange();
            }
          }}
          triggerClassName="h-8 rounded-md text-xs"
        />
      </label>

      <div className="space-y-3">
        <label className="block space-y-1">
          <span className="flex items-center justify-between text-text-secondary">
            {t('flow.layoutNodeSpacing')}
            <span className="text-text-primary">{settings.nodeSpacing}</span>
          </span>
          <input
            type="range"
            min={16}
            max={320}
            step={8}
            value={settings.nodeSpacing}
            className="w-full accent-accent-primary"
            onChange={(event) => {
              setSettings({ nodeSpacing: Number(event.target.value) });
              onArrange();
            }}
          />
        </label>
        <label className="block space-y-1">
          <span className="flex items-center justify-between text-text-secondary">
            {t('flow.layoutRankSpacing')}
            <span className="text-text-primary">{settings.rankSpacing}</span>
          </span>
          <input
            type="range"
            min={16}
            max={320}
            step={8}
            value={settings.rankSpacing}
            className="w-full accent-accent-primary"
            onChange={(event) => {
              setSettings({ rankSpacing: Number(event.target.value) });
              onArrange();
            }}
          />
        </label>
      </div>

      <button
        type="button"
        className="h-8 w-full rounded-md bg-accent-primary text-xs font-medium text-white hover:opacity-90"
        onClick={onArrange}
      >
        {t('flow.autoArrange')}
      </button>
    </Panel>
  );
}

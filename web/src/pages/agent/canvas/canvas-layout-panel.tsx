import { SelectWithSearch } from '@/components/originui/select-with-search';
import { Panel } from '@xyflow/react';
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  GripHorizontal,
} from 'lucide-react';
import { useTranslation } from 'react-i18next';
import {
  CANVAS_HEADER_HEIGHT,
  useDraggablePanel,
} from '../hooks/use-draggable-panel';
import {
  CanvasLayoutAlgorithm,
  CanvasLayoutDirection,
  useCanvasEdgeRoute,
} from '../utils/canvas-edge-route';

const directions: Array<{
  id: CanvasLayoutDirection;
  icon: typeof ArrowRight;
  label: string;
}> = [
  { id: 'LR', icon: ArrowRight, label: 'Left to right' },
  { id: 'RL', icon: ArrowLeft, label: 'Right to left' },
  { id: 'TB', icon: ArrowDown, label: 'Top to bottom' },
  { id: 'BT', icon: ArrowUp, label: 'Bottom to top' },
];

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

      <div className="space-y-1">
        <span className="text-text-secondary">{t('flow.layoutDirection')}</span>
        <div className="grid grid-cols-4 gap-1">
          {directions.map((item) => {
            const Icon = item.icon;
            const selected = settings.direction === item.id;
            return (
              <button
                key={item.id}
                type="button"
                aria-label={t(`flow.layoutDirection${item.id}`)}
                title={t(`flow.layoutDirection${item.id}`)}
                className={
                  selected
                    ? 'flex h-8 items-center justify-center rounded-md border border-accent-primary bg-bg-base-hover text-text-primary'
                    : 'flex h-8 items-center justify-center rounded-md border border-border-button text-text-secondary hover:bg-bg-base-hover hover:text-text-primary'
                }
                onClick={() => {
                  setSettings({ direction: item.id as CanvasLayoutDirection });
                  onArrange();
                }}
              >
                <Icon className="h-3.5 w-3.5" />
              </button>
            );
          })}
        </div>
      </div>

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

      <label className="block space-y-1">
        <span className="text-text-secondary">{t('flow.edgeRoute')}</span>
        <SelectWithSearch
          options={[
            { label: t('flow.edgeRouteBezier'), value: 'bezier' },
            { label: t('flow.edgeRouteOrthogonal'), value: 'orthogonal' },
          ]}
          value={settings.route}
          onChange={(value) => {
            if (value === 'bezier' || value === 'orthogonal') {
              setSettings({ route: value });
              onArrange();
            }
          }}
          triggerClassName="h-8 rounded-md text-xs"
        />
      </label>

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

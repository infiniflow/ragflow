import {
  CanvasBackgroundPresets,
  readCanvasBackgroundImage,
} from '@/components/canvas/canvas-background';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import { cn } from '@/lib/utils';
import { Paintbrush } from 'lucide-react';
import { ChangeEvent, useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { usePersistCanvasBackground } from '../hooks/use-canvas-background';
import useGraphStore from '../store';

export function CanvasBackgroundControl() {
  const { t } = useTranslation();
  const setting = useGraphStore((state) => state.canvasBackground);
  const update = usePersistCanvasBackground();
  const [imageError, setImageError] = useState(false);

  const chooseColor = useCallback(
    (color: string) => {
      setImageError(false);
      update({ mode: 'color', color });
    },
    [update],
  );

  const chooseImage = useCallback(
    async (event: ChangeEvent<HTMLInputElement>) => {
      const file = event.target.files?.[0];
      event.target.value = '';
      if (!file) return;
      setImageError(false);
      try {
        const image = await readCanvasBackgroundImage(file);
        update({ mode: 'image', image, color: setting.color });
      } catch {
        setImageError(true);
      }
    },
    [setting.color, update],
  );

  const chooseDefault = useCallback(() => {
    setImageError(false);
    update({ mode: 'default' });
  }, [update]);

  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          className="flex size-4 cursor-pointer items-center justify-center bg-transparent p-0 text-text-primary"
          aria-label={t('flow.canvasBackground')}
        >
          <Paintbrush className="size-4 !fill-none" />
        </button>
      </PopoverTrigger>
      <PopoverContent side="top" align="end" className="w-64 space-y-3 p-3">
        <p className="text-sm font-medium">{t('flow.canvasBackground')}</p>
        <div className="space-y-2">
          <p className="text-xs text-text-secondary">
            {t('flow.canvasBackgroundColor')}
          </p>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              className={cn(
                'h-6 cursor-pointer rounded-sm border border-border-button px-2 text-xs',
                setting.mode === 'default' && 'border-accent-primary',
              )}
              onClick={chooseDefault}
            >
              {t('flow.canvasBackgroundDefault')}
            </button>
            {CanvasBackgroundPresets.map((color) => (
              <button
                key={color}
                type="button"
                aria-label={color}
                className={cn(
                  'size-6 cursor-pointer rounded-sm border border-border-button',
                  setting.mode === 'color' &&
                    setting.color === color &&
                    'ring-2 ring-accent-primary',
                )}
                style={{ backgroundColor: color }}
                onClick={() => chooseColor(color)}
              />
            ))}
            <input
              type="color"
              aria-label={t('flow.canvasBackgroundColor')}
              className="size-6 cursor-pointer border-0 bg-transparent p-0"
              value={
                setting.mode === 'color' && setting.color
                  ? setting.color
                  : '#f4f4f5'
              }
              onChange={(event) => chooseColor(event.target.value)}
            />
          </div>
        </div>
        <div className="space-y-2">
          <p className="text-xs text-text-secondary">
            {t('flow.canvasBackgroundImage')}
          </p>
          <input
            type="file"
            accept="image/*"
            aria-label={t('flow.canvasBackgroundImage')}
            className="block w-full text-xs text-text-primary file:mr-2 file:cursor-pointer file:rounded-sm file:border-0 file:bg-bg-card file:px-2 file:py-1"
            onChange={chooseImage}
          />
          {imageError ? (
            <p className="text-xs text-state-error">
              {t('flow.canvasBackgroundImageError')}
            </p>
          ) : null}
          {setting.mode !== 'default' ? (
            <button
              type="button"
              className="cursor-pointer text-xs text-text-secondary underline"
              onClick={chooseDefault}
            >
              {t('flow.canvasBackgroundClear')}
            </button>
          ) : null}
        </div>
      </PopoverContent>
    </Popover>
  );
}

import {
  CanvasBackgroundPresets,
  readCanvasBackgroundImage,
} from '@/components/canvas/canvas-background';
import { Button } from '@/components/ui/button';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import { CanvasBackgroundMode } from '@/interfaces/database/agent';
import { cn } from '@/lib/utils';
import { Paintbrush } from 'lucide-react';
import {
  ChangeEvent,
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import { usePersistCanvasBackground } from '../hooks/use-canvas-background';
import useGraphStore from '../store';

function PresetSwatch({
  color,
  selected,
  onSelect,
}: {
  color: string;
  selected: boolean;
  onSelect: (color: string) => void;
}) {
  const handleClick = useCallback(() => {
    onSelect(color);
  }, [color, onSelect]);

  return (
    <Button
      type="button"
      variant="static"
      size="auto"
      aria-label={color}
      className={cn(
        'size-6 cursor-pointer rounded-sm border border-border-button p-0',
        selected && 'ring-2 ring-accent-primary',
      )}
      style={{ backgroundColor: color }}
      onClick={handleClick}
    />
  );
}

export function CanvasBackgroundControl() {
  const { t } = useTranslation();
  const { id } = useParams();
  const setting = useGraphStore((state) => state.canvasBackground);
  const update = usePersistCanvasBackground();
  const [imageError, setImageError] = useState<'size' | 'invalid' | null>(null);
  const selectionRef = useRef(0);

  useLayoutEffect(() => {
    return () => {
      selectionRef.current += 1;
    };
  }, [id]);

  const chooseColor = useCallback(
    (color: string) => {
      selectionRef.current += 1;
      setImageError(null);
      update({ mode: CanvasBackgroundMode.Color, color });
    },
    [update],
  );

  const handleColorInput = useCallback(
    (event: ChangeEvent<HTMLInputElement>) => {
      chooseColor(event.target.value);
    },
    [chooseColor],
  );

  const chooseImage = useCallback(
    async (event: ChangeEvent<HTMLInputElement>) => {
      const file = event.target.files?.[0];
      event.target.value = '';
      if (!file) return;
      const token = ++selectionRef.current;
      const epoch = useGraphStore.getState().canvasLoadEpoch;
      setImageError(null);
      try {
        const image = await readCanvasBackgroundImage(file);
        if (selectionRef.current !== token) return;
        if (useGraphStore.getState().canvasLoadEpoch !== epoch) return;
        update({
          mode: CanvasBackgroundMode.Image,
          image,
          color: useGraphStore.getState().canvasBackground.color,
        });
      } catch (error) {
        if (selectionRef.current !== token) return;
        if (useGraphStore.getState().canvasLoadEpoch !== epoch) return;
        setImageError(
          error instanceof Error && error.message === 'too-large'
            ? 'size'
            : 'invalid',
        );
      }
    },
    [update],
  );

  const chooseDefault = useCallback(() => {
    selectionRef.current += 1;
    setImageError(null);
    update({ mode: CanvasBackgroundMode.Default });
  }, [update]);

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="static"
          size="auto"
          className="flex size-4 cursor-pointer items-center justify-center bg-transparent p-0 text-text-primary"
          aria-label={t('flow.canvasBackground')}
        >
          <Paintbrush className="size-4 !fill-none" />
        </Button>
      </PopoverTrigger>
      <PopoverContent side="top" align="end" className="w-64 space-y-3 p-3">
        <p className="text-sm font-medium">{t('flow.canvasBackground')}</p>
        <div className="space-y-2">
          <p className="text-xs text-text-secondary">
            {t('flow.canvasBackgroundColor')}
          </p>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              variant="static"
              size="auto"
              className={cn(
                'h-6 cursor-pointer rounded-sm border border-border-button px-2 text-xs',
                setting.mode === CanvasBackgroundMode.Default &&
                  'border-accent-primary',
              )}
              onClick={chooseDefault}
            >
              {t('flow.canvasBackgroundDefault')}
            </Button>
            {CanvasBackgroundPresets.map((color) => (
              <PresetSwatch
                key={color}
                color={color}
                selected={
                  setting.mode === CanvasBackgroundMode.Color &&
                  setting.color === color
                }
                onSelect={chooseColor}
              />
            ))}
            <input
              type="color"
              aria-label={t('flow.canvasBackgroundColor')}
              className="size-6 cursor-pointer border-0 bg-transparent p-0"
              value={
                setting.mode === CanvasBackgroundMode.Color && setting.color
                  ? setting.color
                  : '#f4f4f5'
              }
              onChange={handleColorInput}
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
              {imageError === 'size'
                ? t('flow.canvasBackgroundImageError')
                : t('flow.canvasBackgroundImageInvalid')}
            </p>
          ) : null}
          {setting.mode !== CanvasBackgroundMode.Default ? (
            <Button
              type="button"
              variant="static"
              size="auto"
              className="h-auto cursor-pointer p-0 text-xs text-text-secondary underline"
              onClick={chooseDefault}
            >
              {t('flow.canvasBackgroundClear')}
            </Button>
          ) : null}
        </div>
      </PopoverContent>
    </Popover>
  );
}

import { Button } from '@/components/ui/button';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible';
import { cn } from '@/lib/utils';
import { ChevronDown, ChevronRight } from 'lucide-react';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';

import {
  ViewMode,
  ViewModeLabelKeyMap,
  ViewModePresenceKindMap,
  VisibleViewModes,
} from './constants';

type ViewModeNavProps = {
  viewMode: ViewMode;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onViewModeChange: (mode: ViewMode) => void;
  /** Per-kind presence map; a view gets the dot when its kind has data. */
  presence?: Record<string, boolean>;
};

type ViewModeItemProps = {
  mode: ViewMode;
  selected: boolean;
  hasData: boolean;
  onSelect: (mode: ViewMode) => void;
};

function ViewModeItem({
  mode,
  selected,
  hasData,
  onSelect,
}: ViewModeItemProps) {
  const { t } = useTranslation();
  const handleClick = useCallback(() => {
    onSelect(mode);
  }, [mode, onSelect]);

  return (
    <li>
      <Button
        variant="ghost"
        size="auto"
        className={cn(
          'w-full justify-start rounded-xl px-3 py-2 font-normal',
          selected
            ? 'bg-bg-card text-text-primary hover:bg-bg-card'
            : 'text-text-secondary hover:bg-bg-base hover:text-text-primary',
        )}
        aria-pressed={selected}
        onClick={handleClick}
      >
        <span className="truncate">{t(ViewModeLabelKeyMap[mode])}</span>
        {hasData && (
          <span
            aria-hidden="true"
            data-testid={`view-mode-presence-${mode}`}
            className="ml-auto size-1 shrink-0 rounded-full bg-accent-primary"
          />
        )}
      </Button>
    </li>
  );
}

export function ViewModeNav({
  viewMode,
  open,
  onOpenChange,
  onViewModeChange,
  presence = {},
}: ViewModeNavProps) {
  const { t } = useTranslation();

  return (
    <Collapsible
      open={open}
      onOpenChange={onOpenChange}
      className="shrink-0 p-5 pb-3"
    >
      <CollapsibleTrigger asChild>
        <Button
          variant="ghost"
          size="auto"
          className="w-full justify-between rounded-xl px-3 py-2 font-medium text-text-primary hover:bg-bg-base"
        >
          <span className="truncate">
            {t('knowledgeCompilation.artifacts')}
          </span>
          {open ? <ChevronDown /> : <ChevronRight />}
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <ul className="mt-1 space-y-1">
          {VisibleViewModes.map((mode) => (
            <ViewModeItem
              key={mode}
              mode={mode}
              selected={viewMode === mode}
              hasData={Boolean(presence[ViewModePresenceKindMap[mode] ?? ''])}
              onSelect={onViewModeChange}
            />
          ))}
        </ul>
      </CollapsibleContent>
    </Collapsible>
  );
}

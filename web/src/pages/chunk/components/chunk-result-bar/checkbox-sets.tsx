import { Button } from '@/components/ui/button';
import { SelectAllCheckbox } from '@/components/ui/selection-checkbox';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';
import {
  LucideToggleLeft,
  LucideToggleRight,
  LucideTrash2,
} from 'lucide-react';
import { useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';

type ICheckboxSetProps = {
  className?: string;
  selectAllChunk: (e: any) => void;
  removeChunk: (e?: any) => void;
  switchChunk: (available: number) => void;
  checked: boolean;
  selectedChunkIds: string[];
  canEditDocument: boolean;
};

export default function CheckboxSets(props: ICheckboxSetProps) {
  const {
    className,
    selectAllChunk,
    removeChunk,
    switchChunk,
    checked,
    selectedChunkIds,
    canEditDocument,
  } = props;
  const { t } = useTranslation();
  const isSelected = useMemo(() => {
    return selectedChunkIds?.length > 0;
  }, [selectedChunkIds]);
  const handleSelectAllCheck = useCallback(() => {
    selectAllChunk(!isSelected);
  }, [isSelected, selectAllChunk]);

  const handleDeleteClick = useCallback(() => {
    removeChunk();
  }, [removeChunk]);

  const handleEnabledClick = useCallback(() => {
    switchChunk(1);
  }, [switchChunk]);

  const handleDisabledClick = useCallback(() => {
    switchChunk(0);
  }, [switchChunk]);

  if (!canEditDocument) {
    return null;
  }
  return (
    <div className={cn('flex gap-4 text-sm text-text-secondary', className)}>
      <Label className="group flex items-center gap-2">
        <SelectAllCheckbox
          visible={isSelected}
          onCheckedChange={handleSelectAllCheck}
          checked={checked ? true : isSelected ? 'indeterminate' : false}
        />
        <span>{t('chunk.selectAll')}</span>
      </Label>

      {isSelected && (
        <>
          {canEditDocument && (
            <Button variant="outline" onClick={handleEnabledClick}>
              <LucideToggleRight size={16} />
              {t('chunk.enable')}
            </Button>
          )}

          {canEditDocument && (
            <Button variant="outline" onClick={handleDisabledClick}>
              <LucideToggleLeft size={16} />
              <span className="block ml-1">{t('chunk.disable')}</span>
            </Button>
          )}

          <Button variant="danger" onClick={handleDeleteClick}>
            <LucideTrash2 className="size-[1em]" />
            {t('chunk.delete')}
          </Button>
        </>
      )}
    </div>
  );
}

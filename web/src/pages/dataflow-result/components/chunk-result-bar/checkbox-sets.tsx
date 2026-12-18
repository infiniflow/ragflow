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

import { Button } from '@/components/ui/button';
import { SelectAllCheckbox } from '@/components/ui/selection-checkbox';
import { Label } from '@/components/ui/label';
import { Trash2 } from 'lucide-react';
import { useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';

type ICheckboxSetProps = {
  selectAllChunk: (e: any) => void;
  removeChunk: (e?: any) => void;
  checked: boolean;
  selectedChunkIds: string[];
};
export default function CheckboxSets(props: ICheckboxSetProps) {
  const { selectAllChunk, removeChunk, checked, selectedChunkIds } = props;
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

  return (
    <div className="flex gap-[40px] py-4 px-2">
      <div className="group flex items-center gap-3 cursor-pointer text-muted-foreground hover:text-text-primary">
        <SelectAllCheckbox
          id="all_chunks_checkbox"
          visible={isSelected}
          onCheckedChange={handleSelectAllCheck}
          checked={checked ? true : isSelected ? 'indeterminate' : false}
          className=" data-[state=checked]:bg-text-primary data-[state=checked]:border-text-primary data-[state=checked]:text-bg-base  border-muted-foreground text-muted-foreground hover:text-bg-base hover:border-text-primary "
        />
        <Label htmlFor="all_chunks_checkbox">{t('chunk.selectAll')}</Label>
      </div>
      {isSelected && (
        <>
          <Button
            variant="delete"
            size="auto"
            className="gap-1 p-0"
            onClick={handleDeleteClick}
          >
            <Trash2 size={16} />
            <span>{t('chunk.delete')}</span>
          </Button>
        </>
      )}
    </div>
  );
}

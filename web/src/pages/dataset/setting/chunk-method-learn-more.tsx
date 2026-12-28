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
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from '@/components/ui/sheet';
import { FolderBookmark } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import CategoryPanel from './category-panel';

const ChunkMethodLearnMore = ({ parserId }: { parserId: string }) => {
  const { t } = useTranslation();

  return (
    <Sheet modal={false}>
      <SheetTrigger asChild>
        <Button type="button" variant="outline">
          <FolderBookmark />
          {t('knowledgeDetails.learnMore')}
        </Button>
      </SheetTrigger>
      <SheetContent
        side="right"
        className="flex flex-col"
        aria-describedby={undefined}
      >
        <SheetHeader>
          <SheetTitle>{t('knowledgeDetails.builtInParserDetails')}</SheetTitle>
        </SheetHeader>
        <div className="flex-1 min-h-0 overflow-y-auto">
          <CategoryPanel chunkMethod={parserId} />
        </div>
      </SheetContent>
    </Sheet>
  );
};

export default ChunkMethodLearnMore;

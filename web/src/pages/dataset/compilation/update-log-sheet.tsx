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

import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet';
import { ITraceInfo } from '@/hooks/use-dataset-generate';

import { ProgressLogPanel } from './progress-log-panel';

type UpdateLogSheetProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  data?: ITraceInfo;
  title: string;
};

function preventOutsideDismiss(e: Event) {
  e.preventDefault();
}

export function UpdateLogSheet({
  open,
  onOpenChange,
  data,
  title,
}: UpdateLogSheetProps) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange} modal={false}>
      <SheetContent
        className="flex flex-col"
        onInteractOutside={preventOutsideDismiss}
      >
        <SheetHeader>
          <SheetTitle>{title}</SheetTitle>
        </SheetHeader>
        <div className="flex-1 min-h-0 flex flex-col pt-4">
          <ProgressLogPanel
            progressMsg={data?.progress_msg}
            className="flex-1"
          />
        </div>
      </SheetContent>
    </Sheet>
  );
}

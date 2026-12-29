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

import { HomeCard } from '@/components/home-card';
import { Button } from '@/components/ui/button';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { IBuiltinPipelineListItem } from '@/interfaces/database/agent';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { CopyPlus } from 'lucide-react';
import { useCallback, type MouseEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useCopyBuiltinPipeline } from '@/components/agent-creation/hooks/use-copy-builtin-pipeline';

// BuiltinPipelineCard renders a read-only built-in ingestion pipeline in the
// agents list. Built-in pipelines are static, non-user resources: clicking the
// card opens them on the read-only canvas (view only, no editing or autosave),
// and the Copy action turns them into a user-owned editable dataflow canvas.
export function BuiltinPipelineCard({
  data,
}: {
  data: IBuiltinPipelineListItem;
}) {
  const { t } = useTranslation();
  const { copy, copying } = useCopyBuiltinPipeline();
  const { navigateToBuiltinPipeline } = useNavigatePage();
  const { setCollapsed: setPrimarySidebarCollapsed } = useSidebarCollapse();

  const handleCardClick = useCallback(() => {
    setPrimarySidebarCollapsed(true);
    navigateToBuiltinPipeline(data.id)();
  }, [data.id, navigateToBuiltinPipeline, setPrimarySidebarCollapsed]);

  const handleCopyClick = (e: MouseEvent) => {
    e.stopPropagation();
    copy({ id: data.id, title: data.title ?? '' });
  };

  return (
    <HomeCard
      testId="builtin-pipeline-card"
      data={{
        name: data.title ?? '',
        description: data.description || '',
      }}
      // Read-only: clicking opens the built-in pipeline on the view-only
      // canvas; the template itself can never be edited.
      onClick={handleCardClick}
      // No rename / delete / edit-tags menu for built-in items; the top-right
      // slot carries the icon-only Copy action instead.
      moreDropdown={
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              data-testid="copy-builtin-pipeline"
              variant="static"
              size="icon-sm"
              disabled={copying}
              aria-label={t('common.copy')}
              onClick={handleCopyClick}
            >
              <CopyPlus className="size-4" />
            </Button>
          </TooltipTrigger>
          <TooltipContent>{t('common.copy')}</TooltipContent>
        </Tooltip>
      }
    />
  );
}

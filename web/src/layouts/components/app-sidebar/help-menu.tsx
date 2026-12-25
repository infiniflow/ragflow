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

import { IconFontFill } from '@/components/icon-font';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { RAGFlowTooltip } from '@/components/ui/tooltip';
import { Domain } from '@/constants/common';
import { useShowDocsEntry } from '@/ee/hooks/use-show-docs-entry';
import { useGitHubStars } from '@/hooks/use-github-request';
import { useFetchSystemVersion } from '@/hooks/use-user-setting-request';
import {
  LucideArrowUpRight,
  LucideBookOpen,
  LucideCircleHelp,
  LucideInfo,
  LucideStar,
} from 'lucide-react';
import { useCallback, useEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { DiscordUrl, GitHubUrl, HelpUrl } from './constants';

const StarCountFormatter = new Intl.NumberFormat('en-US');

function GitHubMenuItem() {
  const { t } = useTranslation();
  const { data: stars } = useGitHubStars();

  const openGitHub = useCallback(() => {
    window.open(GitHubUrl, '_blank', 'noreferrer,noopener');
  }, []);

  return (
    <DropdownMenuItem className="px-3 py-2.5" onClick={openGitHub}>
      <span className="flex items-center gap-2">
        <IconFontFill name="GitHub" />
        {t('header.github')}
      </span>
      {typeof stars === 'number' && (
        <span className="flex items-center gap-1 text-accent-primary">
          <LucideStar />
          {StarCountFormatter.format(stars)}
        </span>
      )}
    </DropdownMenuItem>
  );
}

export function HelpMenu() {
  const { t } = useTranslation();
  const { version, fetchSystemVersion } = useFetchSystemVersion();
  const showDocs = useShowDocsEntry();

  useEffect(() => {
    if (location.host !== Domain) {
      fetchSystemVersion();
    }
  }, [fetchSystemVersion]);

  const openDocs = useCallback(() => {
    window.open(HelpUrl, '_blank', 'noreferrer,noopener');
  }, []);

  const openDiscord = useCallback(() => {
    window.open(DiscordUrl, '_blank', 'noreferrer,noopener');
  }, []);

  return (
    <DropdownMenu>
      <RAGFlowTooltip asChild tooltip={t('header.help')}>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={t('header.help')}
            className="shrink-0"
          >
            <LucideCircleHelp className="size-4" />
          </Button>
        </DropdownMenuTrigger>
      </RAGFlowTooltip>
      <DropdownMenuContent
        side="right"
        align="end"
        sideOffset={12}
        className="w-60 p-2"
      >
        {showDocs && (
          <>
            <DropdownMenuItem className="group px-3 py-2.5" onClick={openDocs}>
              <span className="flex items-center gap-2">
                <LucideBookOpen />
                {t('sidebar.docs')}
              </span>
              <LucideArrowUpRight className="opacity-0 transition-opacity group-hover:opacity-100 group-data-[highlighted]:opacity-100" />
            </DropdownMenuItem>

            <DropdownMenuSeparator />
          </>
        )}
        <DropdownMenuItem
          justifyBetween={false}
          className="px-3 py-2.5"
          onClick={openDiscord}
        >
          <IconFontFill name="a-DiscordIconSVGVectorIcon" />
          {t('header.discord')}
        </DropdownMenuItem>
        <GitHubMenuItem />

        {version && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuLabel className="flex items-center justify-between gap-2 px-3 py-2.5 text-sm font-normal text-text-secondary">
              <span className="flex shrink-0 items-center gap-2">
                <LucideInfo className="size-4" />
              </span>
              <span className="min-w-0 truncate" title={version}>
                {version}
              </span>
            </DropdownMenuLabel>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

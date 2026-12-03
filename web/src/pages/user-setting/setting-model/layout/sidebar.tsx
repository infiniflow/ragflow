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

import { LlmIcon } from '@/components/svg-icon';
import { SearchInput } from '@/components/ui/input';
import {
  useFetchAddedProviders,
  useFetchAvailableProviders,
} from '@/hooks/use-llm-request';
import {
  useShowModelGroupsEntry,
  useShowModelTypeFilter,
} from '@/ee/hooks/use-show-model-groups-entry';
import {
  MODEL_TYPE_ALL,
  ModelTypeFilter,
} from '@/ee/pages/user-setting/setting-model/model-type-filter';
import { useVisibleRoleIntegrationItems } from '@/ee/hooks/use-visible-role-integration-items';
import { cn } from '@/lib/utils';
import { ChevronRight } from 'lucide-react';
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

/**
 * Sidebar selection type for the right pane.
 * - 'default': show the system default models view.
 * - 'model-groups': enterprise only; show the model groups view.
 * - any string: a provider (LLM factory) name; show its instance list.
 */
export type SidebarSelection = 'default' | 'model-groups' | string;

interface SidebarProps {
  selection: SidebarSelection;
  onSelect: (v: SidebarSelection) => void;
}

/**
 * Left column of the v2 settings page.
 *
 * Layout (top -> bottom):
 *  1. "Default models" entry — highlighted when `selection === 'default'`,
 *     with a chevron on the right.
 *  2. "Available models" section header.
 *  3. Search input — case-insensitive filter over provider names.
 *  4. Scrollable list of available providers — clicking a row highlights
 *     it and triggers `onSelect(providerName)`. Providers that already
 *     have at least one configured instance show a green dot on the
 *     right.
 */
export function Sidebar({ selection, onSelect }: SidebarProps) {
  const { t } = useTranslation();
  const showModelGroups = useShowModelGroupsEntry();
  const showModelTypeFilter = useShowModelTypeFilter();
  const [modelType, setModelType] = useState<string>('chat');
  const { data: availableProviders } = useFetchAvailableProviders();
  const providers = useVisibleRoleIntegrationItems(
    'model_provider',
    availableProviders,
    (provider) => [provider.name],
  );
  const { data: addedProviders } = useFetchAddedProviders();
  const [search, setSearch] = useState('');

  // Any provider present in `addedProviders` is treated as "added" and
  // sorted first in the list. We deliberately do NOT fetch each added
  // provider's instance list on mount — instance details are fetched
  // lazily by the right pane only when the user clicks a provider.
  const addedSet = useMemo(() => {
    return new Set(
      addedProviders.filter((p) => p.has_instance).map((p) => p.name),
    );
  }, [addedProviders]);

  const filteredProviders = useMemo(() => {
    const q = search.trim().toLowerCase();
    let list = q
      ? providers.filter((p) => p.name.toLowerCase().includes(q))
      : providers;
    if (showModelTypeFilter && modelType !== MODEL_TYPE_ALL) {
      list = list.filter((p) => p.model_types?.includes(modelType));
    }
    // Stable partition: added providers first, then unadded.
    const added = list.filter((p) => addedSet.has(p.name));
    const others = list.filter((p) => !addedSet.has(p.name));
    return [...added, ...others];
  }, [providers, search, addedSet, showModelTypeFilter, modelType]);

  return (
    <div className="flex flex-col gap-3 py-4 text-text-primary">
      <button
        type="button"
        className={cn(
          'flex items-center justify-between px-3 py-2 rounded-md text-sm transition-colors border border-border-button',
          selection === 'default'
            ? 'bg-bg-input text-text-primary'
            : 'text-text-secondary hover:bg-bg-input hover:text-text-primary',
        )}
        onClick={() => onSelect('default')}
        data-testid="sidebar-default-models"
      >
        <span className="font-medium">{t('setting.systemModelSettings')}</span>
        <ChevronRight className="size-4" />
      </button>

      {showModelGroups && (
        <button
          type="button"
          className={cn(
            'flex items-center justify-between px-3 py-2 rounded-md text-sm transition-colors border border-border-button',
            selection === 'model-groups'
              ? 'bg-bg-input text-text-primary'
              : 'text-text-secondary hover:bg-bg-input hover:text-text-primary',
          )}
          onClick={() => onSelect('model-groups')}
          data-testid="sidebar-model-groups"
        >
          <span className="font-medium">
            {t('setting.modelGroupPage.title')}
          </span>
          <ChevronRight className="size-4" />
        </button>
      )}

      <div className="flex items-center justify-between gap-2 px-1 mt-5">
        <span className="truncate whitespace-nowrap text-base font-medium text-text-primary">
          {t('setting.availableModels')}
        </span>
        {showModelTypeFilter && (
          <ModelTypeFilter
            providers={providers}
            value={modelType}
            onChange={setModelType}
          />
        )}
      </div>

      <SearchInput
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        placeholder={t('setting.search')}
        data-testid="sidebar-provider-search"
        className="w-full border-none"
      />

      <div className="flex flex-col gap-1 overflow-auto scrollbar-auto">
        {filteredProviders.map((provider) => {
          const isActive = selection === provider.name;
          const isAdded = addedSet.has(provider.name);
          return (
            <button
              key={provider.name}
              type="button"
              onClick={() => onSelect(provider.name)}
              data-testid={`sidebar-provider-${provider.name}`}
              className={cn(
                'flex items-center gap-3 px-3 py-2 rounded-md text-left transition-colors',
                isActive
                  ? 'bg-bg-input text-text-primary'
                  : 'text-text-secondary hover:bg-bg-input hover:text-text-primary',
              )}
            >
              <LlmIcon
                name={provider.name}
                width={24}
                height={24}
                imgClass="size-6 text-text-primary"
              />
              <span className="truncate text-sm flex-1">{provider.name}</span>
              {isAdded && (
                <span
                  aria-label="configured"
                  className="size-2 rounded-full bg-state-success shrink-0"
                  data-testid={`sidebar-provider-dot-${provider.name}`}
                />
              )}
            </button>
          );
        })}
        {filteredProviders.length === 0 && (
          <div className="text-xs text-text-secondary px-3 py-2">
            {t('setting.empty')}
          </div>
        )}
      </div>
    </div>
  );
}

export default Sidebar;

/*
 * ENTERPRISE OVERLAY (kept upstream-merge friendly):
 * - `SidebarSelection` gained the 'model-groups' value.
 * - A "Model Group" entry (gated by `useShowModelGroupsEntry`, a stub that
 *   returns false in open source) is rendered between "Default models" and
 *   "Available models" per the model-group design.
 * - A single-select model-type filter dropdown (gated by
 *   `useShowModelTypeFilter`, stub returns false) filters the provider list
 *   by `model_types`; the filter state and rendering are both inert in open
 *   source, so the upstream list behavior is unchanged.
 */

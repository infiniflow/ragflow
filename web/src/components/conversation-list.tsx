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

import { cn } from '@/lib/utils';
import { ReactNode, useCallback } from 'react';
import { MoreButton } from './more-button';
import { TruncatedText } from './truncated-text';

// Clears the right edge of the row (text button padding + gap + action
// button + row padding) so the tooltip doesn't cover the action button.
const ActionSlotClearance = 40;

const RowHighlightClass =
  'hover:bg-bg-base hover:border-border-button hover:shadow-[0_2px_2px_0_rgba(0,0,0,0.15)] dark:hover:border-transparent data-[selected=true]:bg-bg-base data-[selected=true]:border-border-button data-[selected=true]:shadow-[0_2px_2px_0_rgba(0,0,0,0.15)] data-[selected=true]:dark:border-transparent has-[>button:focus-visible]:bg-bg-base';

interface ConversationListItemData {
  id: string;
  name: string;
  is_new?: boolean;
}

interface ConversationListRowProps<Item extends ConversationListItemData> {
  item: Item;
  selected: boolean;
  description?: string;
  onSelect: (id: string, isNew: boolean) => void;
  renderActions?: (item: Item, trigger: ReactNode) => ReactNode;
  getDisplayName?: (item: Item) => string;
  testIdPrefix: string;
}

function ConversationListRow<Item extends ConversationListItemData>({
  item,
  selected,
  description,
  onSelect,
  renderActions,
  getDisplayName,
  testIdPrefix,
}: ConversationListRowProps<Item>) {
  const handleClick = useCallback(() => {
    onSelect(item.id, item.is_new ?? false);
  }, [item.id, item.is_new, onSelect]);

  const trigger = (
    <MoreButton
      data-testid={`${testIdPrefix}-actions`}
      data-session-id={item.id}
      className={cn(selected && 'opacity-100')}
    />
  );

  const displayName = getDisplayName?.(item) ?? item.name;
  const actions = renderActions?.(item, trigger);

  return (
    <li
      className={cn(
        'group flex min-w-0 items-start gap-1 rounded-2xl border-0.5 border-transparent px-2.5 py-2 transition-colors',
        RowHighlightClass,
      )}
      data-selected={selected}
    >
      <button
        type="button"
        className="min-w-0 flex-1 text-left focus-visible:outline-none"
        onClick={handleClick}
        aria-current={selected ? 'page' : undefined}
        aria-label={displayName}
        data-testid={`${testIdPrefix}-item`}
        data-session-id={item.id}
      >
        <TruncatedText
          as="span"
          className="block truncate text-sm leading-[18px] text-text-primary group-hover:font-medium group-data-[selected=true]:font-medium"
          tooltip={displayName}
          tooltipSide="right"
          tooltipSideOffset={actions ? ActionSlotClearance : undefined}
        >
          {displayName}
        </TruncatedText>
        {description && (
          <span className="mt-1 block truncate text-xs leading-4 text-text-secondary">
            {description}
          </span>
        )}
      </button>
      {actions && (
        <div className="flex shrink-0 items-center pt-0.5">{actions}</div>
      )}
    </li>
  );
}

interface ConversationListProps<Item extends ConversationListItemData> {
  items: Item[];
  label: string;
  selectedId?: string;
  onSelect: (id: string, isNew: boolean) => void;
  renderActions?: (item: Item, trigger: ReactNode) => ReactNode;
  getDisplayName?: (item: Item) => string;
  getDescription?: (item: Item) => string | undefined;
  testIdPrefix?: string;
}

export function ConversationList<Item extends ConversationListItemData>({
  items,
  label,
  selectedId,
  onSelect,
  renderActions,
  getDisplayName,
  getDescription,
  testIdPrefix = 'conversation-list',
}: ConversationListProps<Item>) {
  return (
    <nav aria-label={label}>
      <ul className="space-y-1">
        {items.map((item) => (
          <ConversationListRow
            key={item.id}
            item={item}
            selected={selectedId === item.id}
            description={getDescription?.(item)}
            onSelect={onSelect}
            renderActions={renderActions}
            getDisplayName={getDisplayName}
            testIdPrefix={testIdPrefix}
          />
        ))}
      </ul>
    </nav>
  );
}

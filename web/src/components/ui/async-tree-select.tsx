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
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import { cn } from '@/lib/utils';
import { isEmpty } from 'lodash';
import { ChevronDown, ChevronRight, Loader2, X } from 'lucide-react';
import {
  ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from './button';
import { SearchInput } from './input';
import { Separator } from './separator';

type TreeId = number | string;

export type TreeNodeType = {
  id: TreeId;
  title: ReactNode;
  parentId: TreeId;
  isLeaf?: boolean;
};

type AsyncTreeSelectProps = {
  treeData: TreeNodeType[];
  value?: TreeId;
  // Cleared is reported as '' (same convention as SelectWithSearch), never
  // undefined — RHF falls back to defaultValues when a field gets undefined.
  onChange?(value: TreeId): void;
  loadData?(node: TreeNodeType): Promise<any>;
  canSelect?(node: TreeNodeType): boolean;
  defaultExpandRoot?: boolean;
  // When false, hides the clear button and disables re-click deselection.
  allowClear?: boolean;
};

function getNodeText(node: ReactNode): string {
  if (typeof node === 'string') return node;
  if (typeof node === 'number') return String(node);
  if (Array.isArray(node)) return node.map(getNodeText).join('');
  return '';
}

export function AsyncTreeSelect({
  treeData,
  value,
  loadData,
  onChange,
  canSelect,
  defaultExpandRoot = false,
  allowClear = true,
}: AsyncTreeSelectProps) {
  const [open, setOpen] = useState(false);
  const [searchText, setSearchText] = useState('');
  const { t } = useTranslation();

  const [expandedKeys, setExpandedKeys] = useState<TreeId[]>([]);
  const rootExpansionInitialized = useRef(false);
  const [loadingId, setLoadingId] = useState<TreeId>('');

  const selectedTitle = useMemo(() => {
    return treeData.find((x) => x.id === value)?.title;
  }, [treeData, value]);

  const hasSelection = value !== undefined && value !== '';

  const visibleNodeIds = useMemo(() => {
    const trimmed = searchText.trim().toLowerCase();
    if (!trimmed) {
      return new Set(treeData.map((n) => n.id));
    }

    const matchedIds = new Set<TreeId>();
    treeData.forEach((node) => {
      if (getNodeText(node.title).toLowerCase().includes(trimmed)) {
        matchedIds.add(node.id);
      }
    });

    const visibleIds = new Set<TreeId>(matchedIds);

    const addAncestors = (nodeId: TreeId) => {
      const node = treeData.find((n) => n.id === nodeId);
      if (node && node.parentId) {
        visibleIds.add(node.parentId);
        addAncestors(node.parentId);
      }
    };
    matchedIds.forEach((id) => addAncestors(id));

    const queue = Array.from(matchedIds);
    let i = 0;
    while (i < queue.length) {
      const currentId = queue[i++];
      treeData.forEach((node) => {
        if (node.parentId === currentId) {
          visibleIds.add(node.id);
          queue.push(node.id);
        }
      });
    }

    return visibleIds;
  }, [treeData, searchText]);

  const isExpanded = useCallback(
    (id: TreeId | undefined) => {
      if (id === undefined) {
        return true;
      }
      if (searchText.trim()) {
        const hasVisibleChild = treeData.some(
          (n) => n.parentId === id && visibleNodeIds.has(n.id),
        );
        if (hasVisibleChild) return true;
      }
      return expandedKeys.indexOf(id) !== -1;
    },
    [expandedKeys, searchText, treeData, visibleNodeIds],
  );

  const toggleNode = useCallback(
    async (node: TreeNodeType) => {
      const { id } = node;
      if (isExpanded(id)) {
        setExpandedKeys((keys) => {
          return keys.filter((x) => x !== id);
        });
      } else {
        const hasChild = treeData.some((x) => x.parentId === id);
        setExpandedKeys((keys) => {
          return [...keys, id];
        });

        if (!hasChild) {
          setLoadingId(id);
          await loadData?.(node);
          setLoadingId('');
        }
      }
    },
    [isExpanded, loadData, treeData],
  );

  const handleNodeClick = useCallback(
    (node: TreeNodeType) => async (e: React.MouseEvent<HTMLLIElement>) => {
      e.stopPropagation();
      if (canSelect && !canSelect(node)) {
        await toggleNode(node);
        return;
      }
      // Clicking the selected node again clears the selection.
      if (value !== node.id) {
        onChange?.(node.id);
      } else if (allowClear) {
        onChange?.('');
      }
      setOpen(false);
      setSearchText('');
    },
    [allowClear, canSelect, onChange, toggleNode, value],
  );

  const handleClear = useCallback(
    (e: React.MouseEvent<SVGElement>) => {
      e.stopPropagation();
      onChange?.('');
    },
    [onChange],
  );

  const handleArrowClick = useCallback(
    (node: TreeNodeType) => async (e: React.MouseEvent<HTMLButtonElement>) => {
      e.stopPropagation();
      await toggleNode(node);
    },
    [toggleNode],
  );

  const handleOpenChange = useCallback((open: boolean) => {
    setOpen(open);
    if (!open) {
      setSearchText('');
    }
  }, []);

  const renderNodes = useCallback(
    (parentId?: TreeId) => {
      const currentLevelList = parentId
        ? treeData.filter(
            (x) => x.parentId === parentId && visibleNodeIds.has(x.id),
          )
        : treeData.filter(
            (x) =>
              treeData.every((y) => x.parentId !== y.id) &&
              visibleNodeIds.has(x.id),
          );

      if (currentLevelList.length === 0) return null;

      return (
        <ul className={cn('pl-2', { hidden: !isExpanded(parentId) })}>
          {currentLevelList.map((x) => (
            <li
              key={x.id}
              onClick={handleNodeClick(x)}
              className="cursor-pointer"
            >
              <div
                className={cn(
                  'flex justify-between items-center hover:bg-card-soft py-0.5 px-1 rounded-xl',
                  { 'bg-bg-card': value === x.id },
                )}
              >
                <span className="flex-1">{x.title}</span>
                {x.isLeaf || (
                  <Button
                    variant={'ghost'}
                    className="size-7"
                    onClick={handleArrowClick(x)}
                    disabled={loadingId === x.id}
                  >
                    {loadingId === x.id ? (
                      <Loader2 className="animate-spin" />
                    ) : isExpanded(x.id) ? (
                      <ChevronDown />
                    ) : (
                      <ChevronRight />
                    )}
                  </Button>
                )}
              </div>
              {renderNodes(x.id)}
            </li>
          ))}
        </ul>
      );
    },
    [
      handleArrowClick,
      handleNodeClick,
      isExpanded,
      loadingId,
      treeData,
      value,
      visibleNodeIds,
    ],
  );

  useEffect(() => {
    if (isEmpty(treeData)) {
      loadData?.({ id: '', parentId: '', title: '' });
    } else if (defaultExpandRoot && !rootExpansionInitialized.current) {
      rootExpansionInitialized.current = true;
      setExpandedKeys(
        treeData
          .filter((node) =>
            treeData.every((parent) => node.parentId !== parent.id),
          )
          .map((node) => node.id),
      );
    }
  }, [treeData, loadData, defaultExpandRoot]);

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <Button
          variant="outline"
          role="combobox"
          aria-expanded={open}
          className="rounded-2xl !bg-bg-input hover:bg-background border-border-button w-full justify-between px-3 font-normal outline-offset-0 outline-none focus-visible:outline-[3px] [&_svg]:pointer-events-auto group"
        >
          {selectedTitle ? (
            <span className="flex min-w-0 items-center gap-2 truncate text-text-primary">
              {selectedTitle}
            </span>
          ) : (
            <span className="min-w-0 flex-1 truncate text-left text-text-disabled">
              {t('common.pleaseSelect')}
            </span>
          )}
          <div className="flex items-center justify-between">
            {allowClear && hasSelection && (
              <>
                <X
                  className="mx-2 h-4 cursor-pointer text-text-disabled hidden group-hover:block"
                  onClick={handleClear}
                />
                <Separator
                  orientation="vertical"
                  className="min-h-6 h-full hidden group-hover:flex"
                />
              </>
            )}
            <ChevronDown
              size={16}
              className="shrink-0 ml-2 text-text-disabled"
              aria-hidden="true"
            />
          </div>
        </Button>
      </PopoverTrigger>
      <PopoverContent className="p-1 min-w-[var(--radix-popover-trigger-width)]">
        <SearchInput
          value={searchText}
          onChange={(e) => setSearchText(e.target.value)}
        ></SearchInput>
        <ul
          className="max-h-[40vh] overflow-auto"
          onWheel={(e) => e.stopPropagation()}
        >
          {renderNodes() || (
            <div className="px-2 py-4 text-center text-sm text-text-disabled">
              {t('common.noDataFound')}
            </div>
          )}
        </ul>
      </PopoverContent>
    </Popover>
  );
}

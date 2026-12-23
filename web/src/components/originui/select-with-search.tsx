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

'use client';

import { CheckIcon, ChevronDownIcon, XIcon } from 'lucide-react';
import {
  KeyboardEvent,
  MouseEventHandler,
  ReactNode,
  UIEvent,
  forwardRef,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useState,
} from 'react';

import { Button } from '@/components/ui/button';
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import { cn } from '@/lib/utils';
import { Separator } from '../ui/separator';
import { Spin } from '../ui/spin';
import { useTranslation } from 'react-i18next';

export type SelectWithSearchOptionType = {
  label: ReactNode;
  value: string;
  disabled?: boolean;
  icon?: ReactNode;
  description?: ReactNode;
};

export type SelectWithSearchFlagOptionType = {
  label: ReactNode;
  value?: string;
  disabled?: boolean;
  icon?: ReactNode;
  options?: SelectWithSearchOptionType[];
  keywords?: string[];
  description?: ReactNode;
};

export type SelectWithSearchFlagProps = {
  options?: SelectWithSearchFlagOptionType[];
  value?: string;
  onChange?(value: string): void;
  // Return false to activate the trigger without opening the popover.
  onTriggerClick?(): boolean | void;
  triggerClassName?: string;
  triggerId?: string;
  allowClear?: boolean;
  disabled?: boolean;
  placeholder?: string;
  emptyData?: string;
  allowCustomValue?: boolean;
  // Always show the search input even with few options
  alwaysShowSearch?: boolean;
  // Show only the selected option's icon in the trigger instead of its label
  onlyShowSelectedIcon?: boolean;
  // Show the selected option's icon next to its label in the trigger
  showSelectedIcon?: boolean;
  // Return false to veto selecting the custom value on Enter
  onNoMatchEnter?(searchValue: string): boolean | void;
  disableAutoSelectOnEnter?: boolean;
  // Custom display for a value matching no option (e.g. the referenced entity
  // was deleted or is inaccessible). Opt-in: without it the raw value shows.
  renderMissingValue?: (value: string) => ReactNode;
  // While true, an unmatched value is treated as not-yet-loaded instead of
  // missing, so the missing-value display doesn't flash before options arrive.
  loading?: boolean;
  // Scroll pagination: fires when the list scrolls within
  // LoadMoreScrollThreshold px of the bottom.
  onLoadMore?(): void;
  // Whether another page may exist. Set false once the last page is loaded.
  hasMore?: boolean;
  // Set while a page request is in flight so the trigger doesn't fire again.
  loadingMore?: boolean;
  // Rendered above the search input inside the popover.
  popoverHeader?: ReactNode;
  // When set, only this option group's items are listed. Selected-value
  // lookup still spans every group, so the trigger keeps its label while
  // another group is shown.
  activeGroupValue?: string;
  // Filter the loaded items locally with cmdk. Set false when the parent
  // filters server-side; onSearchChange reports the typed query.
  shouldFilter?: boolean;
  onSearchChange?(searchValue: string): void;
  testId?: string;
  optionTestIdPrefix?: string;
};

// Distance from the list bottom (px) at which the next page is requested.
const LoadMoreScrollThreshold = 24;
// Stable identity for the omitted-options default: a fresh `[]` on every render
// invalidates the memos and callbacks that depend on `options`.
const EmptyOptions: SelectWithSearchFlagOptionType[] = [];

function filterFn(value: string, search: string, keywords?: string[]) {
  const searchLower = search.toLowerCase();
  const extendValue = (value + ' ' + (keywords?.join(' ') || '')).toLowerCase();
  if (extendValue.includes(searchLower)) return 1;
  return 0;
}

function findOptionWithoutOptions(
  options: SelectWithSearchFlagOptionType[],
  value: string,
) {
  return options.find((opt) => opt.value === value);
}

function findOptionWithOptions(
  options: SelectWithSearchFlagOptionType[],
  value: string,
) {
  return options
    .map((group) => group?.options?.find((item) => item.value === value))
    .filter(Boolean)[0];
}

function hasMatchingOptions(
  options: SelectWithSearchFlagOptionType[],
  searchValue: string,
) {
  const search = searchValue.trim();
  if (!search) {
    return true;
  }
  return options.some((group) => {
    if (group.options) {
      return group.options.some(
        (option) =>
          filterFn(
            option.value ?? '',
            search,
            typeof option.label === 'string' ? [option.label] : [],
          ) === 1,
      );
    }
    return (
      filterFn(
        group.value ?? '',
        search,
        group.keywords ??
          (typeof group.label === 'string' ? [group.label] : []),
      ) === 1
    );
  });
}

export const SelectWithSearch = forwardRef<
  React.ElementRef<typeof Button>,
  SelectWithSearchFlagProps
>(
  (
    {
      value: val = '',
      onChange,
      onTriggerClick,
      options = EmptyOptions,
      triggerClassName,
      triggerId,
      allowClear = false,
      disabled = false,
      placeholder,
      emptyData,
      allowCustomValue = false,
      alwaysShowSearch = false,
      onlyShowSelectedIcon = false,
      showSelectedIcon = false,
      onNoMatchEnter,
      disableAutoSelectOnEnter = false,
      renderMissingValue,
      loading = false,
      onLoadMore,
      hasMore = false,
      loadingMore = false,
      popoverHeader,
      activeGroupValue,
      shouldFilter = true,
      onSearchChange,
      testId,
      optionTestIdPrefix,
    },
    ref,
  ) => {
    const { t } = useTranslation();
    const resolvedPlaceholder = placeholder ?? t('common.selectPlaceholder');
    const resolvedEmptyData = emptyData ?? t('common.noDataFound');
    const id = useId();
    const [open, setOpen] = useState<boolean>(false);
    const [value, setValue] = useState<string>('');
    const [searchValue, setSearchValue] = useState<string>('');

    const selectedOption = useMemo(() => {
      if (options.every((x) => x.options === undefined)) {
        return findOptionWithoutOptions(options, value);
      } else if (options.every((x) => Array.isArray(x.options))) {
        return findOptionWithOptions(options, value);
      } else {
        // Some have options, some don't
        const optionsWithOptions = options.filter((x) =>
          Array.isArray(x.options),
        );
        const optionsWithoutOptions = options.filter(
          (x) => x.options === undefined,
        );

        const option = findOptionWithOptions(optionsWithOptions, value);
        if (option) {
          return option;
        }
        return findOptionWithoutOptions(optionsWithoutOptions, value);
      }
    }, [options, value]);

    const selectLabel = selectedOption?.label;

    // Mirrors TreeSelect: an unmatched value means the referenced option is
    // gone — unless options may simply not have loaded yet.
    const missingValue =
      value && !selectedOption && !loading ? value : undefined;

    const showSearch = useMemo(() => {
      if (allowCustomValue || alwaysShowSearch) {
        return true;
      }
      if (Array.isArray(options) && options.length > 5) {
        return true;
      }
      if (Array.isArray(options)) {
        const optionsNum = options.reduce((acc, option) => {
          return acc + (option?.options?.length || 0);
        }, 0);
        return optionsNum > 5;
      }
      return false;
    }, [allowCustomValue, alwaysShowSearch, options]);

    const hasCustomSearchValue = useMemo(() => {
      const customValue = searchValue.trim();
      if (!allowCustomValue || !customValue) {
        return false;
      }

      const values = options.flatMap((option) =>
        option.options
          ? option.options.map((item) => item.value)
          : option.value,
      );
      return !values.includes(customValue);
    }, [allowCustomValue, options, searchValue]);

    const handleTriggerClick: MouseEventHandler<HTMLButtonElement> =
      useCallback(
        (event) => {
          if (onTriggerClick?.() === false) {
            event.preventDefault();
          }
        },
        [onTriggerClick],
      );

    const handleSelect = useCallback(
      (val: string) => {
        setValue(val);
        setOpen(false);
        onChange?.(val);
      },
      [onChange],
    );

    const handleClear: MouseEventHandler<SVGElement> = useCallback(
      (e) => {
        e.stopPropagation();
        setValue('');
        onChange?.('');
      },
      [onChange],
    );

    const handleSearchChange = useCallback(
      (nextValue: string) => {
        setSearchValue(nextValue);
        onSearchChange?.(nextValue);
      },
      [onSearchChange],
    );

    const handleInputKeyDown = useCallback(
      (e: KeyboardEvent<HTMLInputElement>) => {
        const keywords = searchValue.trim();
        if (e.key === 'Enter' && keywords) {
          if (disableAutoSelectOnEnter) {
            e.preventDefault();
            onNoMatchEnter?.(keywords);
            setSearchValue('');
            setOpen(false);
          } else if (!hasMatchingOptions(options, keywords)) {
            if (onNoMatchEnter?.(keywords) === false) {
              // Vetoed: prevent cmdk from selecting the custom value item
              e.preventDefault();
            }
          }
        }
      },
      [searchValue, options, onNoMatchEnter, disableAutoSelectOnEnter],
    );

    const handleListScroll = useCallback(
      (event: UIEvent<HTMLDivElement>) => {
        if (!onLoadMore || !hasMore || loadingMore) {
          return;
        }
        const { scrollHeight, scrollTop, clientHeight } = event.currentTarget;
        if (
          scrollHeight - scrollTop - clientHeight <=
          LoadMoreScrollThreshold
        ) {
          onLoadMore();
        }
      },
      [onLoadMore, hasMore, loadingMore],
    );

    useEffect(() => {
      setValue(val);
    }, [val]);

    return (
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <Button
            id={triggerId ?? id}
            variant="outline"
            role="combobox"
            aria-expanded={open}
            onClick={handleTriggerClick}
            ref={ref}
            disabled={disabled}
            data-testid={testId}
            className={cn(
              'rounded-2xl !bg-bg-input hover:bg-background border-border-button w-full  justify-between px-3 font-normal outline-offset-0 outline-none focus-visible:outline-[3px] [&_svg]:pointer-events-auto group',
              triggerClassName,
            )}
          >
            {missingValue && renderMissingValue ? (
              <span className="flex min-w-0 items-center gap-2 truncate text-text-primary">
                {renderMissingValue(missingValue)}
              </span>
            ) : selectLabel || value ? (
              <span className="flex min-w-0 items-center gap-2 text-text-primary">
                {onlyShowSelectedIcon && selectedOption?.icon ? (
                  selectedOption.icon
                ) : (
                  <>
                    {showSelectedIcon && selectedOption?.icon}
                    <span className="min-w-0 truncate">
                      {selectLabel || value}
                    </span>
                  </>
                )}
              </span>
            ) : (
              <span className="min-w-0 flex-1 truncate text-left text-text-disabled">
                {resolvedPlaceholder}
              </span>
            )}
            <div className="flex items-center justify-between">
              {value && allowClear && (
                <>
                  <XIcon
                    className="h-4 mx-2 cursor-pointer text-text-disabled hidden group-hover:block"
                    onClick={handleClear}
                  />
                  <Separator
                    orientation="vertical"
                    className=" min-h-6 h-full hidden group-hover:flex"
                  />
                </>
              )}
              <ChevronDownIcon
                size={16}
                className="text-text-disabled shrink-0 ml-2"
                aria-hidden="true"
              />
            </div>
          </Button>
        </PopoverTrigger>
        <PopoverContent
          className="rounded-2xl border-border-button w-full min-w-[var(--radix-popper-anchor-width)] p-0"
          align="start"
        >
          <Command
            className="p-5"
            filter={filterFn}
            shouldFilter={shouldFilter}
          >
            {popoverHeader}
            {showSearch && (
              <CommandInput
                placeholder={
                  allowCustomValue
                    ? t('common.searchOrEnterToAdd') + '...'
                    : t('common.search') + '...'
                }
                className="placeholder:text-text-disabled"
                value={searchValue}
                onValueChange={handleSearchChange}
                onKeyDown={handleInputKeyDown}
              />
            )}
            <CommandList
              className="mt-2 outline-none"
              onScroll={handleListScroll}
            >
              {!loadingMore && (
                <CommandEmpty>
                  <div
                    dangerouslySetInnerHTML={{ __html: resolvedEmptyData }}
                  ></div>
                </CommandEmpty>
              )}
              {hasCustomSearchValue && (
                <CommandItem
                  value={searchValue.trim()}
                  onSelect={handleSelect}
                  className="mb-1 min-h-10 data-[selected='true']:bg-card-soft"
                >
                  <span className="leading-none">{searchValue.trim()}</span>
                </CommandItem>
              )}
              {options.map((group, groupIndex) => {
                if (
                  activeGroupValue !== undefined &&
                  group.value !== activeGroupValue
                ) {
                  return null;
                }
                if (group.options) {
                  return (
                    <CommandGroup
                      key={group.value || `group-${groupIndex}`}
                      // The group heading repeats the active group's label,
                      // which the popover header already shows.
                      heading={
                        activeGroupValue === undefined ? group.label : undefined
                      }
                      className="mb-1"
                    >
                      {group.options.map((option, optionIndex) => (
                        <CommandItem
                          key={
                            option.value ||
                            `option-${groupIndex}-${optionIndex}`
                          }
                          value={option.value}
                          disabled={option.disabled}
                          keywords={
                            typeof option.label === 'string'
                              ? [option.label]
                              : []
                          }
                          // cmdk trims the item value and hands the trimmed
                          // string to onSelect, which turns whitespace-only
                          // values (Tab, Space, line break) into ''. Select the
                          // option's own value instead.
                          onSelect={() => handleSelect(option.value)}
                          data-testid={
                            optionTestIdPrefix && option.value
                              ? `${optionTestIdPrefix}${option.value}`
                              : 'combobox-option'
                          }
                          className={cn(
                            "relative flex flex-col min-h-10 pr-8 data-[selected='true']:bg-card-soft",
                            option.description
                              ? 'items-start gap-1'
                              : 'justify-center items-start',
                            value === option.value ? 'bg-bg-card' : '',
                          )}
                        >
                          <span className="flex items-center gap-2 leading-none">
                            {option.icon}
                            {option.label}
                          </span>
                          {option.description && (
                            <span className="text-text-secondary text-xs leading-none">
                              {option.description}
                            </span>
                          )}
                          {value === option.value && (
                            <CheckIcon
                              size={16}
                              className="absolute top-1/2 -translate-y-1/2 right-2"
                            />
                          )}
                        </CommandItem>
                      ))}
                    </CommandGroup>
                  );
                } else {
                  return (
                    <CommandItem
                      key={group.value || `item-${groupIndex}`}
                      value={group.value}
                      disabled={group.disabled}
                      keywords={
                        group.keywords ??
                        (typeof group.label === 'string' ? [group.label] : [])
                      }
                      onSelect={(selected) =>
                        handleSelect(group.value ?? selected)
                      }
                      data-testid={
                        optionTestIdPrefix && group.value
                          ? `${optionTestIdPrefix}${group.value}`
                          : 'combobox-option'
                      }
                      className={cn(
                        "relative flex flex-col min-h-10 mb-1 pr-8 data-[selected='true']:bg-card-soft",
                        group.description
                          ? 'items-start gap-1'
                          : 'justify-center items-start',
                        {
                          'bg-bg-card ': value === group.value,
                        },
                      )}
                    >
                      <span className="flex items-center gap-2 leading-none">
                        {group.icon}
                        {group.label}
                      </span>
                      {group.description && (
                        <span className="text-text-secondary text-xs leading-none">
                          {group.description}
                        </span>
                      )}
                      {value === group.value && (
                        <CheckIcon
                          size={16}
                          className="absolute top-1/2 -translate-y-1/2 right-2"
                        />
                      )}
                    </CommandItem>
                  );
                }
              })}
              {loadingMore && (
                <div
                  className="flex items-center justify-center py-2"
                  data-testid="combobox-loading-more"
                >
                  <Spin size="small" />
                </div>
              )}
            </CommandList>
          </Command>
        </PopoverContent>
      </Popover>
    );
  },
);

SelectWithSearch.displayName = 'SelectWithSearch';

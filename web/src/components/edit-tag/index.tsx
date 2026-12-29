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

import { PlusOutlined } from '@ant-design/icons';
import React, { useEffect, useRef, useState } from 'react';

import { cn } from '@/lib/utils';
import { Trash2 } from 'lucide-react';
import { Button } from '../ui/button';
import { Input } from '../ui/input';
import { Tooltip, TooltipContent, TooltipTrigger } from '../ui/tooltip';
interface EditTagsProps extends Pick<
  React.HTMLAttributes<HTMLElement>,
  'id' | 'aria-describedby' | 'aria-invalid'
> {
  value?: string[];
  onChange?: (tags: string[]) => void;
  disabled?: boolean;
  placeholder?: string;
  addButtonTestId?: string;
  inputTestId?: string;
  splitOnSemicolon?: boolean;
}

const EditTag = React.forwardRef<HTMLDivElement, EditTagsProps>(
  function EditTag(
    {
      value = [],
      onChange,
      disabled,
      placeholder,
      addButtonTestId,
      inputTestId,
      splitOnSemicolon = true,
      id,
      'aria-describedby': describedBy,
      'aria-invalid': invalid,
    },
    ref,
  ) {
    const [inputVisible, setInputVisible] = useState(false);
    const [inputValue, setInputValue] = useState('');
    const inputRef = useRef<HTMLInputElement>(null);

    useEffect(() => {
      if (inputVisible) {
        inputRef.current?.focus();
      }
    }, [inputVisible]);

    const handleClose = (removedTag: string) => {
      const newTags = value?.filter((tag) => tag !== removedTag);
      onChange?.(newTags ?? []);
    };

    const showInput = () => {
      setInputVisible(true);
    };

    const handleInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
      setInputValue(e.target.value);
    };

    const handleInputConfirm = () => {
      if (inputValue && value) {
        const seenTags = new Set(value);
        const newTags = (
          splitOnSemicolon ? inputValue.split(';') : [inputValue]
        )
          .map((tag) => tag.trim())
          .filter((tag) => {
            if (!tag || seenTags.has(tag)) return false;
            seenTags.add(tag);
            return true;
          });
        onChange?.([...value, ...newTags]);
      }
      setInputVisible(false);
      setInputValue('');
    };

    const forMap = (tag: string) => {
      return (
        <Tooltip key={tag}>
          <TooltipContent side="top">{tag}</TooltipContent>
          <TooltipTrigger asChild>
            <div
              className={cn(
                'w-fit h-8 flex items-center justify-center gap-2 border border-border-button rounded-sm bg-bg-card',
                disabled ? 'px-2' : 'ps-2 pe-1',
              )}
            >
              <div className="flex gap-2 items-center">
                <div className="max-w-80 whitespace-nowrap overflow-hidden text-ellipsis">
                  {tag}
                </div>
                {!disabled && (
                  <Button
                    variant="delete"
                    size="icon-xs"
                    type="button"
                    onClick={() => handleClose(tag)}
                  >
                    <Trash2 className="size-[1em]" />
                  </Button>
                )}
              </div>
            </div>
          </TooltipTrigger>
        </Tooltip>
      );
    };

    const controlProps = {
      id,
      'aria-describedby': describedBy,
      'aria-invalid': invalid,
    };
    const tagChild = value?.map(forMap);

    return (
      <div ref={ref}>
        {inputVisible && (
          <Input
            {...controlProps}
            ref={inputRef}
            type="text"
            className="h-8 bg-bg-card mb-1"
            value={inputValue}
            placeholder={placeholder}
            onChange={handleInputChange}
            onBlur={handleInputConfirm}
            disabled={disabled}
            data-testid={inputTestId}
            onKeyDown={(e) => {
              // Ignore the Enter that confirms an IME (e.g. Chinese/Japanese)
              // composition, otherwise the half-composed text is committed as a
              // tag and the input closes before the user finishes typing.
              if (e?.key === 'Enter' && !e.nativeEvent.isComposing) {
                handleInputConfirm();
              }
            }}
          />
        )}
        <div className="flex gap-2 py-1 flex-wrap">
          {Array.isArray(tagChild) && tagChild.length > 0 && <>{tagChild}</>}

          {!inputVisible && !disabled && (
            <Button
              {...controlProps}
              variant="outline"
              size="icon"
              type="button"
              onClick={showInput}
              disabled={disabled}
              data-testid={addButtonTestId}
            >
              <PlusOutlined />
            </Button>
          )}
        </div>
      </div>
    );
  },
);

export default EditTag;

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

import { Input, InputProps } from '@/components/ui/input';
import { PenLine } from 'lucide-react';
import { forwardRef, useCallback, useEffect, useRef, useState } from 'react';
import { useHandleNameChange } from './use-handle-name-change';

type NameInputProps = {
  value: string;
  onChange: (value: string) => void;
};

export const NameInput = forwardRef<
  HTMLInputElement,
  InputProps & NameInputProps
>(function NameInput({ value, onChange }, ref) {
  const { name, handleNameBlur, handleNameChange } = useHandleNameChange(value);
  const inputRef = useRef<HTMLInputElement>(null);

  const [isEditingMode, setIsEditingMode] = useState(false);

  const switchIsEditingMode = useCallback(() => {
    setIsEditingMode((prev) => !prev);
  }, []);

  const handleBlur = useCallback(() => {
    const nextName = handleNameBlur();
    setIsEditingMode(false);
    onChange(nextName);
  }, [handleNameBlur, onChange]);

  useEffect(() => {
    if (isEditingMode && inputRef.current) {
      requestAnimationFrame(() => {
        inputRef.current?.focus();
      });
    }
  }, [isEditingMode]);

  return (
    <div className="flex items-center gap-1 flex-1" ref={ref}>
      {isEditingMode ? (
        <Input
          ref={inputRef}
          value={name}
          onBlur={handleBlur}
          onChange={handleNameChange}
        ></Input>
      ) : (
        <div className="flex items-center justify-between gap-2 text-base w-full">
          <span className="truncate flex-1">{name}</span>
          <PenLine
            onClick={switchIsEditingMode}
            className="size-3.5 text-text-secondary cursor-pointer hidden group-hover:block"
          />
        </div>
      )}
    </div>
  );
});

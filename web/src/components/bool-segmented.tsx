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

import { ComponentPropsWithoutRef } from 'react';

import { Tabs, TabsList, TabsTrigger } from './ui/tabs';

const BoolOptions = [
  { value: 'true', label: 'True' },
  { value: 'false', label: 'False' },
];

type BoolSegmentedProps = Omit<
  ComponentPropsWithoutRef<typeof Tabs>,
  'value' | 'defaultValue' | 'onValueChange' | 'children'
> & {
  value?: boolean;
  defaultValue?: boolean;
  onChange?: (value: boolean) => void;
};

export function BoolSegmented({
  value,
  defaultValue,
  onChange,
  className,
  ...props
}: BoolSegmentedProps) {
  const handleValueChange = (nextValue: string) => {
    onChange?.(nextValue === 'true');
  };

  return (
    <Tabs
      value={value === undefined ? undefined : String(value)}
      defaultValue={
        defaultValue === undefined ? undefined : String(defaultValue)
      }
      onValueChange={handleValueChange}
      {...props}
    >
      <TabsList className={className}>
        {BoolOptions.map((option) => (
          <TabsTrigger key={option.value} value={option.value}>
            {option.label}
          </TabsTrigger>
        ))}
      </TabsList>
    </Tabs>
  );
}

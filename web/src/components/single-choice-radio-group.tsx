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

import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { useId } from 'react';

export type RadioGroupOption = {
  label: string;
  value: string | number | boolean;
};

interface SingleChoiceRadioGroupProps {
  options: RadioGroupOption[];
  value: unknown;
  onValueChange: (value: RadioGroupOption['value']) => void;
  disabled?: boolean;
}

export const SingleChoiceRadioGroup = ({
  options,
  value,
  onValueChange,
  disabled,
}: SingleChoiceRadioGroupProps) => {
  const groupId = useId();
  const selectedIndex = options.findIndex((option) =>
    Object.is(option.value, value),
  );

  const handleValueChange = (optionIndex: string) => {
    const option = options[Number(optionIndex)];
    if (option) {
      onValueChange(option.value);
    }
  };

  return (
    <RadioGroup
      value={selectedIndex < 0 ? '' : String(selectedIndex)}
      onValueChange={handleValueChange}
      disabled={disabled}
      className="flex flex-wrap gap-x-6 gap-y-3"
    >
      {options.map((option, index) => {
        const id = `${groupId}-${index}`;
        const optionKey = `${typeof option.value}-${String(option.value)}`;
        return (
          <div key={optionKey} className="flex items-center gap-2">
            <RadioGroupItem value={String(index)} id={id} />
            <Label htmlFor={id} className="font-normal">
              {option.label}
            </Label>
          </div>
        );
      })}
    </RadioGroup>
  );
};

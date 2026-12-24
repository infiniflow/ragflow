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

import * as React from 'react';

import { cn } from '@/lib/utils';
import { Checkbox } from './checkbox';

type SelectAllCheckboxProps = React.ComponentPropsWithoutRef<
  typeof Checkbox
> & {
  visible: boolean;
};

const SelectAllCheckbox = React.forwardRef<
  React.ElementRef<typeof Checkbox>,
  SelectAllCheckboxProps
>(({ visible, className, ...props }, ref) => (
  <Checkbox
    ref={ref}
    className={cn(
      'transition-opacity',
      visible
        ? 'pointer-events-auto opacity-100'
        : 'pointer-events-none opacity-0 group-hover:pointer-events-auto group-hover:opacity-100 focus-visible:pointer-events-auto focus-visible:opacity-100',
      className,
    )}
    {...props}
  />
));
SelectAllCheckbox.displayName = 'SelectAllCheckbox';

type SelectRowCheckboxProps = React.ComponentPropsWithoutRef<
  typeof Checkbox
> & {
  selectionActive?: boolean;
};

const SelectRowCheckbox = React.forwardRef<
  React.ElementRef<typeof Checkbox>,
  SelectRowCheckboxProps
>(({ selectionActive = false, className, ...props }, ref) => (
  <Checkbox
    ref={ref}
    className={cn(
      'pointer-events-none opacity-0 transition-opacity',
      'group-hover:pointer-events-auto group-hover:opacity-100',
      'focus-visible:pointer-events-auto focus-visible:opacity-100',
      'data-[state=checked]:pointer-events-auto data-[state=checked]:opacity-100',
      'data-[state=indeterminate]:pointer-events-auto data-[state=indeterminate]:opacity-100',
      selectionActive && 'pointer-events-auto opacity-100',
      className,
    )}
    {...props}
  />
));
SelectRowCheckbox.displayName = 'SelectRowCheckbox';

export { SelectAllCheckbox, SelectRowCheckbox };

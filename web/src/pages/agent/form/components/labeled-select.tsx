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

import { SelectWithSearch } from '@/components/originui/select-with-search';
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
  useFormField,
} from '@/components/ui/form';
import {
  type ComponentPropsWithoutRef,
  type ComponentRef,
  type ReactNode,
  forwardRef,
  useCallback,
} from 'react';
import { type ControllerRenderProps, useFormContext } from 'react-hook-form';

export const LabeledSelect = forwardRef<
  ComponentRef<typeof SelectWithSearch>,
  ComponentPropsWithoutRef<typeof SelectWithSearch>
>(function LabeledSelect(props, ref) {
  const { formItemId } = useFormField();
  return <SelectWithSearch {...props} triggerId={formItemId} ref={ref} />;
});

export function SelectFormField({
  name,
  label,
  tooltip,
  options,
}: {
  name: string;
  label: ReactNode;
  tooltip?: ReactNode;
  options: ComponentPropsWithoutRef<typeof SelectWithSearch>['options'];
}) {
  const { control } = useFormContext();
  const renderField = useCallback(
    ({ field }: { field: ControllerRenderProps }) => (
      <FormItem>
        <FormLabel tooltip={tooltip}>{label}</FormLabel>
        <FormControl>
          <LabeledSelect {...field} options={options} />
        </FormControl>
        <FormMessage />
      </FormItem>
    ),
    [label, options, tooltip],
  );
  return <FormField control={control} name={name} render={renderField} />;
}

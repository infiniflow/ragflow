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
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { ReactNode, forwardRef } from 'react';
import { useFormContext } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { JsonSchemaDataType, VariableType } from '../../constant';
import {
  BuildQueryVariableOptions,
  useFilterQueryVariableOptionsByTypes,
} from '../../hooks/use-get-begin-query';
import { GroupedSelectWithSecondaryMenu } from './select-with-secondary-menu';

// Union type to support both JsonSchemaDataType and VariableType for filtering
type QueryVariableType = JsonSchemaDataType | VariableType;

type QueryVariableProps = {
  name?: string;
  types?: QueryVariableType[];
  label?: ReactNode;
  hideLabel?: boolean;
  className?: string;
  onChange?: (value: string) => void;
  pureQuery?: boolean;
  value?: string;
  tooltip?: ReactNode;
} & BuildQueryVariableOptions;

// RAGFlowFormItem's FormControl (a Radix Slot) clones its child with a ref,
// so this component must forward it to the underlying select trigger.
export const QueryVariable = forwardRef<HTMLButtonElement, QueryVariableProps>(
  function QueryVariable(
    {
      name = 'query',
      types = [],
      label,
      hideLabel = false,
      className,
      onChange,
      pureQuery = false,
      value,
      tooltip,
      nodeIds = [],
      variablesExceptOperatorOutputs,
    },
    ref,
  ) {
    const { t } = useTranslation();
    const form = useFormContext();

    const finalOptions = useFilterQueryVariableOptionsByTypes({
      types,
      nodeIds,
      variablesExceptOperatorOutputs,
    });

    const renderWidget = (
      value?: string,
      handleChange?: (value: string) => void,
    ) => (
      <GroupedSelectWithSecondaryMenu
        ref={ref}
        options={finalOptions}
        value={value}
        onChange={(val) => {
          handleChange?.(val);
          onChange?.(val);
        }}
        // allowClear
        types={types}
      ></GroupedSelectWithSecondaryMenu>
    );

    if (pureQuery) {
      return renderWidget(value, onChange);
    }

    return (
      <FormField
        control={form.control}
        name={name}
        render={({ field }) => (
          <FormItem className={className}>
            {hideLabel || (
              <FormLabel
                tooltip={tooltip ?? (label ? undefined : t('flow.queryTip'))}
              >
                {label || t('flow.query')}
              </FormLabel>
            )}
            <FormControl>
              {renderWidget(field.value, field.onChange)}
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
    );
  },
);

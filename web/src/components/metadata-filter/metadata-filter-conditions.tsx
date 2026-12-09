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

import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { Separator } from '@/components/ui/separator';
import { ComparisonOperator, SwitchLogicOperator } from '@/constants/agent';
import {
  getEquivalentListOperator,
  getMetadataTypeOperators,
  isKnownComparisonOperator,
  isMultiValueOperator,
  reshapeOperatorValue,
} from '@/constants/metadata';
import { useBuildSwitchOperatorOptions } from '@/hooks/logic-hooks/use-build-operator-options';
import {
  MetadataValueType,
  useFetchKnowledgeMetadata,
  useFetchKnowledgeMetadataFieldTypes,
} from '@/hooks/use-knowledge-request';
import { cn } from '@/lib/utils';
import { Plus, X } from 'lucide-react';
import { useCallback, useEffect, useMemo } from 'react';
import { useFieldArray, useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { LogicalOperator } from '../logical-operator';
import { SelectWithSearch } from '../originui/select-with-search';
import { Card, CardContent } from '../ui/card';
import { InputSelect, InputSelectOption } from '../ui/input-select';

type ConditionCardsProps = {
  fieldName: string;
  index: number;
  name: string;
  remove: (index: number) => void;
  fieldTypes: Record<string, MetadataValueType>;
  metadata: ReturnType<typeof useFetchKnowledgeMetadata>;
  variableOptions: InputSelectOption[];
};

function ConditionCards({
  fieldName,
  index,
  name,
  remove,
  fieldTypes,
  metadata,
  variableOptions,
}: ConditionCardsProps) {
  const { t } = useTranslation();
  const form = useFormContext();
  const op = useWatch({ name: `${name}.${index}.op` });
  const key = useWatch({ name: fieldName });

  // The field's type decides which operators can express a condition on it.
  // An untyped field keeps every operator.
  const fieldType = key ? fieldTypes[key] : undefined;
  const allowedOperators = useMemo(
    () => getMetadataTypeOperators(fieldType),
    [fieldType],
  );
  // A saved condition keeps its operator in the picker even when the field's
  // type does not list it: it is still what the condition means, and filtering
  // it out would render the picker blank.
  const offeredOperators = useMemo(() => {
    if (!op || allowedOperators.includes(op as ComparisonOperator)) {
      return allowedOperators;
    }
    return isKnownComparisonOperator(op)
      ? [...allowedOperators, op as ComparisonOperator]
      : allowedOperators;
  }, [allowedOperators, op]);
  const switchOperatorOptions =
    useBuildSwitchOperatorOptions(offeredOperators);

  // A key typed or retyped after its operator was chosen keeps the operator that
  // means the same thing ("=" on a collection is membership) and the value shape
  // the new operator takes, so retyping never empties a saved condition.
  useEffect(() => {
    if (!fieldType) {
      return;
    }
    if (op && allowedOperators.includes(op as ComparisonOperator)) {
      return;
    }
    const equivalent = getEquivalentListOperator(op);
    const equivalentOffered =
      !!equivalent && allowedOperators.includes(equivalent);
    // An operator the type does not offer but the picker can show is left as it
    // is instead of being replaced by the first one offered: "start with" and
    // "contains" are different queries, and swapping one for the other silently
    // changes what the filter matches.
    if (!equivalentOffered && op && isKnownComparisonOperator(op)) {
      return;
    }
    // A condition with no operator, or one the picker cannot show at all, takes
    // the type's first operator and that operator's value shape.
    const nextOp = equivalentOffered
      ? (equivalent as ComparisonOperator)
      : allowedOperators[0];
    const current = form.getValues(`${name}.${index}.value`);
    form.setValue(`${name}.${index}.op`, nextOp);
    form.setValue(
      `${name}.${index}.value`,
      reshapeOperatorValue(current, nextOp),
    );
  }, [allowedOperators, fieldType, form, index, name, op]);

  const valueOptions = useMemo(() => {
    const candidateOptions =
      !key ||
      !metadata?.data ||
      !metadata.data[key] ||
      typeof metadata.data[key] !== 'object'
        ? []
        : Object.keys(metadata.data[key]).map((item: string) => ({
            value: item,
            label: item,
          }));
    return [...candidateOptions, ...variableOptions];
  }, [key, metadata?.data, variableOptions]);

  const handleChangeOp = useCallback(
    (value: string) => {
      form.setValue(`${name}.${index}.op`, value);
      if (!['in', 'not in'].includes(value) && !['in', 'not in'].includes(op)) {
        return;
      }
      if (value === 'in' || value === 'not in') {
        form.setValue(`${name}.${index}.value`, []);
      } else {
        form.setValue(`${name}.${index}.value`, '');
      }
    },
    [form, index, op, name],
  );

  return (
    <div className="flex gap-1">
      <Card
        className={cn(
          'relative bg-transparent border-input-border border flex-1 min-w-0',
        )}
      >
        <section className="p-2 bg-bg-card flex justify-between items-center">
          <FormField
            control={form.control}
            name={fieldName}
            render={({ field }) => (
              <FormItem className="flex-1 min-w-0">
                <FormControl>
                  <Input
                    {...field}
                    placeholder={t('common.pleaseInput')}
                  ></Input>
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <div className="flex items-center">
            <Separator orientation="vertical" className="h-2.5" />
            <FormField
              control={form.control}
              name={`${name}.${index}.op`}
              render={({ field }) => (
                <FormItem>
                  <FormControl>
                    <SelectWithSearch
                      {...field}
                      onChange={(value) => {
                        handleChangeOp(value);
                      }}
                      options={switchOperatorOptions}
                      onlyShowSelectedIcon
                      triggerClassName="w-30 bg-transparent border-none"
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>
        </section>
        <CardContent className="p-4 ">
          <FormField
            control={form.control}
            name={`${name}.${index}.value`}
            render={({ field: valueField }) => {
              return (
                <FormItem>
                  <FormControl>
                    <InputSelect
                      placeholder={t('common.pleaseInput')}
                      {...valueField}
                      options={valueOptions}
                      className="w-full"
                      multi={op === 'in' || op === 'not in'}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              );
            }}
          />
        </CardContent>
      </Card>
      <Button
        variant={'ghost'}
        type="button"
        disabled={form.formState.disabled}
        onClick={() => remove(index)}
      >
        <X />
      </Button>
    </div>
  );
}

export function MetadataFilterConditions({
  kbIds,
  prefix = '',
  variableOptions = [],
}: {
  kbIds: string[];
  prefix?: string;
  variableOptions?: InputSelectOption[];
}) {
  const { t } = useTranslation();
  const form = useFormContext();
  const name = prefix + 'meta_data_filter.manual';
  const logic = prefix + 'meta_data_filter.logic';
  const metadata = useFetchKnowledgeMetadata(kbIds);
  const fieldTypes = useFetchKnowledgeMetadataFieldTypes(kbIds);

  const metadataKeys = useMemo(
    () => Object.keys(metadata.data),
    [metadata.data],
  );

  const { fields, remove, append } = useFieldArray({
    name,
    control: form.control,
  });

  const add = useCallback(
    (key: string) => () => {
      if (fields.length === 1) {
        form.setValue(logic, SwitchLogicOperator.And);
      }
      // Start with an operator the field's type supports, so a list field never
      // opens on an equality the filter cannot mean.
      const op = getMetadataTypeOperators(fieldTypes.data[key])[0];
      append({
        key,
        value: isMultiValueOperator(op) ? [] : '',
        op,
      });
    },
    [append, fieldTypes.data, fields.length, form, logic],
  );

  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-center justify-between">
        <FormLabel>{t('chat.conditions')}</FormLabel>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant={'ghost'}
              type="button"
              disabled={form.formState.disabled}
            >
              <Plus />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent className="max-h-[300px] !overflow-y-auto scrollbar-auto">
            {metadataKeys.length === 0 ? (
              <DropdownMenuItem disabled>
                {t('knowledgeDetails.emptyMetadata')}
              </DropdownMenuItem>
            ) : (
              metadataKeys.map((key, idx) => {
                return (
                  <DropdownMenuItem
                    key={idx}
                    disabled={form.formState.disabled}
                    onClick={add(key)}
                  >
                    {key}
                  </DropdownMenuItem>
                );
              })
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <section className="flex">
        {fields.length > 1 && <LogicalOperator name={logic}></LogicalOperator>}
        <div className="space-y-5 flex-1 w-[calc(100%-56px)]">
          {fields.map((field, index) => {
            const typeField = `${name}.${index}.key`;
            return (
              <ConditionCards
                key={field.id}
                fieldName={typeField}
                index={index}
                name={name}
                remove={remove}
                fieldTypes={fieldTypes.data}
                metadata={metadata}
                variableOptions={variableOptions}
              />
            );
          })}
        </div>
      </section>
    </section>
  );
}

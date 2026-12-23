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
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { BlurInput } from '@/components/ui/input';
import { Separator } from '@/components/ui/separator';
import { Switch } from '@/components/ui/switch';
import { getDirAttribute } from '@/utils/text-direction';
import { Plus, X } from 'lucide-react';
import { useCallback } from 'react';
import { useFieldArray, useFormContext } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

interface DynamicVariableFormProps {
  name?: string;
}

export function DynamicVariableForm({
  name = 'prompt_config.parameters',
}: DynamicVariableFormProps) {
  const { t } = useTranslation();
  const form = useFormContext();

  const { fields, remove, append } = useFieldArray({
    name,
    control: form.control,
    shouldUnregister: false,
  });

  const add = useCallback(() => {
    append({
      key: '',
      optional: false,
    });
  }, [append]);

  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-center justify-between">
        <FormLabel tooltip={t('chat.variableTip')}>
          {t('chat.variable')}
        </FormLabel>
        <Button
          disabled={form.formState.disabled}
          variant="ghost"
          size="icon-sm"
          className="border-0"
          type="button"
          onClick={add}
        >
          <Plus />
        </Button>
      </div>

      <div className="grid grid-cols-[1fr_auto_auto_auto] items-center gap-2">
        <div className="contents text-text-secondary text-xs">
          <span>{t('chat.key')}</span>
          <span />
          <span>{t('chat.optional')}</span>
          <span />
        </div>

        <div className="grid grid-cols-subgrid items-center col-span-4 gap-y-4">
          {fields.map((field, index) => {
            const typeField = `${name}.${index}.key`;
            const keyValue = form.watch(typeField);
            return (
              <div key={field.id} className="contents">
                <FormField
                  control={form.control}
                  name={`${name}.${index}.key`}
                  render={({ field }) => (
                    <FormItem className="flex-1">
                      <FormControl>
                        <BlurInput
                          {...field}
                          placeholder={t('common.pleaseInput')}
                          dir={getDirAttribute(keyValue || '')}
                        ></BlurInput>
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <Separator className="w-3 text-text-secondary" />

                <FormField
                  control={form.control}
                  name={`${name}.${index}.optional`}
                  render={({ field }) => (
                    <FormItem className="flex-1">
                      <FormControl>
                        <Switch
                          checked={field.value}
                          disabled={field.disabled}
                          onCheckedChange={field.onChange}
                        ></Switch>
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <Button
                  disabled={form.formState.disabled}
                  variant="ghost"
                  size="icon-sm"
                  className="border-0"
                  type="button"
                  onClick={() => remove(index)}
                >
                  <X className="text-text-secondary" />
                </Button>
              </div>
            );
          })}
        </div>
      </div>
    </section>
  );
}

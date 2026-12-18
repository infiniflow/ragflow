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

import { FormContainer } from '@/components/form-container';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { TopNFormField } from '@/components/top-n-item';
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
  useFormField,
} from '@/components/ui/form';
import { useTranslate } from '@/hooks/common-hooks';
import { zodResolver } from '@hookform/resolvers/zod';
import {
  type ComponentPropsWithoutRef,
  type ComponentRef,
  forwardRef,
  memo,
  useMemo,
} from 'react';
import { useForm, useFormContext } from 'react-hook-form';
import { z } from 'zod';
import { OctenTimeRange, initialOctenSearchValues } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { ApiKeyField } from '../components/api-key-field';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { QueryVariable } from '../components/query-variable';

const OctenTimeRangeLabelKeys: Record<OctenTimeRange, string> = {
  [OctenTimeRange.Any]: 'octenTimeRangeAny',
  [OctenTimeRange.Day]: 'octenTimeRangeDay',
  [OctenTimeRange.Week]: 'octenTimeRangeWeek',
  [OctenTimeRange.Month]: 'octenTimeRangeMonth',
  [OctenTimeRange.Year]: 'octenTimeRangeYear',
};

const LabeledSelect = forwardRef<
  ComponentRef<typeof SelectWithSearch>,
  ComponentPropsWithoutRef<typeof SelectWithSearch>
>(function LabeledSelect(props, ref) {
  const { formItemId } = useFormField();
  return <SelectWithSearch {...props} triggerId={formItemId} ref={ref} />;
});

export function useOctenFormPartialSchema() {
  const { t } = useTranslate('flow');

  return useMemo(
    () => ({
      api_key: z
        .string()
        .refine((value) => value.trim().length > 0, t('apiKeyRequired')),
      time_range: z.string().optional(),
      top_n: z.coerce.number(),
    }),
    [t],
  );
}

// An imported DSL may omit top_n; the slider would then register 0, which the
// backend rejects, so fall back to the default the node is created with.
export function withOctenTopNDefault<T extends Record<string, any>>(
  values: T,
): T {
  if (values?.top_n !== undefined && values?.top_n !== null) {
    return values;
  }
  return { ...values, top_n: initialOctenSearchValues.top_n };
}

export function OctenWidgets() {
  const { t } = useTranslate('flow');
  const form = useFormContext();

  const timeRangeOptions = useMemo(
    () =>
      Object.values(OctenTimeRange).map((x) => ({
        value: x,
        label: t(OctenTimeRangeLabelKeys[x]),
      })),
    [t],
  );

  return (
    <>
      <ApiKeyField placeholder={t('octenApiKeyTip')} required></ApiKeyField>
      <FormField
        control={form.control}
        name={'time_range'}
        render={({ field }) => (
          <FormItem>
            <FormLabel tooltip={t('octenTimeRangeTip')}>
              {t('octenTimeRange')}
            </FormLabel>
            <FormControl>
              <LabeledSelect {...field} options={timeRangeOptions} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <TopNFormField max={20}></TopNFormField>
    </>
  );
}

const OctenOutputList = buildOutputList(initialOctenSearchValues.outputs);

function OctenForm({ node }: INextOperatorForm) {
  const formValues = useFormValues(initialOctenSearchValues, node);
  const defaultValues = useMemo(
    () => withOctenTopNDefault(formValues),
    [formValues],
  );
  const partialSchema = useOctenFormPartialSchema();
  const FormSchema = useMemo(
    () => z.object({ query: z.string(), ...partialSchema }),
    [partialSchema],
  );

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <QueryVariable></QueryVariable>
          <OctenWidgets></OctenWidgets>
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={OctenOutputList}></Output>
      </div>
    </Form>
  );
}

export default memo(OctenForm);

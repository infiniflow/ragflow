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

import EditTag from '@/components/edit-tag';
import { FormContainer } from '@/components/form-container';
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
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { zodResolver } from '@hookform/resolvers/zod';
import {
  type ComponentPropsWithoutRef,
  type ComponentRef,
  forwardRef,
  memo,
  useMemo,
} from 'react';
import { useForm, useFormContext } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { ExaSearchType, initialExaSearchValues } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { ApiKeyField } from '../components/api-key-field';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { QueryVariable } from '../components/query-variable';

const ExaSearchTypeLabelKeys: Record<ExaSearchType, string> = {
  [ExaSearchType.Auto]: 'exaSearchTypeAuto',
  [ExaSearchType.Lite]: 'exaSearchTypeLite',
};

const LabeledSelect = forwardRef<
  ComponentRef<typeof SelectWithSearch>,
  ComponentPropsWithoutRef<typeof SelectWithSearch>
>(function LabeledSelect(props, ref) {
  const { formItemId } = useFormField();
  return <SelectWithSearch {...props} triggerId={formItemId} ref={ref} />;
});

type DomainListFieldProps = {
  name: 'include_domains' | 'exclude_domains';
  label: string;
  tooltip: string;
};

// Domains are stored as a plain string array, the shape the backend's search
// filter validation and the canvas checklist expect for these fields. EditTag
// trims entries, drops blanks and duplicates, and accepts several domains
// separated by semicolons.
function DomainListField({ name, label, tooltip }: DomainListFieldProps) {
  const { t } = useTranslation();
  const form = useFormContext();

  return (
    <FormField
      control={form.control}
      name={name}
      render={({ field }) => (
        <FormItem>
          <FormLabel tooltip={tooltip}>{label}</FormLabel>
          <FormControl>
            <EditTag
              value={field.value ?? []}
              onChange={field.onChange}
              placeholder={t('flow.exaDomainPlaceholder')}
              addButtonTestId={`exa-${name}-add`}
              inputTestId={`exa-${name}-input`}
            ></EditTag>
          </FormControl>
          <FormMessage />
        </FormItem>
      )}
    />
  );
}

export const ExaFormPartialSchema = {
  api_key: z.string().optional(),
  search_type: z.string().optional(),
  include_domains: z.array(z.string()).optional(),
  exclude_domains: z.array(z.string()).optional(),
  top_n: z.coerce.number(),
};

const FormSchema = z.object({
  query: z.string(),
  ...ExaFormPartialSchema,
});

export function ExaWidgets() {
  const { t } = useTranslation();
  const form = useFormContext();

  const searchTypeOptions = useMemo(
    () =>
      Object.values(ExaSearchType).map((x) => ({
        value: x,
        label: t(`flow.${ExaSearchTypeLabelKeys[x]}`),
      })),
    [t],
  );

  return (
    <>
      <ApiKeyField placeholder={t('flow.exaApiKeyTip')} required></ApiKeyField>
      <FormField
        control={form.control}
        name={'search_type'}
        render={({ field }) => (
          <FormItem>
            <FormLabel tooltip={t('flow.exaSearchTypeTip')}>
              {t('flow.exaSearchType')}
            </FormLabel>
            <FormControl>
              <LabeledSelect {...field} options={searchTypeOptions} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <DomainListField
        name="include_domains"
        label={t('flow.exaIncludeDomains')}
        tooltip={t('flow.exaIncludeDomainsTip')}
      ></DomainListField>
      <DomainListField
        name="exclude_domains"
        label={t('flow.exaExcludeDomains')}
        tooltip={t('flow.exaExcludeDomainsTip')}
      ></DomainListField>
      <TopNFormField max={10}></TopNFormField>
    </>
  );
}

const ExaOutputList = buildOutputList(initialExaSearchValues.outputs);

function ExaForm({ node }: INextOperatorForm) {
  const defaultValues = useFormValues(initialExaSearchValues, node);

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues,
    resolver: zodResolver(FormSchema),
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <QueryVariable></QueryVariable>
          <ExaWidgets></ExaWidgets>
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={ExaOutputList}></Output>
      </div>
    </Form>
  );
}

export default memo(ExaForm);

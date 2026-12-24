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

import { CompilationTemplateFormField } from '@/components/compilation-template-form-field';
import {
  LlmSettingFieldItems,
  LlmSettingSchema,
} from '@/components/llm-setting-items/next';
import { useSyncExternalFormErrors } from '@/components/pipeline-operator-tabs/use-sync-external-form-errors';
import { Form } from '@/components/ui/form';
import {
  useRevalidateUnavailableValue,
  useUnavailableCompilationTemplateGroupFormSchema,
  useUnavailableModelFormSchema,
} from '@/hooks/use-unavailable-value-validation';
import { zodResolver } from '@hookform/resolvers/zod';
import type { TFunction } from 'i18next';
import { memo } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { initialCompilationValues } from '../../constant/pipeline';
import { useResourceTenantId } from '../../context';
import { useFormChangeCallback } from '../../hooks/use-form-change-callback';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';

/**
 * A compiler node is configured by exactly one of three selectors: a template
 * group, a single compilation template, or a builtin compiler. The latter is
 * resolved from the compilers shipped with the product, so a node can compile
 * without any user-created template at all.
 */
export function buildCompilationFormSchema(t: TFunction) {
  return z
    .object({
      compilation_template_group_id: z.string().optional(),
      compilation_template_id: z.string().optional(),
      builtin_compiler_id: z.string().optional(),
      ...LlmSettingSchema,
    })
    .refine(
      (values) =>
        Boolean(
          values.compilation_template_group_id ||
          values.compilation_template_id ||
          values.builtin_compiler_id,
        ),
      {
        path: ['compilation_template_group_id'],
        message: t('knowledgeConfiguration.compilationTemplateRequired'),
      },
    );
}

function useFormSchema() {
  const { t } = useTranslation();
  return buildCompilationFormSchema(t);
}

export type CompilationFormSchemaType = z.infer<
  ReturnType<typeof useFormSchema>
>;

const outputList = buildOutputList(initialCompilationValues.outputs);

const CompilationForm = ({
  node,
  onValuesChange,
  hideOutputs,
  externalErrors,
}: INextOperatorForm) => {
  const defaultValues = useFormValues(initialCompilationValues, node);
  const resourceTenantId = useResourceTenantId();
  const FormSchema = useFormSchema();
  const { formSchema: groupFormSchema, templateGroupsFetched } =
    useUnavailableCompilationTemplateGroupFormSchema(FormSchema);
  const { formSchema, modelsFetched } = useUnavailableModelFormSchema(
    groupFormSchema,
    { resourceTenantId },
  );

  const form = useForm<CompilationFormSchemaType>({
    defaultValues,
    resolver: zodResolver(formSchema),
    mode: 'onChange',
  });

  useSyncExternalFormErrors(form, externalErrors);

  useWatchFormChange(node?.id, form);
  useFormChangeCallback(form, onValuesChange);

  // Persisted model/group references from an imported dsl.json do not exist
  // under the importer's tenant — surface the errors once the lists load.
  useRevalidateUnavailableValue(
    form,
    templateGroupsFetched,
    'compilation_template_group_id',
  );
  useRevalidateUnavailableValue(form, modelsFetched, 'llm_id');

  return (
    <Form {...form}>
      <FormWrapper>
        <CompilationTemplateFormField
          name="compilation_template_group_id"
          builtinCompilerName="builtin_compiler_id"
          templateIdName="compilation_template_id"
        ></CompilationTemplateFormField>
        <LlmSettingFieldItems
          resourceTenantId={resourceTenantId}
        ></LlmSettingFieldItems>
      </FormWrapper>
      {!hideOutputs && (
        <div className="p-5">
          <Output list={outputList}></Output>
        </div>
      )}
    </Form>
  );
};

export default memo(CompilationForm);

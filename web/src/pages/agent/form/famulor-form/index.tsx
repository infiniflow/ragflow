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

import { SwitchFormField } from '@/components/switch-form-field';
import { TopNFormField } from '@/components/top-n-item';
import { Input } from '@/components/ui/input';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { useTranslate } from '@/hooks/common-hooks';
import { memo, useMemo } from 'react';
import { z } from 'zod';
import {
  FamulorAgentOnlyOperations,
  FamulorOperation,
  initialFamulorValues,
} from '../../constant';
import { INextOperatorForm } from '../../interface';
import { ApiKeyField } from '../components/api-key-field';
import { requiredApiKeySchema } from '../components/api-key-schema';
import { SelectFormField } from '../components/labeled-select';
import { StandardSearchNodeForm } from '../components/standard-search-node-form';

export function useFamulorFormPartialSchema() {
  const { t } = useTranslate('flow');

  return useMemo(
    () => ({
      api_key: requiredApiKeySchema(t('apiKeyRequired')),
      operation: z.string().optional(),
      id: z.string().optional(),
      lead_id: z.string().optional(),
      assistant_id: z.string().optional(),
      to_number: z.string().optional(),
      search: z.string().optional(),
      top_n: z.coerce.number(),
      allow_write_actions: z.boolean().optional(),
    }),
    [t],
  );
}

type FamulorWidgetsProps = {
  // The standalone Canvas node cannot collect the lead write payloads, so it
  // hides those operations; the Agent tool form keeps them for the model.
  canvasNode?: boolean;
};

export function FamulorWidgets({ canvasNode = false }: FamulorWidgetsProps) {
  const { t } = useTranslate('flow');

  const operationOptions = useMemo(
    () =>
      Object.values(FamulorOperation)
        .filter((x) => !canvasNode || !FamulorAgentOnlyOperations.includes(x))
        .map((x) => ({
          value: x,
          label: x,
        })),
    [canvasNode],
  );

  return (
    <>
      <ApiKeyField placeholder="fam_..." required></ApiKeyField>
      <SelectFormField
        name="operation"
        label={t('famulorOperation')}
        tooltip={t('famulorOperationTip')}
        options={operationOptions}
      />
      <RAGFlowFormItem
        name="id"
        label={t('famulorId')}
        tooltip={t('famulorIdTip')}
      >
        <Input></Input>
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name="lead_id"
        label={t('famulorLeadId')}
        tooltip={t('famulorLeadIdTip')}
      >
        <Input></Input>
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name="assistant_id"
        label={t('famulorAssistantId')}
        tooltip={t('famulorAssistantIdTip')}
      >
        <Input></Input>
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name="to_number"
        label={t('famulorToNumber')}
        tooltip={t('famulorToNumberTip')}
      >
        <Input placeholder="+4930123456"></Input>
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name="search"
        label={t('famulorSearch')}
        tooltip={t('famulorSearchTip')}
      >
        <Input></Input>
      </RAGFlowFormItem>
      <TopNFormField max={200}></TopNFormField>
      <SwitchFormField
        name="allow_write_actions"
        label={t('famulorAllowWriteActions')}
        tooltip={t('famulorAllowWriteActionsTip')}
      ></SwitchFormField>
    </>
  );
}

function FamulorForm({ node }: INextOperatorForm) {
  const partialSchema = useFamulorFormPartialSchema();

  return (
    <StandardSearchNodeForm
      node={node}
      initialValues={initialFamulorValues}
      partialSchema={partialSchema}
      validateOnChange
      hideQuery
    >
      <FamulorWidgets canvasNode></FamulorWidgets>
    </StandardSearchNodeForm>
  );
}

export default memo(FamulorForm);

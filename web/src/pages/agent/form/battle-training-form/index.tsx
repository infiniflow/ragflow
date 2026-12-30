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

import { RAGFlowFormItem } from '@/components/ragflow-form';
import { TopNFormField } from '@/components/top-n-item';
import { Input } from '@/components/ui/input';
import { useTranslate } from '@/hooks/common-hooks';
import { memo, useMemo } from 'react';
import { z } from 'zod';
import {
  BattleTrainingOperation,
  initialBattleTrainingValues,
} from '../../constant';
import { INextOperatorForm } from '../../interface';
import { SelectFormField } from '../components/labeled-select';
import { StandardSearchNodeForm } from '../components/standard-search-node-form';

const BattleTrainingOperationLabelKeys: Record<
  BattleTrainingOperation,
  string
> = {
  [BattleTrainingOperation.Ladder]: 'battleTrainingOperationLadder',
  [BattleTrainingOperation.Bot]: 'battleTrainingOperationBot',
  [BattleTrainingOperation.Matches]: 'battleTrainingOperationMatches',
  [BattleTrainingOperation.Live]: 'battleTrainingOperationLive',
};

export const BattleTrainingFormPartialSchema = {
  operation: z.string().optional(),
  bot_name: z.string().optional(),
  top_n: z.coerce.number(),
};

export function BattleTrainingWidgets() {
  const { t } = useTranslate('flow');

  const operationOptions = useMemo(
    () =>
      Object.values(BattleTrainingOperation).map((x) => ({
        value: x,
        label: t(BattleTrainingOperationLabelKeys[x]),
      })),
    [t],
  );

  return (
    <>
      <SelectFormField
        name="operation"
        label={t('battleTrainingOperation')}
        tooltip={t('battleTrainingOperationTip')}
        options={operationOptions}
      />
      <RAGFlowFormItem
        name="bot_name"
        label={t('battleTrainingBotName')}
        tooltip={t('battleTrainingBotNameTip')}
      >
        <Input placeholder="bot-name" />
      </RAGFlowFormItem>
      <TopNFormField max={100}></TopNFormField>
    </>
  );
}

function BattleTrainingForm({ node }: INextOperatorForm) {
  return (
    <StandardSearchNodeForm
      node={node}
      initialValues={initialBattleTrainingValues}
      partialSchema={BattleTrainingFormPartialSchema}
      validateOnChange
    >
      <BattleTrainingWidgets></BattleTrainingWidgets>
    </StandardSearchNodeForm>
  );
}

export default memo(BattleTrainingForm);

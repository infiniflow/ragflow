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

'use client';

import { RAGFlowFormItem } from '@/components/ragflow-form';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { useTranslation } from 'react-i18next';

export function CreateDirectoryFormFields() {
  const { t } = useTranslation();

  return (
    <div className="space-y-4">
      <RAGFlowFormItem name="name" label={t('common.name')} required>
        <Input placeholder={t('common.pleaseInput')} autoComplete="off" />
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name="rule"
        label={t('knowledgeCompilation.directoryRule')}
      >
        <Textarea placeholder={t('common.pleaseInput')} />
      </RAGFlowFormItem>
    </div>
  );
}

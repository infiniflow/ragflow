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

import { ModelTreeSelect, ModelTypeMap } from '@/components/model-tree-select';
import { Spin } from '@/components/ui/spin';
import { useTranslate } from '@/hooks/common-hooks';
import { useCheckKbEmbedding } from '@/hooks/use-knowledge-request';
import { cn } from '@/lib/utils';
import { FieldValues } from 'react-hook-form';

export const EmbeddingSelect = ({
  isEdit,
  field,
  disabled = false,
  testId,
  resourceTenantId,
  accessUserId,
}: {
  isEdit: boolean;
  field: FieldValues;
  disabled?: boolean;
  testId?: string;
  resourceTenantId?: string;
  accessUserId?: string;
}) => {
  const { t } = useTranslate('knowledgeConfiguration');
  const { checkKbEmbedding, checking } = useCheckKbEmbedding();

  return (
    <div className="space-y-1.5">
      <ModelTreeSelect
        modelTypes={ModelTypeMap.embd_id}
        onChange={async (value) => {
          const oldValue = field.value;
          field.onChange(value);
          if (isEdit && disabled && value.trim()) {
            const res = await checkKbEmbedding(value);
            if (res?.code !== 0) {
              field.onChange(oldValue);
            }
          }
        }}
        resourceTenantId={resourceTenantId}
        accessUserId={accessUserId}
        disabled={(disabled && !isEdit) || checking}
        value={field.value}
        placeholder={t('embeddingModelPlaceholder')}
        testId={testId}
        className={cn({ 'opacity-60': checking })}
      />
      {checking && (
        <div className="flex items-center gap-2 text-sm text-text-secondary">
          <Spin size="small" />
          {t('checkingEmbedding')}
        </div>
      )}
    </div>
  );
};

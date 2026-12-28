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

import { AvatarNameDescription } from '@/components/avatar-name-description';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import PageRankFormField from '@/components/page-rank-form-field';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { LanguageTranslationMap } from '@/constants/common';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { showPermissionField } from '@/ee/constants/feature-flags';
import { useKnowledgeBaseContext } from '../contexts/knowledge-base-context';
import { EmbeddingModelItem } from './embedding-model-form-field';
import { PermissionFormField } from './permission-form-field';
import { ResourceGroupFormField } from '@/components/resource-group-form-field';

export function GeneralForm() {
  const { t } = useTranslation();
  const { knowledgeBase } = useKnowledgeBaseContext();
  const resourceTenantId = knowledgeBase?.tenant_id;
  const resourceGroupLocked = (knowledgeBase?.document_count ?? 0) > 0;

  const languageOptions = useMemo(() => {
    return Object.keys(LanguageTranslationMap).map((x) => ({
      label: x,
      value: x,
    }));
  }, []);

  return (
    <>
      <AvatarNameDescription
        avatarField="avatar"
        descriptionPlaceholder={t('knowledgeConfiguration.datasetDescription')}
      />
      <div className="items-center">
        <RAGFlowFormItem
          name="language"
          label={t('common.language')}
          horizontal={true}
        >
          <SelectWithSearch
            options={languageOptions}
            triggerClassName="w-full"
            testId="ds-settings-basic-language-select"
          ></SelectWithSearch>
        </RAGFlowFormItem>
      </div>
      {showPermissionField && <PermissionFormField></PermissionFormField>}
      <ResourceGroupFormField
        disabled={resourceGroupLocked}
      ></ResourceGroupFormField>
      <EmbeddingModelItem
        isEdit={true}
        resourceTenantId={resourceTenantId}
      ></EmbeddingModelItem>
      <PageRankFormField></PageRankFormField>
    </>
  );
}

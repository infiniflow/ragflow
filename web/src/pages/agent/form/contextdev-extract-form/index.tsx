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

import { memo, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { InitialContextDevExtractValues } from '../../constant/web-extract';
import { INextOperatorForm } from '../../interface';
import { ApiKeyField } from '../components/api-key-field';
import { requiredApiKeySchema } from '../components/api-key-schema';
import { UrlExtractForm } from '../components/url-extract-form';

export function useContextDevSchema() {
  const { t } = useTranslation();
  return useMemo(
    () => ({ api_key: requiredApiKeySchema(t('flow.apiKeyRequired')) }),
    [t],
  );
}

export function ContextDevKey() {
  const { t } = useTranslation();
  return <ApiKeyField required placeholder={t('flow.contextDevApiKeyTip')} />;
}

function ContextDevExtractForm({ node }: INextOperatorForm) {
  const partialSchema = useContextDevSchema();

  return (
    <UrlExtractForm
      node={node}
      initialValues={InitialContextDevExtractValues}
      partialSchema={partialSchema}
      urlLabelKey="contextDevExtractUrl"
    >
      <ContextDevKey />
    </UrlExtractForm>
  );
}

export default memo(ContextDevExtractForm);

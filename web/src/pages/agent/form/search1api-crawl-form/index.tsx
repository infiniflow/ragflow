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

import { useTranslate } from '@/hooks/common-hooks';
import { memo } from 'react';
import { z } from 'zod';
import { initialSearch1APICrawlValues } from '../../constant';
import { INextOperatorForm } from '../../interface';
import { ApiKeyField } from '../components/api-key-field';
import { UrlExtractForm } from '../components/url-extract-form';

const Search1APICrawlFormPartialSchema = { api_key: z.string() };

function Search1APICrawlForm({ node }: INextOperatorForm) {
  const { t } = useTranslate('flow');

  return (
    <UrlExtractForm
      node={node}
      initialValues={initialSearch1APICrawlValues}
      partialSchema={Search1APICrawlFormPartialSchema}
      urlLabelKey="search1APICrawlUrl"
    >
      <ApiKeyField placeholder={t('search1APIApiKeyTip')} />
    </UrlExtractForm>
  );
}

export default memo(Search1APICrawlForm);

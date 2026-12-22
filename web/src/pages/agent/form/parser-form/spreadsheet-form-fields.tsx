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

import { ParseDocumentType } from '@/components/layout-recognize-form-field';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { SpreadsheetExtensionFields } from '@/ee/components/spreadsheet-extension-fields';
import { useTranslation } from 'react-i18next';
import { useResourceTenantId } from '../../context';
import { TcadpFormFields } from './common-form-fields';
import { CommonProps } from './interface';
import { buildFieldNameWithPrefix } from './utils';

export function SpreadsheetFormFields({ prefix }: CommonProps) {
  const { t } = useTranslation();
  const resourceTenantId = useResourceTenantId();
  const parserMethodOptions = [
    { label: ParseDocumentType.DeepDOC, value: ParseDocumentType.DeepDOC },
    {
      label: ParseDocumentType.TCADPParser,
      value: ParseDocumentType.TCADPParser,
    },
  ];

  return (
    <>
      <RAGFlowFormItem
        name={buildFieldNameWithPrefix('parse_method', prefix)}
        label={t('flow.parserMethod')}
        className="space-y-0"
        labelClassName="pb-2"
      >
        <SelectWithSearch options={parserMethodOptions} />
      </RAGFlowFormItem>
      <TcadpFormFields prefix={prefix} />
      <SpreadsheetExtensionFields
        prefix={prefix}
        resourceTenantId={resourceTenantId}
      />
    </>
  );
}

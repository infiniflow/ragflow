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

import { ContainerSheet } from '@/components/container-sheet';
import { IDocumentInfo } from '@/interfaces/database/document';
import { formatFileSize } from '@/utils/common-util';
import { formatDate } from '@/utils/date';
import { useTranslation } from 'react-i18next';

const InfoFields = [
  'name',
  'size',
  'type',
  'create_time',
  'update_time',
] as const;

type InfoField = (typeof InfoFields)[number];

function formatInfoValue(field: InfoField, document: IDocumentInfo) {
  switch (field) {
    case 'size':
      return formatFileSize(document.size);
    case 'create_time':
      return formatDate(document.create_time);
    case 'update_time':
      return formatDate(document.update_time);
    default:
      return document[field];
  }
}

type DocumentInfoSheetProps = {
  document: IDocumentInfo;
  container: HTMLElement;
  onClose: () => void;
};

export function DocumentInfoSheet({
  document,
  container,
  onClose,
}: DocumentInfoSheetProps) {
  const { t } = useTranslation();

  return (
    <ContainerSheet
      open
      onClose={onClose}
      container={container}
      title={t('knowledgeDetails.info')}
    >
      <dl className="space-y-4">
        {InfoFields.map((key) => (
          <div key={key} className="flex gap-4 text-sm">
            <dt className="w-24 shrink-0 text-text-secondary">
              {t(`knowledgeDetails.infoFields.${key}`, {
                defaultValue: key,
              })}
            </dt>
            <dd className="min-w-0 flex-1 break-words text-text-primary">
              {formatInfoValue(key, document)}
            </dd>
          </div>
        ))}
      </dl>
    </ContainerSheet>
  );
}

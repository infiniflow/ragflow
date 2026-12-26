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

import { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

type ResourceMetadataItem = {
  key: string;
  content: ReactNode;
};

type ResourceMetadataProps = {
  createTime?: string;
  items?: ResourceMetadataItem[];
};

export function ResourceMetadata({
  createTime,
  items = [],
}: ResourceMetadataProps) {
  const { t } = useTranslation();

  if (!createTime && items.length === 0) {
    return null;
  }

  return (
    <div className="min-w-0 truncate text-xs italic text-text-secondary">
      {createTime && (
        <span className="mr-3">
          {t('common.createdAt')} {createTime}
        </span>
      )}
      {items.map((item) => (
        <span key={item.key} className="mr-3 last:mr-0">
          {item.content}
        </span>
      ))}
    </div>
  );
}

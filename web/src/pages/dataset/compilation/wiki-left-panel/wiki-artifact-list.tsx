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

import { Spin } from '@/components/ui/spin';
import { IArtifact } from '@/interfaces/database/dataset';
import { useTranslation } from 'react-i18next';

import { WikiArtifactListItem } from './wiki-list-item';

type WikiArtifactListProps = {
  artifacts: IArtifact[];
  selectedArtifact: IArtifact | null;
  loading: boolean;
  hasMore: boolean;
  onSelectArtifact: (artifact: IArtifact) => void;
};

export function WikiArtifactList({
  artifacts,
  selectedArtifact,
  loading,
  hasMore,
  onSelectArtifact,
}: WikiArtifactListProps) {
  const { t } = useTranslation();

  return (
    <>
      <ul className="space-y-1">
        {artifacts.map((item) => (
          <WikiArtifactListItem
            key={item.slug}
            item={item}
            isSelected={selectedArtifact?.slug === item.slug}
            onSelect={onSelectArtifact}
          />
        ))}
      </ul>
      {loading && (
        <div className="py-4 flex justify-center">
          <Spin size="small" />
        </div>
      )}
      {!loading && !hasMore && artifacts.length > 0 && (
        <div className="py-2 text-center text-sm text-text-secondary">
          {t('knowledgeList.noMoreData')}
        </div>
      )}
    </>
  );
}

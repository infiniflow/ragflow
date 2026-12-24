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

import message from '@/components/ui/message';
import { useSetModalState } from '@/hooks/common-hooks';
import { attachLocalFolderSource } from '@/hooks/use-local-source';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useCreateKnowledge } from '@/hooks/use-knowledge-request';
import { t } from 'i18next';
import { useCallback, useState } from 'react';
import type {
  CreatingDialogPayload,
  CreatingSource,
} from './dataset-creating-dialog';
export const useSearchKnowledge = () => {
  const [searchString, setSearchString] = useState<string>('');

  const handleInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    setSearchString(e.target.value);
  };
  return {
    searchString,
    handleInputChange,
  };
};

export const useSaveKnowledge = () => {
  const { visible, hideModal, showModal } = useSetModalState();
  const { loading, createKnowledge } = useCreateKnowledge();
  const { navigateToDataset } = useNavigatePage();

  const onCreateOk = useCallback(
    async (data: CreatingDialogPayload, source?: CreatingSource) => {
      const ret = await createKnowledge(data);

      if (ret?.code !== 0) {
        return;
      }
      const datasetId = ret.data.id;
      if (source?.path) {
        // The folder is attached after the dataset exists: the source is a
        // binding, not a dataset field. A failure here leaves an empty dataset
        // the user can still upload to or attach a folder later.
        try {
          await attachLocalFolderSource(datasetId, source.path);
        } catch (error) {
          // The dataset exists but has no source: say so instead of leaving an
          // empty dataset that looks like the folder produced nothing. Prefer
          // the backend's own message, which names the conflicting dataset or
          // the unreadable path.
          console.warn('attach local folder source failed', error);
          const detail =
            (error as { info?: { message?: string }; message?: string })?.info
              ?.message ||
            (error as { message?: string })?.message ||
            '';
          message.error(detail || t('knowledgeList.attachFolderFailed'));
        }
      }
      hideModal();
      navigateToDataset(datasetId)();
    },
    [createKnowledge, hideModal, navigateToDataset],
  );

  return {
    loading,
    onCreateOk,
    visible,
    hideModal,
    showModal,
  };
};

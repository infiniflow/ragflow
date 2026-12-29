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
import {
  attachLocalFolderSource,
  LocalSourceKeys,
} from '@/hooks/use-local-source';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import {
  KnowledgeApiAction,
  useCreateKnowledge,
} from '@/hooks/use-knowledge-request';
import kbService from '@/services/knowledge-service';
import { useQueryClient } from '@tanstack/react-query';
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
  const queryClient = useQueryClient();

  const onCreateOk = useCallback(
    async (data: CreatingDialogPayload, source?: CreatingSource) => {
      const ret = await createKnowledge(data);

      if (ret?.code !== 0) {
        return;
      }
      const datasetId = ret.data.id;
      if (source?.path) {
        try {
          await attachLocalFolderSource(datasetId, source.path, {
            recursive: source.recursive,
            import_mode: source.import_mode,
            ignore: source.ignore,
          });
        } catch (error) {
          // Compensating rollback so a failed attach never leaves an orphan
          // empty dataset behind, and keep the dialog open so the user can fix
          // the path/options and submit again.
          try {
            await kbService.rmKb({ ids: [datasetId] });
          } catch (rollbackError) {
            console.warn('rollback empty dataset failed', rollbackError);
          }
          await queryClient.invalidateQueries({
            queryKey: [KnowledgeApiAction.FetchKnowledgeList],
          });
          await queryClient.invalidateQueries({
            queryKey: LocalSourceKeys.detail(datasetId),
          });

          const detail =
            (error as { info?: { message?: string }; message?: string })?.info
              ?.message ||
            (error as { message?: string })?.message ||
            '';
          message.error(
            detail
              ? t('knowledgeList.localSource.attachRolledBack', {
                  reason: detail,
                })
              : t('knowledgeList.attachFolderFailed'),
          );
          return;
        }
      }
      hideModal();
      navigateToDataset(datasetId)();
    },
    [createKnowledge, hideModal, navigateToDataset, queryClient],
  );

  return {
    loading,
    onCreateOk,
    visible,
    hideModal,
    showModal,
  };
};

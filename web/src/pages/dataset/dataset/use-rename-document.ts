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

import { useSetModalState } from '@/hooks/common-hooks';
import { useSaveDocumentName } from '@/hooks/use-document-request';
import { IDocumentInfo } from '@/interfaces/database/document';
import { useCallback, useState } from 'react';

export const useRenameDocument = () => {
  const { saveName, loading } = useSaveDocumentName();
  const [record, setRecord] = useState<IDocumentInfo>();

  const {
    visible: renameVisible,
    hideModal: hideRenameModal,
    showModal: showRenameModal,
  } = useSetModalState();

  const onRenameOk = useCallback(
    async (name: string) => {
      if (record?.id && record?.dataset_id) {
        const ret = await saveName({
          documentId: record.id,
          name,
          kbId: record.dataset_id,
        });
        if (ret === 0) {
          hideRenameModal();
        }
      }
    },
    [record?.id, record?.dataset_id, saveName, hideRenameModal],
  );

  const handleShow = useCallback(
    (row: IDocumentInfo) => {
      setRecord(row);
      showRenameModal();
    },
    [showRenameModal],
  );

  return {
    renameLoading: loading,
    onRenameOk,
    renameVisible,
    hideRenameModal,
    showRenameModal: handleShow,
    initialName: record?.name,
  };
};

export type UseRenameDocumentShowType = Pick<
  ReturnType<typeof useRenameDocument>,
  'showRenameModal'
>;

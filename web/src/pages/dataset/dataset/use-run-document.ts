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

import { Modal } from '@/components/ui/modal/modal';
import { useSetModalState } from '@/hooks/common-hooks';
import { useRunDocument } from '@/hooks/use-document-request';
import { IDocumentInfo } from '@/interfaces/database/document';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { buildParserGapModalContent } from './parser-gap-content';
import { UseChangeDocumentParserShowType } from './use-change-document-parser';
import { useParserGapValidation } from './use-parser-gap-validation';
import { pickByGapKind } from './utils';

export const useHandleRunDocumentByIds = (
  id: string,
  showChangeParserModal: UseChangeDocumentParserShowType['showChangeParserModal'],
) => {
  const { t } = useTranslation();
  const { runDocumentByIds, loading } = useRunDocument();
  const [currentId, setCurrentId] = useState<string>('');
  const isLoading = loading && currentId !== '' && currentId === id;
  const { visible, showModal, hideModal } = useSetModalState();
  const { findDocumentParseGaps } = useParserGapValidation();

  const handleRunDocumentByIds = async (
    record: IDocumentInfo,
    isRunning: boolean,
    option?: { delete: boolean; apply_kb: boolean },
  ) => {
    if (isLoading) {
      return;
    }
    // Starting a parse requires the file type to be supported by the
    // Parser operator the document actually runs with; cancelling is
    // always allowed.
    if (!isRunning) {
      const gaps = findDocumentParseGaps([record]);
      if (gaps.length > 0) {
        hideModal();
        Modal.error({
          title: t('knowledgeDetails.parseBlockedTitle'),
          content: buildParserGapModalContent(t, gaps, {
            missingModel: 'knowledgeDetails.addModelToParseHint',
            unsupportedType: 'knowledgeDetails.reselectParserToParseHint',
          }),
          okText: t(
            pickByGapKind(gaps, {
              missingModel: 'knowledgeDetails.goAddModel',
              unsupportedType: 'knowledgeDetails.reselectParser',
            }),
          ),
          cancelText: t('common.cancel'),
          showCancel: true,
          closable: false,
          onOk: () => showChangeParserModal(record),
        });
        return;
      }
    }
    setCurrentId(record.id);
    try {
      await runDocumentByIds({
        documentIds: [record.id],
        run: isRunning ? 2 : 1,
        option,
      });
      setCurrentId('');
    } catch (error) {
      console.warn(error);
      setCurrentId('');
    }
    hideModal();
  };

  return {
    handleRunDocumentByIds,
    loading: isLoading,
    visible,
    showModal,
    hideModal,
  };
};

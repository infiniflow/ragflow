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

import { ConfirmDeleteDialog } from '@/components/confirm-delete-dialog';
import { DocumentPipelineDialog } from '@/components/document-pipeline-dialog';
import { ModelResourceAccessUserIdContext } from '@/hooks/use-llm-request';
import { IDocumentInfo } from '@/interfaces/database/document';
import { IChangeParserRequestBody } from '@/interfaces/request/document';
import { useTranslation } from 'react-i18next';
import { isDocumentProcessing } from './utils';

type ChangeParserDialogProps = {
  record: IDocumentInfo;
  onOk: (values: IChangeParserRequestBody) => Promise<void>;
  hideModal: () => void;
  loading: boolean;
  readOnly?: boolean;
};

// The document parser-change dialog edits the pipeline-shaped parser config.
export function ChangeParserDialog({
  record,
  onOk,
  hideModal,
  loading,
  readOnly = false,
}: ChangeParserDialogProps) {
  const documentOwnerUserId = record.user_id || null;

  return (
    <ModelResourceAccessUserIdContext.Provider value={documentOwnerUserId}>
      <DocumentPipelineDialog
        parserId={record.chunk_method}
        pipelineId={record.pipeline_id}
        pipelineVersionId={record.pipeline_version_id}
        parserConfig={record.parser_config}
        onOk={onOk}
        hideModal={hideModal}
        loading={loading}
        saveDisabled={isDocumentProcessing(record)}
        readOnly={readOnly}
      ></DocumentPipelineDialog>
    </ModelResourceAccessUserIdContext.Provider>
  );
}

// Shown after a parser-config save when the document already has chunks:
// confirm dropping them and re-parsing with the saved settings.
export function ReparseConfirmDialog({
  visible,
  loading = false,
  onOk,
  onCancel,
}: {
  visible: boolean;
  loading?: boolean;
  onOk: () => void | Promise<void>;
  onCancel: () => void;
}) {
  const { t } = useTranslation();
  return (
    <ConfirmDeleteDialog
      open={visible}
      confirmLoading={loading}
      title={t('knowledgeDetails.parseFile')}
      content={{ title: t('knowledgeDetails.parserConfigReparseTip') }}
      okButtonText={t('common.yes')}
      cancelButtonText={t('common.no')}
      onOk={onOk}
      onCancel={onCancel}
    ></ConfirmDeleteDialog>
  );
}

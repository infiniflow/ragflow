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

import { UploadFormSchemaType } from '@/components/file-upload-dialog';
import { Modal } from '@/components/ui/modal/modal';
import { useSetModalState } from '@/hooks/common-hooks';
import { canvasVersionListQuery } from '@/hooks/use-agent-request';
import {
  useRunDocument,
  useUploadDocument,
} from '@/hooks/use-document-request';
import { IDocumentInfo } from '@/interfaces/database/document';
import { getUnSupportedFilesCount } from '@/utils/document-util';
import { useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { buildUploadGapModalContent } from './parser-gap-content';
import { useParserGapValidation } from './use-parser-gap-validation';
import { hasUnsupportedTypeGap } from './utils';

export const useHandleUploadDocument = (pipelineId?: string) => {
  const { t } = useTranslation();
  const {
    visible: documentUploadVisible,
    hideModal: hideDocumentUploadModal,
    showModal: showDocumentUploadModal,
  } = useSetModalState();
  const { uploadDocument, loading } = useUploadDocument();
  const { runDocumentByIds } = useRunDocument();
  const { findParseGaps, findDocumentParseGaps } = useParserGapValidation();
  const queryClient = useQueryClient();

  // The dataset's version list only feeds the parse-on-creation warning, so
  // fetch it at submit time instead of on page entry — a dataset whose bound
  // pipeline was deleted should not raise the request (and the global error
  // notification) every time the file list opens. A fetch failure or an empty
  // list means the pipeline can no longer parse.
  const checkPipelineMissing = useCallback(async (): Promise<boolean> => {
    if (!pipelineId) return false;
    try {
      const versions = await queryClient.fetchQuery({
        ...canvasVersionListQuery(pipelineId),
        staleTime: 60_000,
      });
      return versions.length === 0;
    } catch {
      return true;
    }
  }, [pipelineId, queryClient]);

  const proceedUpload = useCallback(
    async ({
      fileList,
      parseOnCreation,
      tableColumnMode,
      tableColumnRoles,
    }: UploadFormSchemaType) => {
      // Build parser_config if column roles are configured
      let parserConfig: Record<string, any> | undefined;
      if (
        tableColumnMode === 'manual' &&
        tableColumnRoles &&
        Object.keys(tableColumnRoles).length > 0
      ) {
        parserConfig = {
          table_column_mode: 'manual',
          table_column_roles: tableColumnRoles,
        };
      }

      const ret = await uploadDocument(fileList as File[], parserConfig);

      // Check for success (code === 0) or partial success (code === 500 with some files)
      const isSuccess = ret?.code === 0;
      const isPartialSuccess = ret?.code === 500 && ret?.message;

      if (!isSuccess && !isPartialSuccess) {
        return;
      }

      // Auto-parse is decided from each uploaded document's own parser_config —
      // the config the backend resolved for it (an undeclared family is
      // reseeded with the pipeline that owns it, or with general). This is the
      // same validation the parse button applies, so files whose required model
      // is missing are uploaded but not auto-parsed.
      if (
        (isSuccess || isPartialSuccess) &&
        parseOnCreation &&
        (ret.data?.length ?? 0) > 0
      ) {
        const runnableDocuments = (ret.data as IDocumentInfo[]).filter(
          (doc) => findDocumentParseGaps([doc]).length === 0,
        );
        if (runnableDocuments.length > 0) {
          runDocumentByIds({
            documentIds: runnableDocuments.map((x) => x.id),
            run: 1,
          });
        }
      }

      if (isSuccess) {
        hideDocumentUploadModal();
        return 0;
      }

      // For partial success (code 500), check if any files were uploaded
      const count = getUnSupportedFilesCount(ret?.message);
      if (count !== fileList.length) {
        hideDocumentUploadModal();
        return 0;
      }

      return ret?.code;
    },
    [
      uploadDocument,
      runDocumentByIds,
      findDocumentParseGaps,
      hideDocumentUploadModal,
    ],
  );

  const validateGapsAndUpload = useCallback(
    async (values: UploadFormSchemaType) => {
      const names = values.fileList.map((file) =>
        file instanceof File ? file.name : file.file.name,
      );
      const gaps = findParseGaps(names);
      if (gaps.length > 0) {
        Modal.warning({
          title: t(
            hasUnsupportedTypeGap(gaps)
              ? 'knowledgeDetails.uploadUnsupportedTypesTitle'
              : 'knowledgeDetails.uploadMissingModelsTitle',
          ),
          content: buildUploadGapModalContent(t, gaps, {
            missingModel: 'knowledgeDetails.addModelAfterUploadHint',
            autoSwitch: 'knowledgeDetails.reselectParserAfterUploadHint',
            manualSwitch: 'knowledgeDetails.manualSwitchAfterUploadHint',
            mixedSwitch: 'knowledgeDetails.mixedSwitchAfterUploadHint',
          }),
          okText: t('knowledgeDetails.continueUpload'),
          cancelText: t('common.cancel'),
          closable: false,
          onOk: () => {
            proceedUpload(values);
          },
        });
        return;
      }

      return proceedUpload(values);
    },
    [findParseGaps, proceedUpload, t],
  );

  const onDocumentUploadOk = useCallback(
    async (values: UploadFormSchemaType) => {
      if (values.fileList.length === 0) {
        return;
      }

      // The configured pipeline can no longer parse, so parse-on-creation
      // would silently do nothing. Confirm first; on "Continue upload" the
      // parsing is dropped. The gap check still runs because the backend
      // reseeds parser configs at upload regardless.
      if (values.parseOnCreation && (await checkPipelineMissing())) {
        Modal.warning({
          title: t('knowledgeDetails.uploadPipelineDeletedTitle'),
          content: t('knowledgeDetails.uploadPipelineDeletedContent'),
          okText: t('knowledgeDetails.continueUpload'),
          cancelText: t('common.cancel'),
          closable: false,
          onOk: () => {
            validateGapsAndUpload({ ...values, parseOnCreation: false });
          },
        });
        return;
      }

      return validateGapsAndUpload(values);
    },
    [checkPipelineMissing, validateGapsAndUpload, t],
  );

  return {
    documentUploadLoading: loading,
    onDocumentUploadOk,
    documentUploadVisible,
    hideDocumentUploadModal,
    showDocumentUploadModal,
  };
};

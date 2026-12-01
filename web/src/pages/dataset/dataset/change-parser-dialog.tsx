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
  onOk,
  onCancel,
}: {
  visible: boolean;
  onOk: () => void | Promise<void>;
  onCancel: () => void;
}) {
  const { t } = useTranslation();
  return (
    <ConfirmDeleteDialog
      open={visible}
      title={t('knowledgeDetails.parseFile')}
      content={{ title: t('knowledgeDetails.parserConfigReparseTip') }}
      okButtonText={t('common.yes')}
      cancelButtonText={t('common.no')}
      onOk={onOk}
      onCancel={onCancel}
    ></ConfirmDeleteDialog>
  );
}

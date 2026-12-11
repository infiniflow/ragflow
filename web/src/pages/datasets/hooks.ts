import { ParseType } from '@/constants/knowledge';
import message from '@/components/ui/message';
import { useSetModalState } from '@/hooks/common-hooks';
import { attachLocalFolderSource } from '@/hooks/use-local-source';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useCreateKnowledge } from '@/hooks/use-knowledge-request';
import { t } from 'i18next';
import { useCallback, useState } from 'react';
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

export interface Iknowledge {
  name: string;
  embedding_model?: string;
  chunk_method?: string;
  parse_type?: ParseType;
  pipeline_id?: string | null;
  language?: string;
  [key: string]: any;
}
export const useSaveKnowledge = () => {
  const { visible: visible, hideModal, showModal } = useSetModalState();
  const { loading, createKnowledge } = useCreateKnowledge();
  const { navigateToDataset } = useNavigatePage();

  const onCreateOk = useCallback(
    async (data: Iknowledge, source?: { path: string }) => {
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

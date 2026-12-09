import { useUpdateMemory } from '@/pages/memories/hooks';
import { IMemory, IMemoryAppDetailProps } from '@/pages/memories/interface';
import { omit } from 'lodash';
import { useCallback, useState } from 'react';

export const useUpdateMemoryConfig = () => {
  const { updateMemory } = useUpdateMemory();
  const [loading, setLoading] = useState(false);
  const onMemoryRenameOk = useCallback(
    async (data: IMemory) => {
      setLoading(true);
      if (data?.id) {
        try {
          // memory_type is part of the payload: it selects which built-in
          // pipeline extracts this memory, and the backend re-renders the
          // stored system prompt when the selection changes. raw is added by
          // the backend, so the form sends only the extraction pipelines.
          const params = omit(data, ['id']);
          await updateMemory({
            id: data.id,
            ...params,
          } as unknown as IMemoryAppDetailProps);
          // if (res && res.data.code === 0) {
          //   message.success(t('message.update_success'));
          // } else {
          //   message.error(t('message.update_fail'));
          // }
        } catch (e) {
          console.error('error', e);
        }
      }
      setLoading(false);
    },
    [updateMemory],
  );
  return { onMemoryRenameOk, loading };
};

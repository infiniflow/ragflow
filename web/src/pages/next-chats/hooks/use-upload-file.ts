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

import { FileUploadProps } from '@/components/file-upload';
import {
  useGetChatSearchParams,
  useUploadAndParseFile,
} from '@/hooks/use-chat-request';
import { UploadResponseDataType } from '@/interfaces/database/chat';
import { useCallback, useState } from 'react';
import { useChatUrlParams } from './use-chat-url';
import { useSetConversation } from './use-set-conversation';

export function useUploadFile() {
  const { uploadAndParseFile, loading, cancel } = useUploadAndParseFile();
  const [currentFiles, setCurrentFiles] = useState<UploadResponseDataType[]>(
    [],
  );
  const [fileMap, setFileMap] = useState<Map<File, UploadResponseDataType>>(
    new Map(),
  );
  const { setConversation } = useSetConversation();
  const { conversationId, isNew } = useGetChatSearchParams();
  const { setConversationBoth } = useChatUrlParams();

  type FileUploadParameters = Parameters<
    NonNullable<FileUploadProps['onUpload']>
  >;

  const handleUploadFile = useCallback(
    async (
      files: FileUploadParameters[0],
      options: FileUploadParameters[1],
      conversationId?: string,
    ) => {
      if (Array.isArray(files) && files.length) {
        for (const file of files) {
          const ret = await uploadAndParseFile({
            file,
            options,
            conversationId,
          });
          if (ret?.code === 0) {
            const data = ret.data;
            setCurrentFiles((list) => [...list, data]);
            setFileMap((map) => {
              map.set(file, data);
              return map;
            });
          }
        }
      }
    },
    [uploadAndParseFile],
  );

  const createConversationBeforeUploadFile: NonNullable<
    FileUploadProps['onUpload']
  > = useCallback(
    async (files, options) => {
      if (
        (conversationId === '' || isNew === 'true') &&
        Array.isArray(files) &&
        files.length
      ) {
        const data = await setConversation(files[0].name);
        if (data?.code === 0) {
          const backendConvId = data.data.id;
          setConversationBoth(backendConvId, '');
          handleUploadFile(files, options, backendConvId);
        }
      } else {
        handleUploadFile(files, options);
      }
    },
    [
      conversationId,
      handleUploadFile,
      isNew,
      setConversation,
      setConversationBoth,
    ],
  );

  const clearFiles = useCallback(() => {
    setCurrentFiles([]);
    setFileMap(new Map());
  }, []);

  const removeFile = useCallback(
    (file: File) => {
      if (loading) {
        cancel();
        return;
      }
      const id = fileMap.get(file);
      if (id) {
        setCurrentFiles((list) => list.filter((item) => item !== id));
      }
    },
    [cancel, fileMap, loading],
  );

  return {
    handleUploadFile: createConversationBeforeUploadFile,
    files: currentFiles,
    isUploading: loading,
    removeFile,
    clearFiles: clearFiles,
  };
}

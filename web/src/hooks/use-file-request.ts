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
import { ListDeletionKey } from '@/constants/list-deletion';
import { PaginationProps } from '@/interfaces/antd-compat';
import {
  IFetchFileListResult,
  IFile,
  IFolder,
} from '@/interfaces/database/file-manager';
import {
  ConnectFileToKnowledgeMode,
  IConnectRequestBody,
} from '@/interfaces/request/file-manager';
import fileManagerService from '@/services/file-manager-service';
import api from '@/utils/api';
import { downloadFileFromBlob } from '@/utils/file-util';
import { markListItemsDeleted } from '@/utils/list-deletion-util';
import request from '@/utils/request';
import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query';
import { useDebounce } from 'ahooks';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router';
import {
  useGetPaginationWithRouter,
  useHandleSearchChange,
} from './logic-hooks';
import { useSetPaginationParams } from './route-hook';

export const enum FileApiAction {
  UploadFile = 'uploadFile',
  FetchFileList = 'fetchFileList',
  MoveFile = 'moveFile',
  CreateFolder = 'createFolder',
  FetchParentFolderList = 'fetchParentFolderList',
  DeleteFile = 'deleteFile',
  DownloadFile = 'downloadFile',
  RenameFile = 'renameFile',
  ConnectFileToKnowledge = 'connectFileToKnowledge',
  FetchPureFileList = 'fetchPureFileList',
}

export const useGetFolderId = () => {
  const [searchParams] = useSearchParams();
  const id = searchParams.get('folderId') as string;

  return id ?? '';
};

export const useUploadFile = () => {
  const { setPaginationParams } = useSetPaginationParams();
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [FileApiAction.UploadFile],
    mutationFn: async (params: { fileList: File[]; parentId: string }) => {
      const fileList = params.fileList;
      const pathList = params.fileList.map(
        (file) => (file as any).webkitRelativePath,
      );
      const formData = new FormData();
      formData.append('parent_id', params.parentId);
      fileList.forEach((file: any, index: number) => {
        // Explicitly set filename to file.name (base name) to prevent the
        // browser from using webkitRelativePath (e.g. "folder/file.txt")
        // which would cause the backend to create an extra folder.
        formData.append('file', file, file.name);
        formData.append('path', pathList[index]);
      });
      try {
        // Return the full response (code + message + detail) so the caller
        // can dispatch the upgrade modal for billing codes 2000-2007. The
        // global request interceptor already shows the modal for 2000-2005,
        // but returning the full payload keeps the page-level handler
        // consistent with the dataset upload flow.
        const ret = await fileManagerService.uploadFile(formData);
        if (ret?.data.code === 0) {
          message.success(t('message.uploaded'));
          setPaginationParams(1);
          queryClient.invalidateQueries({
            queryKey: [FileApiAction.FetchFileList],
          });
        }
        return ret?.data;
      } catch {
        return undefined;
      }
    },
  });

  return { data, loading, uploadFile: mutateAsync };
};

export interface IMoveFileBody {
  src_file_ids: string[];
  dest_file_id?: string;
  new_name?: string;
}

export const useMoveFile = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [FileApiAction.MoveFile],
    mutationFn: async (params: IMoveFileBody) => {
      const { data } = await fileManagerService.moveFile(params);
      if (data.code === 0) {
        message.success(t('message.operated'));
        queryClient.invalidateQueries({
          queryKey: [FileApiAction.FetchFileList],
        });
      }
      return data.code;
    },
  });

  return { data, loading, moveFile: mutateAsync };
};

export const useCreateFolder = () => {
  const { setPaginationParams } = useSetPaginationParams();
  const queryClient = useQueryClient();
  const { t } = useTranslation();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [FileApiAction.CreateFolder],
    mutationFn: async (params: { parentId: string; name: string }) => {
      const { data } = await fileManagerService.createFolder({
        name: params.name,
        parent_id: params.parentId,
        type: 'folder',
      });
      if (data.code === 0) {
        message.success(t('message.created'));
        setPaginationParams(1);
        queryClient.invalidateQueries({
          queryKey: [FileApiAction.FetchFileList],
        });
      }
      return data.code;
    },
  });

  return { data, loading, createFolder: mutateAsync };
};

export const useFetchParentFolderList = () => {
  const id = useGetFolderId();
  const { data } = useQuery<IFolder[]>({
    queryKey: [FileApiAction.FetchParentFolderList, id],
    initialData: [],
    enabled: !!id,
    queryFn: async () => {
      const { data } = await fileManagerService.getAllParentFolder(
        {},
        `${id}/ancestors`,
      );

      return data?.data?.parent_folders?.toReversed() ?? [];
    },
  });

  return data;
};

export interface IListResult {
  searchString: string;
  handleInputChange: React.ChangeEventHandler<HTMLInputElement>;
  pagination: PaginationProps;
  setPagination: (pagination: { page: number; pageSize: number }) => void;
  loading: boolean;
}

export const useFetchFileList = () => {
  const { searchString, setSearchString, handleInputChange } =
    useHandleSearchChange();
  const { pagination, setPagination } = useGetPaginationWithRouter();
  const id = useGetFolderId();
  const debouncedSearchString = useDebounce(searchString, { wait: 500 });

  const { data, isFetching: loading } = useQuery<IFetchFileListResult>({
    queryKey: [
      FileApiAction.FetchFileList,
      {
        id,
        debouncedSearchString,
        ...pagination,
      },
    ],
    initialData: { files: [], parent_folder: {} as IFolder, total: 0 },
    gcTime: 0,
    queryFn: async () => {
      const { data } = await fileManagerService.listFile({
        parent_id: id,
        keywords: debouncedSearchString,
        page_size: pagination.pageSize,
        page: pagination.current,
      });

      // The requested folder was removed (e.g. by moving an ancestor into
      // another folder, which recreates the subtree under new IDs). Surface
      // it as an empty result flagged for redirect instead of an error, so
      // React Query does not retry a folder that will never come back.
      if (data?.code === 404) {
        return {
          files: [],
          parent_folder: {} as IFolder,
          total: 0,
          folderNotFound: true,
        };
      }

      return data?.data;
    },
  });

  const onInputChange: React.ChangeEventHandler<HTMLInputElement> = useCallback(
    (e) => {
      setPagination({ page: 1 });
      handleInputChange(e);
    },
    [handleInputChange, setPagination],
  );

  return {
    ...data,
    searchString,
    setSearchString,
    handleInputChange: onInputChange,
    pagination: { ...pagination, total: data?.total },
    setPagination,
    loading,
    folderNotFound: data?.folderNotFound === true,
  };
};

export const useDeleteFile = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [FileApiAction.DeleteFile],
    mutationFn: async (params: { fileIds: string[]; parentId: string }) => {
      try {
        const { data } = await fileManagerService.removeFile({
          ids: params.fileIds,
        });
        if (data.code === 0) {
          message.success(t('message.deleted'));
          markListItemsDeleted(ListDeletionKey.FileList);
        }
        queryClient.invalidateQueries({
          queryKey: [FileApiAction.FetchFileList],
        });
        return data.code;
      } catch {
        // Swallow request failures so callers awaiting the mutation never
        // produce an unhandled rejection; a failed delete simply returns no
        // code and the selection state stays untouched.
        return;
      }
    },
  });

  return { data, loading, deleteFile: mutateAsync };
};

export const useDownloadFile = () => {
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [FileApiAction.DownloadFile],
    mutationFn: async (params: { id: string; filename?: string }) => {
      const response = await fileManagerService.getFile({}, params.id);
      const blob = new Blob([response.data], { type: response.data.type });
      downloadFileFromBlob(blob, params.filename);
    },
  });
  return { data, loading, downloadFile: mutateAsync };
};

export const useRenameFile = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [FileApiAction.RenameFile],
    mutationFn: async (params: { fileId: string; name: string }) => {
      const { data } = await fileManagerService.moveFile({
        src_file_ids: [params.fileId],
        new_name: params.name,
      });
      if (data.code === 0) {
        message.success(t('message.renamed'));
        queryClient.invalidateQueries({
          queryKey: [FileApiAction.FetchFileList],
        });
      }
      return data.code;
    },
  });

  return { data, loading, renameFile: mutateAsync };
};

const LinkedDatasetsPollIntervalMs = 500;
const LinkedDatasetsPollMaxAttempts = 6;

// Returns true when every affected file row on the current page matches the
// requested link: the selected datasets are present and, in 'replace' mode, no
// other dataset is left behind — otherwise clearing the selection (empty kbIds)
// would look done on the stale row. Rows that are not on the current page, or
// folder rows (which never carry kbs_info), cannot be verified and are treated
// as done.
const areDatasetsLinked = (
  queryClient: QueryClient,
  fileIds: string[],
  kbIds: string[],
  mode: ConnectFileToKnowledgeMode,
) => {
  const cached = queryClient.getQueriesData<IFetchFileListResult>({
    queryKey: [FileApiAction.FetchFileList],
  })[0]?.[1] ?? { files: [] };
  const verifiableFiles = (cached.files ?? []).filter(
    (file) => fileIds.includes(file.id) && file.type !== 'folder',
  );
  if (verifiableFiles.length === 0) return true;
  return verifiableFiles.every((file) => {
    const linkedIds = (file.kbs_info ?? []).map((kb) => kb.kb_id);
    return (
      kbIds.every((kbId) => linkedIds.includes(kbId)) &&
      (mode === 'add' || linkedIds.length === kbIds.length)
    );
  });
};

// Both backends respond to link-to-datasets before the file↔dataset mappings
// are written (the conversion runs in the background), so the refetch right
// after success can still see stale kbs_info. Poll until the change shows up in
// the list data; give up after a bounded window.
const waitUntilDatasetsLinked = async (
  queryClient: QueryClient,
  fileIds: string[],
  kbIds: string[],
  mode: ConnectFileToKnowledgeMode,
) => {
  for (let attempt = 0; attempt < LinkedDatasetsPollMaxAttempts; attempt++) {
    if (areDatasetsLinked(queryClient, fileIds, kbIds, mode)) return;
    await new Promise((resolve) =>
      setTimeout(resolve, LinkedDatasetsPollIntervalMs),
    );
    await queryClient.refetchQueries({
      queryKey: [FileApiAction.FetchFileList],
    });
  }
};

export const useConnectToKnowledge = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [FileApiAction.ConnectFileToKnowledge],
    mutationFn: async (
      params: IConnectRequestBody & {
        mode: ConnectFileToKnowledgeMode;
        kbsInfo: IFile['kbs_info'];
      },
    ) => {
      const { data } = await request.post(api.connectFileToKnowledge, {
        data: { fileIds: params.fileIds, kbIds: params.kbIds },
        params: { mode: params.mode },
      });
      if (data.code === 0) {
        message.success(t('message.operated'));
        await queryClient.invalidateQueries({
          queryKey: [FileApiAction.FetchFileList],
        });
        await waitUntilDatasetsLinked(
          queryClient,
          params.fileIds,
          params.kbIds,
          params.mode,
        );
      }
      return data.code;
    },
  });

  return { data, loading, connectFileToKnowledge: mutateAsync };
};

export const useFetchPureFileList = () => {
  const { mutateAsync, isPending: loading } = useMutation({
    mutationKey: [FileApiAction.FetchPureFileList],
    gcTime: 0,

    mutationFn: async ({
      parentId,
      accessUserId,
    }: {
      parentId: string;
      accessUserId?: string | null;
    }) => {
      const { data } = await fileManagerService.listFile({
        parent_id: parentId,
        page_size: 100,
        page: 1,
        ...(accessUserId ? { access_user_id: accessUserId } : {}),
      });

      return data;
    },
  });

  return { loading, fetchList: mutateAsync };
};

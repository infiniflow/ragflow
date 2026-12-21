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
import { ResponseType } from '@/interfaces/database/base';
import {
  IExportedMcpServers,
  IMcpServer,
  IMcpServerListResponse,
  IMCPTool,
} from '@/interfaces/database/mcp';
import {
  IImportMcpServersRequestBody,
  ITestMcpRequestBody,
} from '@/interfaces/request/mcp';
import i18n from '@/locales/config';
import mcpServerService, {
  listMcpServers,
} from '@/services/mcp-server-service';
import { markListItemsDeleted } from '@/utils/list-deletion-util';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useDebounce } from 'ahooks';
import {
  useGetPaginationWithRouter,
  useHandleSearchChange,
} from './logic-hooks';

export const enum McpApiAction {
  ListMcpServer = 'listMcpServer',
  GetMcpServer = 'getMcpServer',
  CreateMcpServer = 'createMcpServer',
  UpdateMcpServer = 'updateMcpServer',
  DeleteMcpServer = 'deleteMcpServer',
  ImportMcpServer = 'importMcpServer',
  ExportMcpServer = 'exportMcpServer',
  ListMcpServerTools = 'listMcpServerTools',
  TestMcpServerTool = 'testMcpServerTool',
  TestMcpServer = 'testMcpServer',
}

export const McpKeys = {
  all: () => [McpApiAction.ListMcpServer] as const,
  scoped: (
    debouncedSearchString: string,
    tenantId: string | undefined,
    accessUserId: string | undefined,
    pagination: { current: number; pageSize: number },
    paginated = true,
  ) =>
    [
      ...McpKeys.all(),
      {
        debouncedSearchString,
        tenantId,
        accessUserId,
        ...pagination,
        paginated,
      },
    ] as const,
};

export const useListMcpServer = (
  tenantId?: string,
  enabled = true,
  accessUserId?: string,
  paginated = true,
) => {
  const { searchString, setSearchString, handleInputChange } =
    useHandleSearchChange();
  const { pagination, setPagination } = useGetPaginationWithRouter();
  const requestPagination = paginated
    ? pagination
    : { current: 1, pageSize: 100 };
  const debouncedSearchString = useDebounce(searchString, { wait: 500 });

  const { data, isFetching: loading } = useQuery<IMcpServerListResponse>({
    queryKey: McpKeys.scoped(
      debouncedSearchString,
      tenantId,
      accessUserId,
      requestPagination,
      paginated,
    ),
    initialData: { total: 0, mcp_servers: [] },
    gcTime: 0,
    enabled,
    queryFn: async ({ signal }) => {
      const servers: IMcpServer[] = [];
      let page = requestPagination.current;
      let total = Number.POSITIVE_INFINITY;
      while (servers.length < total) {
        signal.throwIfAborted();
        const { data } = await listMcpServers({
          keywords: debouncedSearchString,
          page_size: requestPagination.pageSize,
          page,
          ...(tenantId ? { tenant_id: tenantId } : {}),
          ...(accessUserId ? { access_user_id: accessUserId } : {}),
        });
        const result: IMcpServerListResponse | undefined = data?.data;
        if (!result) {
          throw new Error('Failed to load MCP servers');
        }
        if (paginated) {
          return result;
        }
        servers.push(...result.mcp_servers);
        total = result.total;
        if (result.mcp_servers.length === 0) {
          break;
        }
        page += 1;
      }
      return { total, mcp_servers: servers };
    },
  });

  return {
    data,
    loading,
    handleInputChange,
    setPagination,
    searchString,
    setSearchString,
    pagination: { ...pagination, total: data?.total },
  };
};

export const useGetMcpServer = (id: string) => {
  const { data, isFetching: loading } = useQuery<IMcpServer>({
    queryKey: [McpApiAction.GetMcpServer, id],
    initialData: {} as IMcpServer,
    gcTime: 0,
    enabled: !!id,
    queryFn: async () => {
      const { data } = await mcpServerService.get({ mcp_id: id });
      return data?.data ?? {};
    },
  });

  return { data, loading, id };
};

export const useCreateMcpServer = () => {
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [McpApiAction.CreateMcpServer],
    mutationFn: async (params: Record<string, any>) => {
      const { data = {} } = await mcpServerService.create(params);
      if (data.code === 0) {
        message.success(i18n.t(`message.created`));

        queryClient.invalidateQueries({
          queryKey: McpKeys.all(),
        });
      }
      return data.code;
    },
  });

  return { data, loading, createMcpServer: mutateAsync };
};

export const useUpdateMcpServer = () => {
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [McpApiAction.UpdateMcpServer],
    mutationFn: async (params: Record<string, any>) => {
      const { data = {} } = await mcpServerService.update(params);
      if (data.code === 0) {
        message.success(i18n.t(`message.updated`));

        queryClient.invalidateQueries({
          queryKey: McpKeys.all(),
        });
      }
      return data.code;
    },
  });

  return { data, loading, updateMcpServer: mutateAsync };
};

export const useDeleteMcpServer = () => {
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [McpApiAction.DeleteMcpServer],
    mutationFn: async (ids: string[]) => {
      const results = await Promise.all(
        ids.map((id) => mcpServerService.delete({ mcp_id: id })),
      );
      const failed = results.find(({ data = {} }) => data.code !== 0);
      const data = failed?.data ?? { code: 0 };
      if (!failed) {
        message.success(i18n.t(`message.deleted`));

        queryClient.invalidateQueries({
          queryKey: McpKeys.all(),
        });
        markListItemsDeleted(ListDeletionKey.McpServerList);
      }
      return data;
    },
  });

  return { data, loading, deleteMcpServer: mutateAsync };
};

export const useImportMcpServer = () => {
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [McpApiAction.ImportMcpServer],
    mutationFn: async (params: IImportMcpServersRequestBody) => {
      const { data = {} } = await mcpServerService.import(params);
      if (data.code === 0) {
        message.success(i18n.t(`message.operated`));

        queryClient.invalidateQueries({
          queryKey: McpKeys.all(),
        });
      }
      return data;
    },
  });

  return { data, loading, importMcpServer: mutateAsync };
};

export const useExportMcpServer = () => {
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation<ResponseType<IExportedMcpServers>, Error, string[]>({
    mutationKey: [McpApiAction.ExportMcpServer],
    mutationFn: async (ids) => {
      const results = await Promise.all(
        ids.map((id) => mcpServerService.export({ mcp_id: id })),
      );
      const failed = results.find(({ data = {} }) => data.code !== 0);
      const data = (failed?.data ?? {
        code: 0,
        data: results.reduce<IExportedMcpServers>(
          (acc, result) => ({
            mcpServers: {
              ...acc.mcpServers,
              ...(result.data?.data?.mcpServers ?? {}),
            },
          }),
          { mcpServers: {} },
        ),
      }) as ResponseType<IExportedMcpServers>;
      if (!failed) {
        message.success(i18n.t(`message.operated`));
      }
      return data;
    },
  });

  return { data, loading, exportMcpServer: mutateAsync };
};

export const useTestMcpServer = () => {
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation<ResponseType<IMCPTool[]>, Error, ITestMcpRequestBody>({
    mutationKey: [McpApiAction.TestMcpServer],
    mutationFn: async (params) => {
      const { data } = await mcpServerService.test(params);

      return data;
    },
  });

  return { data, loading, testMcpServer: mutateAsync };
};

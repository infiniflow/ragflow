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

import { useHandleFilterSubmit } from '@/components/list-filter-bar/use-handle-filter-submit';
import { getPermissionListParams } from '@/ee/hooks/permission-list-params';
import message from '@/components/ui/message';
import { isDatasetId } from '@/utils/dataset-util';
import { markListItemsDeleted } from '@/utils/list-deletion-util';
import { ParseType } from '@/constants/knowledge';
import { ListDeletionKey } from '@/constants/list-deletion';
import { ResponsePostType, ResponseType } from '@/interfaces/database/base';
import {
  IArtifact,
  IArtifactGraph,
  IArtifactPage,
  IArtifactTopic,
  IDataset,
  IDatasetFilter,
  IDatasetListResult,
  IKnowledgeGraph,
  INextTestingResult,
  IRenameTag,
  ITestingResult,
} from '@/interfaces/database/dataset';
import { type IStructureGraphResponse } from '@/interfaces/database/document-structure';
import {
  IFetchArtifactGraphRequestParams,
  ITestRetrievalRequestBody,
  IUpdateArtifactPageRequestParams,
} from '@/interfaces/request/knowledge';
import i18n from '@/locales/config';
import kbService, {
  checkEmbedding,
  clearWiki,
  deleteKnowledgeGraph,
  getArtifactGraph,
  getArtifactPage,
  getArtifactsStructure,
  getCompilationPresence,
  getKbDetail,
  getKnowledgeGraph,
  listArtifactTopics,
  listArtifacts,
  datasetFilter,
  listDataset,
  listDatasetByIds,
  listTag,
  removeTag,
  renameTag,
  updateArtifactPage,
  updateKb,
} from '@/services/knowledge-service';
import {
  keepPreviousData,
  useInfiniteQuery,
  useIsMutating,
  useMutation,
  useMutationState,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useDebounce } from 'ahooks';
import { omit } from 'lodash';
import { useCallback, useContext, useMemo, useState } from 'react';
import { ModelResourceAccessUserIdContext } from './use-llm-request';
import { useParams, useSearchParams } from 'react-router';
import {
  useGetPaginationWithRouter,
  useHandleSearchChange,
} from './logic-hooks';
import {
  isPipelineParserConfig,
  normalizeParserConfig,
} from './parser-config-utils';
import { useSetPaginationParams } from './route-hook';

export const enum KnowledgeApiAction {
  FetchKnowledgeListByPage = 'fetchKnowledgeListByPage',
  FetchDatasetFilter = 'fetchDatasetFilter',
  CreateKnowledge = 'createKnowledge',
  DeleteKnowledge = 'deleteKnowledge',
  SaveKnowledge = 'saveKnowledge',
  FetchKnowledgeDetail = 'fetchKnowledgeDetail',
  FetchDatasetPipelineConfiguration = 'fetchDatasetPipelineConfiguration',
  FetchKnowledgeGraph = 'fetchKnowledgeGraph',
  FetchArtifactList = 'fetchArtifactList',
  FetchArtifactTopicList = 'fetchArtifactTopicList',
  FetchArtifactPage = 'fetchArtifactPage',
  FetchArtifactGraph = 'fetchArtifactGraph',
  UpdateArtifactPage = 'updateArtifactPage',
  FetchMetadata = 'fetchMetadata',
  FetchMetadataFieldTypes = 'fetchMetadataFieldTypes',
  FetchKnowledgeList = 'fetchKnowledgeList',
  RemoveKnowledgeGraph = 'removeKnowledgeGraph',
  ClearWiki = 'clearWiki',
  FetchDatasetStructure = 'fetchDatasetStructure',
  DeleteDatasetStructure = 'deleteDatasetStructure',
  FetchCompilationPresence = 'fetchCompilationPresence',
  FetchArtifactAlteration = 'fetchArtifactAlteration',
  RunArtifactIndex = 'runArtifactIndex',
  CheckKbEmbedding = 'checkKbEmbedding',
}

export const useKnowledgeBaseId = (): string => {
  const { id } = useParams();

  return (id as string) || '';
};

export const useCheckKbEmbedding = () => {
  const knowledgeBaseId = useKnowledgeBaseId();

  const { mutateAsync, isPending } = useMutation({
    mutationKey: [KnowledgeApiAction.CheckKbEmbedding],
    mutationFn: async (embedId: string) => {
      const { data } = await checkEmbedding(knowledgeBaseId || '', {
        embd_id: embedId,
      });
      return data;
    },
  });

  return { checkKbEmbedding: mutateAsync, checking: isPending };
};

export const useTestRetrieval = () => {
  const knowledgeBaseId = useKnowledgeBaseId();
  const [values, setValues] = useState<ITestRetrievalRequestBody>();
  const { filterValue, setFilterValue } = useHandleFilterSubmit();

  const queryParams = useMemo(() => {
    return {
      ...values,
      kb_id: values?.kb_id || knowledgeBaseId,
      page: 1,
      document_ids: filterValue.doc_ids,
      highlight: true,
      include_knowledge_compilation: false,
    };
  }, [filterValue, knowledgeBaseId, values]);

  const mutation = useMutation<INextTestingResult, Error, typeof queryParams>({
    mutationFn: async (params) => {
      const { data } = await kbService.retrievalTest(params);
      const result = data?.data ?? {};
      return { ...result, isRuned: true };
    },
  });

  const refetch = useCallback(() => {
    if (queryParams.question) {
      const newParams = { ...queryParams, page: 1 };
      mutation.mutate(newParams);
    }
  }, [mutation, queryParams]);

  const handleFilterSubmit = useCallback(
    (value: { doc_ids?: string[] }) => {
      setFilterValue(value);
      if (mutation.data && queryParams.question) {
        const newParams = {
          ...queryParams,
          document_ids: value.doc_ids ?? [],
          page: 1,
        };
        mutation.mutate(newParams);
      }
    },
    [mutation, queryParams, setFilterValue],
  );

  const data = useMemo(
    () =>
      mutation.data ?? {
        chunks: [],
        doc_aggs: [],
        total: 0,
        isRuned: false,
      },
    [mutation.data],
  );

  return {
    data,
    loading: mutation.isPending,
    setValues,
    refetch,
    handleFilterSubmit,
    filterValue,
  };
};

export const useFetchNextKnowledgeListByPage = () => {
  const { searchString, setSearchString, handleInputChange } =
    useHandleSearchChange();
  const { pagination, setPagination } = useGetPaginationWithRouter();
  const debouncedSearchString = useDebounce(searchString, { wait: 500 });
  const { filterValue, setFilterValue, handleFilterSubmit } =
    useHandleFilterSubmit();
  const extraListParams = getPermissionListParams(filterValue);

  const { data, isFetching: loading } = useQuery<IDatasetListResult>({
    queryKey: [
      KnowledgeApiAction.FetchKnowledgeListByPage,
      {
        debouncedSearchString,
        ...pagination,
        filterValue,
      },
    ],
    placeholderData: (previousData) => previousData ?? { kbs: [], total: 0 },
    gcTime: 0,
    queryFn: async () => {
      const params = {
        page_size: pagination.pageSize,
        page: pagination.current,
        keywords: debouncedSearchString,
        owner_ids: filterValue.owner as string[],
        ...extraListParams,
      };
      const { data } = await listDataset(params);

      return { kbs: data?.data, total: data?.total };
    },
  });

  const onInputChange: React.ChangeEventHandler<HTMLInputElement> = useCallback(
    (e) => {
      // setPagination({ page: 1 }); // TODO: This results in repeated requests
      handleInputChange(e);
    },
    [handleInputChange],
  );

  return {
    ...data,
    searchString,
    setSearchString,
    handleInputChange: onInputChange,
    pagination: { ...pagination, total: data?.total },
    setPagination,
    loading,
    filterValue,
    setFilterValue,
    handleFilterSubmit,
  };
};

export const useGetDatasetFilter = (): { filter: IDatasetFilter } => {
  const { data } = useQuery({
    queryKey: [KnowledgeApiAction.FetchDatasetFilter],
    queryFn: async () => {
      const { data } = await datasetFilter();
      if (data.code === 0) {
        return data.data;
      }
    },
  });

  return {
    filter: data?.filter || {
      owner: [],
    },
  };
};

export const useCreateKnowledge = () => {
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [KnowledgeApiAction.CreateKnowledge],
    mutationFn: async (params: {
      id?: string;
      name: string;
      embedding_model?: string;
      chunk_method?: string;
      parse_type?: ParseType;
      pipeline_id?: string | null;
      language?: string;
      [key: string]: any;
    }) => {
      const { data = {} } = await kbService.createKb(params);
      if (data.code === 0) {
        message.success(
          i18n.t(`message.${params?.id ? 'modified' : 'created'}`),
        );
        queryClient.invalidateQueries({
          queryKey: [KnowledgeApiAction.FetchKnowledgeList],
        });
      }
      return data;
    },
  });

  return { data, loading, createKnowledge: mutateAsync };
};

export const useDeleteKnowledge = () => {
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [KnowledgeApiAction.DeleteKnowledge],
    mutationFn: async (id: string) => {
      const { data } = await kbService.rmKb({ ids: [id] });
      if (data.code === 0) {
        message.success(i18n.t(`message.deleted`));
        queryClient.invalidateQueries({
          queryKey: [KnowledgeApiAction.FetchKnowledgeListByPage],
        });
        queryClient.invalidateQueries({
          queryKey: [KnowledgeApiAction.FetchDatasetFilter],
        });
        markListItemsDeleted(ListDeletionKey.KnowledgeList);
      }
      return data?.data ?? [];
    },
  });

  return { data, loading, deleteKnowledge: mutateAsync };
};

export const DatasetPipelineConfigurationKeys = {
  detail: (knowledgeBaseId: string | null | undefined) =>
    [
      KnowledgeApiAction.FetchDatasetPipelineConfiguration,
      knowledgeBaseId,
    ] as const,
};

export const useUpdateKnowledge = (shouldFetchList = false) => {
  const knowledgeBaseId = useKnowledgeBaseId();
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [KnowledgeApiAction.SaveKnowledge],
    mutationFn: async (params: {
      kb_id?: string;
      name?: string;
      embedding_model?: string;
      chunk_method?: string;
      pipeline_id?: string | null;
      avatar?: string | null;
      description?: string;
      permission?: string;
      pagerank?: number;
      parser_config?: Record<string, any>;
      [key: string]: any;
    }) => {
      const kbId = params?.kb_id || knowledgeBaseId;
      const {
        embedding_model,
        chunk_method,
        pipeline_id,
        avatar,
        description,
        permission,
        pagerank,
        parser_config,
        ...additionalFields
      } = params;
      const requestBody: Record<string, any> = {
        name,
        embedding_model,
        chunk_method,
        pipeline_id,
        avatar,
        description,
        permission,
        pagerank,
        parser_config: isPipelineParserConfig(parser_config)
          ? parser_config
          : normalizeParserConfig(parser_config),
        ...omit(additionalFields, ['kb_id']),
      };

      const { data = {} } = await updateKb(kbId, requestBody);
      if (data.code === 0) {
        message.success(i18n.t(`message.updated`));
        queryClient.invalidateQueries({
          queryKey: DatasetPipelineConfigurationKeys.detail(kbId),
        });
        if (shouldFetchList) {
          queryClient.invalidateQueries({
            queryKey: [KnowledgeApiAction.FetchKnowledgeListByPage],
          });
        } else {
          queryClient.invalidateQueries({ queryKey: ['fetchKnowledgeDetail'] });
        }
      }
      return data;
    },
  });

  return { data, loading, saveKnowledgeConfiguration: mutateAsync };
};

export const useFetchKnowledgeBaseConfiguration = (props?: {
  isEdit?: boolean;
}) => {
  const { isEdit = true } = props || { isEdit: true };
  const { id } = useParams();
  const [searchParams] = useSearchParams();
  const knowledgeBaseId = searchParams.get('id') || id;

  const { data, isFetching: loading } = useQuery<IDataset>({
    queryKey: [KnowledgeApiAction.FetchKnowledgeDetail, knowledgeBaseId],
    initialData: {} as IDataset,
    gcTime: 0,
    enabled: !!knowledgeBaseId && isEdit,
    queryFn: async () => {
      const { data } = await getKbDetail(knowledgeBaseId || '');
      return data?.data ?? {};
    },
  });

  return { data, loading };
};

export const useFetchDatasetPipelineConfiguration = (props?: {
  isEdit?: boolean;
}) => {
  const { isEdit = true } = props || { isEdit: true };
  const { id } = useParams();
  const [searchParams] = useSearchParams();
  const knowledgeBaseId = searchParams.get('id') || id;

  const { data, isFetching: loading } = useQuery<IDataset>({
    queryKey: DatasetPipelineConfigurationKeys.detail(knowledgeBaseId),
    initialData: {} as IDataset,
    gcTime: 0,
    enabled: !!knowledgeBaseId && isEdit,
    queryFn: async () => {
      const { data } = await getKbDetail(knowledgeBaseId || '');
      return data?.data ?? {};
    },
  });

  return { data, loading };
};

export const ArtifactKeys = {
  list: (
    datasetId: string,
    keywords: string,
    topic?: string,
    pageType?: string,
  ) =>
    [
      KnowledgeApiAction.FetchArtifactList,
      datasetId,
      keywords,
      topic,
      pageType,
    ] as const,
  listByDataset: (datasetId: string) =>
    [KnowledgeApiAction.FetchArtifactList, datasetId] as const,
  detail: (datasetId: string, pageType: string, slug: string) =>
    [KnowledgeApiAction.FetchArtifactPage, datasetId, pageType, slug] as const,
};

export const ArtifactTopicKeys = {
  list: (datasetId: string, keywords: string) =>
    [KnowledgeApiAction.FetchArtifactTopicList, datasetId, keywords] as const,
  listByDataset: (datasetId: string) =>
    [KnowledgeApiAction.FetchArtifactTopicList, datasetId] as const,
};

type UseFetchArtifactListOptions = {
  keywords?: string;
  topic?: string;
  pageType?: string;
  enabled?: boolean;
};

export const useFetchArtifactList = (
  options: UseFetchArtifactListOptions = {},
) => {
  const { keywords = '', topic, pageType, enabled = true } = options;
  const knowledgeBaseId = useKnowledgeBaseId();

  const { data, fetchNextPage, hasNextPage, isFetching, isFetchingNextPage } =
    useInfiniteQuery<{
      artifacts: IArtifact[];
      total: number;
    }>({
      queryKey: ArtifactKeys.list(knowledgeBaseId, keywords, topic, pageType),
      enabled: !!knowledgeBaseId && enabled && !!topic,
      gcTime: 0,
      initialPageParam: 1,
      queryFn: async ({ pageParam }) => {
        const page = pageParam as number;
        const { data } = await listArtifacts(knowledgeBaseId, {
          page,
          page_size: 30,
          keywords,
          topic,
          page_type: pageType,
        });

        const responseData = data?.data;

        return {
          artifacts: responseData?.items ?? [],
          total: responseData?.total ?? 0,
        };
      },
      getNextPageParam: (lastPage, allPages) => {
        const loadedCount = allPages.reduce(
          (sum, page) => sum + page.artifacts.length,
          0,
        );
        return loadedCount < lastPage.total ? allPages.length + 1 : undefined;
      },
    });

  const artifacts = useMemo(
    () => data?.pages.flatMap((page) => page.artifacts) ?? [],
    [data],
  );

  const loading = isFetching || isFetchingNextPage;

  const handleScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      const { scrollTop, scrollHeight, clientHeight } = e.currentTarget;
      const threshold = 50;
      if (
        scrollHeight - scrollTop - clientHeight <= threshold &&
        hasNextPage &&
        !isFetchingNextPage
      ) {
        fetchNextPage();
      }
    },
    [fetchNextPage, hasNextPage, isFetchingNextPage],
  );

  return {
    artifacts,
    loading,
    handleScroll,
    hasMore: !!hasNextPage,
  };
};

type UseFetchArtifactTopicListOptions = {
  keywords?: string;
  enabled?: boolean;
};

export const useFetchArtifactTopicList = (
  options: UseFetchArtifactTopicListOptions = {},
) => {
  const { keywords = '', enabled = true } = options;
  const knowledgeBaseId = useKnowledgeBaseId();

  const { data, fetchNextPage, hasNextPage, isFetching, isFetchingNextPage } =
    useInfiniteQuery<{
      topics: IArtifactTopic[];
      total: number;
    }>({
      queryKey: ArtifactTopicKeys.list(knowledgeBaseId, keywords),
      enabled: !!knowledgeBaseId && enabled,
      gcTime: 0,
      initialPageParam: 1,
      queryFn: async ({ pageParam }) => {
        const page = pageParam as number;
        const { data } = await listArtifactTopics(knowledgeBaseId, {
          page,
          page_size: 30,
          keywords,
        });

        const responseData = data?.data;

        return {
          topics: responseData?.items ?? [],
          total: responseData?.total ?? 0,
        };
      },
      getNextPageParam: (lastPage, allPages) => {
        const loadedCount = allPages.reduce(
          (sum, page) => sum + page.topics.length,
          0,
        );
        return loadedCount < lastPage.total ? allPages.length + 1 : undefined;
      },
    });

  const topics = useMemo(
    () => data?.pages.flatMap((page) => page.topics) ?? [],
    [data],
  );

  const loading = isFetching || isFetchingNextPage;

  const handleScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      const { scrollTop, scrollHeight, clientHeight } = e.currentTarget;
      const threshold = 50;
      if (
        scrollHeight - scrollTop - clientHeight <= threshold &&
        hasNextPage &&
        !isFetchingNextPage
      ) {
        fetchNextPage();
      }
    },
    [fetchNextPage, hasNextPage, isFetchingNextPage],
  );

  return {
    topics,
    loading,
    handleScroll,
    hasMore: !!hasNextPage,
  };
};

export function useFetchArtifactPage(
  artifact: IArtifact | null,
  enabled = true,
) {
  const knowledgeBaseId = useKnowledgeBaseId();
  const pageType = artifact?.page_type ?? '';
  const slug = artifact?.slug ?? '';

  const { data, isFetching: loading } = useQuery<IArtifactPage | null>({
    queryKey: ArtifactKeys.detail(knowledgeBaseId, pageType, slug),
    enabled: !!knowledgeBaseId && !!artifact && !!pageType && !!slug && enabled,
    queryFn: async () => {
      const { data } = await getArtifactPage(knowledgeBaseId, pageType, slug);
      return data?.data ?? null;
    },
  });

  return { data, loading };
}

export const useUpdateArtifactPage = () => {
  const knowledgeBaseId = useKnowledgeBaseId();
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation<
    ResponseType<IArtifactPage>,
    Error,
    IUpdateArtifactPageRequestParams
  >({
    mutationKey: [KnowledgeApiAction.UpdateArtifactPage],
    mutationFn: async (params) => {
      const { data = {} } = await updateArtifactPage(
        knowledgeBaseId,
        params.pageType,
        params.slug,
        params.body,
      );
      if (data.code === 0) {
        message.success(i18n.t(`message.updated`));
        const detailKey = ArtifactKeys.detail(
          knowledgeBaseId,
          params.pageType,
          params.slug,
        );
        if (data.data) {
          queryClient.setQueryData(detailKey, data.data);
        }
        await queryClient.invalidateQueries({ queryKey: detailKey });
      }
      return data;
    },
  });

  return { data, loading, updateArtifactPage: mutateAsync };
};

export function useFetchKnowledgeGraph() {
  const knowledgeBaseId = useKnowledgeBaseId();

  const { data, isFetching: loading } = useQuery<IKnowledgeGraph>({
    queryKey: [KnowledgeApiAction.FetchKnowledgeGraph, knowledgeBaseId],
    initialData: { graph: {}, mind_map: {} } as IKnowledgeGraph,
    enabled: !!knowledgeBaseId,
    gcTime: 0,
    queryFn: async () => {
      const { data } = await getKnowledgeGraph(knowledgeBaseId);
      return data?.data;
    },
  });

  return { data, loading };
}

export const artifactGraphKeys = {
  graph: (datasetId: string, params?: IFetchArtifactGraphRequestParams) =>
    [
      KnowledgeApiAction.FetchArtifactGraph,
      datasetId,
      params?.node,
      params?.keywords,
      params?.top_n,
    ] as const,
};

export function useFetchArtifactGraph(
  params?: IFetchArtifactGraphRequestParams,
  options?: { enabled?: boolean },
) {
  const knowledgeBaseId = useKnowledgeBaseId();

  const { data, isFetching: loading } = useQuery<IArtifactGraph>({
    queryKey: artifactGraphKeys.graph(knowledgeBaseId, params),
    initialData: { entities: [], relations: [] } as IArtifactGraph,
    placeholderData: keepPreviousData,
    enabled: !!knowledgeBaseId && (options?.enabled ?? true),
    gcTime: 0,
    queryFn: async () => {
      const { data } = await getArtifactGraph(knowledgeBaseId, params);
      return data?.data ?? { entities: [], relations: [] };
    },
  });

  return { data, loading };
}

export const CompilationPresenceKeys = {
  dataset: (datasetId: string) =>
    [KnowledgeApiAction.FetchCompilationPresence, datasetId] as const,
};

export const DatasetStructureKeys = {
  all: (datasetId: string) =>
    [KnowledgeApiAction.FetchDatasetStructure, datasetId] as const,
  kind: (datasetId: string, kind: string) =>
    [KnowledgeApiAction.FetchDatasetStructure, datasetId, kind] as const,
  kindWithKeywords: (datasetId: string, kind: string, keywords: string) =>
    [
      KnowledgeApiAction.FetchDatasetStructure,
      datasetId,
      kind,
      keywords,
    ] as const,
};

export function useFetchDatasetStructureGraph(kind: string, keywords?: string) {
  const knowledgeBaseId = useKnowledgeBaseId();
  const enabled = !!knowledgeBaseId && !!kind;
  const trimmedKeywords = keywords?.trim();

  const { data, isFetching: loading } =
    useQuery<IStructureGraphResponse | null>({
      queryKey: trimmedKeywords
        ? DatasetStructureKeys.kindWithKeywords(
            knowledgeBaseId,
            kind,
            trimmedKeywords,
          )
        : DatasetStructureKeys.kind(knowledgeBaseId, kind),
      initialData: null,
      enabled,
      gcTime: 0,
      placeholderData: keepPreviousData,
      queryFn: async () => {
        const { data } = await getArtifactsStructure(
          knowledgeBaseId,
          kind,
          trimmedKeywords,
        );
        return (data?.data as IStructureGraphResponse | null) ?? null;
      },
    });

  return { data, loading };
}

// useCompilationPresence reports which artifacts views hold readable compiled
// data. The view-mode dots are purely informative, so a failed probe leaves the
// map empty instead of surfacing an error.
export function useCompilationPresence(): Record<string, boolean> {
  const knowledgeBaseId = useKnowledgeBaseId();
  const { data } = useQuery<Record<string, boolean>>({
    queryKey: CompilationPresenceKeys.dataset(knowledgeBaseId),
    enabled: !!knowledgeBaseId,
    gcTime: 0,
    retry: false,
    queryFn: async () => {
      const { data } = await getCompilationPresence(knowledgeBaseId);
      return (data?.data as Record<string, boolean> | undefined) ?? {};
    },
  });
  return data ?? {};
}

export function useFetchKnowledgeMetadata(kbIds: string[] = []) {
  const { data, isFetching: loading } = useQuery<
    Record<string, Record<string, string[]>>
  >({
    queryKey: [KnowledgeApiAction.FetchMetadata, kbIds],
    initialData: {},
    enabled: kbIds.length > 0,
    gcTime: 0,
    queryFn: async () => {
      const { data } = await kbService.getMeta({
        dataset_ids: kbIds.join(','),
      });
      return data?.data ?? {};
    },
  });

  return { data, loading };
}

export type MetadataValueType = 'string' | 'number' | 'time' | 'list';

export type MetadataFieldTypeEntry = {
  /**
   * The field's effective type. A field that holds a list anywhere is reported
   * as `list`, so this alone decides the operators.
   */
  type?: string;
};

const metadataValueTypes: MetadataValueType[] = [
  'string',
  'number',
  'time',
  'list',
];

const normalizeMetadataValueType = (
  type?: string,
): MetadataValueType | undefined =>
  metadataValueTypes.find((x) => x === type?.toLowerCase());

/**
 * Merges per-dataset field type summaries into one field -> type map. `type` is
 * already the effective type, so across datasets a list wins and the first
 * scalar is kept, which keeps the answer stable across request order.
 */
export function mergeMetadataFieldTypes(
  summaries: Array<Record<string, MetadataFieldTypeEntry> | undefined>,
): Record<string, MetadataValueType> {
  // A null prototype, not {}: a field may be named "constructor" or
  // "__proto__", and an ordinary object answers those from Object.prototype -
  // the key would never be recorded and the lookup would hand an inherited
  // member to the filter instead of a type.
  const merged = Object.create(null) as Record<string, MetadataValueType>;
  summaries.forEach((summary) => {
    Object.entries(summary ?? {}).forEach(([key, entry]) => {
      if (!entry) {
        return;
      }
      const type = normalizeMetadataValueType(entry.type);
      if (!type) {
        return;
      }
      if (type === 'list') {
        merged[key] = 'list';
        return;
      }
      if (merged[key] === undefined) {
        merged[key] = type;
      }
    });
  });
  return merged;
}

/**
 * Fetches the value type of every metadata field the selected datasets declare
 * or already recorded. The retrieval filter uses it to offer only the operators
 * the field's type supports; an unlisted field is unknown and gets every one.
 */
export function useFetchKnowledgeMetadataFieldTypes(kbIds: string[] = []) {
  const sortedKbIds = useMemo(() => [...kbIds].sort(), [kbIds]);
  const { data, isFetching: loading } = useQuery<
    Record<string, MetadataFieldTypeEntry>
  >({
    queryKey: [KnowledgeApiAction.FetchMetadataFieldTypes, sortedKbIds],
    initialData: {},
    enabled: sortedKbIds.length > 0,
    gcTime: 0,
    queryFn: async () => {
      const { data } = await kbService.getMetaFieldTypes({
        dataset_ids: sortedKbIds.join(','),
      });
      return data?.data ?? {};
    },
  });

  const fieldTypes = useMemo(() => mergeMetadataFieldTypes([data]), [data]);

  return { data: fieldTypes, loading };
}

export function useFetchKnowledgeMetadataKeys(kbIds: string[] = []) {
  const sortedKbIds = useMemo(() => [...kbIds].sort(), [kbIds]);
  const { data: metadata, loading } = useFetchKnowledgeMetadata(sortedKbIds);
  const data = useMemo(() => Object.keys(metadata), [metadata]);

  return { data, loading };
}

export const useRemoveKnowledgeGraph = () => {
  const knowledgeBaseId = useKnowledgeBaseId();

  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [KnowledgeApiAction.RemoveKnowledgeGraph],
    mutationFn: async () => {
      const { data } = await deleteKnowledgeGraph(knowledgeBaseId);
      if (data.code === 0) {
        message.success(i18n.t(`message.deleted`));
        queryClient.invalidateQueries({
          queryKey: [KnowledgeApiAction.FetchKnowledgeGraph],
        });
      }
      return data?.code;
    },
  });

  return { data, loading, removeKnowledgeGraph: mutateAsync };
};

export const useClearWiki = () => {
  const knowledgeBaseId = useKnowledgeBaseId();
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [KnowledgeApiAction.ClearWiki],
    mutationFn: async () => {
      const { data } = await clearWiki(knowledgeBaseId);
      if (data?.code === 0) {
        message.success(i18n.t('message.deleted'));
        queryClient.invalidateQueries({
          queryKey: ArtifactKeys.listByDataset(knowledgeBaseId),
        });
        queryClient.invalidateQueries({
          queryKey: ArtifactTopicKeys.listByDataset(knowledgeBaseId),
        });
        queryClient.invalidateQueries({
          queryKey: artifactGraphKeys.graph(knowledgeBaseId),
        });
        queryClient.invalidateQueries({
          queryKey: CompilationPresenceKeys.dataset(knowledgeBaseId),
        });
      }
      return data;
    },
  });

  return { data, loading, clearWiki: mutateAsync };
};

export const useRunArtifactIndex = () => {
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [KnowledgeApiAction.RunArtifactIndex],
    mutationFn: async () => {
      // Wiki compilation is auto-driven by the scheduler; there is no
      // legacy RunIndex endpoint. Reject instead of reporting success so a
      // wiki update can't be mistaken for a real re-merge (the UI hides/
      // disables the update control).
      throw new Error(i18n.t('message.compileNotSupported'));
    },
  });

  return { data, loading, runArtifactIndex: mutateAsync };
};

const KNOWLEDGE_LIST_PAGE_SIZE = 10;

export const KnowledgeListKeys = {
  list: (
    shouldFilterListWithoutDocument: boolean,
    keywords: string,
    pageSize: number,
    ownerIDs?: string[],
    accessUserID?: string,
  ) =>
    [
      KnowledgeApiAction.FetchKnowledgeList,
      shouldFilterListWithoutDocument,
      keywords,
      pageSize,
      ownerIDs,
      accessUserID,
    ] as const,
  byIds: (ids: string[], accessUserID?: string) =>
    [
      KnowledgeApiAction.FetchKnowledgeList,
      'byIds',
      ids,
      accessUserID,
    ] as const,
};

export const useFetchKnowledgeList = (
  shouldFilterListWithoutDocument: boolean = false,
  keywords = '',
  pageSize: number = KNOWLEDGE_LIST_PAGE_SIZE,
  ownerIDs?: string[],
  accessUserID?: string | null,
): {
  list: IDataset[];
  loading: boolean;
  fetchNextPage: () => void;
  hasNextPage: boolean;
  isFetchingNextPage: boolean;
  handleScroll: (e: React.UIEvent<HTMLDivElement>) => void;
} => {
  const contextAccessUserID = useContext(ModelResourceAccessUserIdContext);
  const waitingForAccessUser =
    accessUserID === null ||
    (accessUserID === undefined && contextAccessUserID === null);
  const resourceAccessUserID =
    accessUserID === undefined
      ? (contextAccessUserID ?? undefined)
      : (accessUserID ?? undefined);
  const { data, fetchNextPage, hasNextPage, isFetching, isFetchingNextPage } =
    useInfiniteQuery<{ items: IDataset[]; total: number }>({
      queryKey: KnowledgeListKeys.list(
        shouldFilterListWithoutDocument,
        keywords,
        pageSize,
        ownerIDs,
        resourceAccessUserID,
      ),
      enabled: !waitingForAccessUser,
      gcTime: 0,
      initialPageParam: 1,
      queryFn: async ({ pageParam }) => {
        const page = pageParam as number;
        const { data } = await listDataset({
          page,
          page_size: pageSize,
          ...(keywords ? { keywords } : {}),
          ...(ownerIDs?.length ? { owner_ids: ownerIDs } : {}),
          ...(resourceAccessUserID
            ? { access_user_id: resourceAccessUserID }
            : {}),
        });
        return {
          items: (data?.data ?? []) as IDataset[],
          total: data?.total ?? 0,
        };
      },
      getNextPageParam: (lastPage, allPages) => {
        const loaded = allPages.reduce(
          (total, page) => total + page.items.length,
          0,
        );
        return loaded < lastPage.total ? allPages.length + 1 : undefined;
      },
    });

  const list = useMemo(() => {
    const all = data?.pages.flatMap((page) => page.items) ?? [];
    return shouldFilterListWithoutDocument
      ? all.filter((x) => x.chunk_count > 0)
      : all;
  }, [data, shouldFilterListWithoutDocument]);

  const handleScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      const { scrollTop, scrollHeight, clientHeight } = e.currentTarget;
      const threshold = 50;
      if (
        scrollHeight - scrollTop - clientHeight <= threshold &&
        hasNextPage &&
        !isFetchingNextPage
      ) {
        fetchNextPage();
      }
    },
    [fetchNextPage, hasNextPage, isFetchingNextPage],
  );

  return {
    list,
    loading: isFetching,
    fetchNextPage,
    hasNextPage,
    isFetchingNextPage,
    handleScroll,
  };
};

/**
 * Fetch datasets by a set of IDs. Used to resolve already-selected datasets
 * that are not present in the first page of the paginated list, e.g. to echo
 * their names in a form field. For staleness checks see `useStaleDatasetIds`.
 *
 * Callers may pass values mixed with variable references (agent forms let
 * users pick variables alongside datasets); those are not resolvable ids and
 * are dropped before the request is built.
 */
export const useFetchDatasetsByIds = (
  ids: string[],
  accessUserID?: string | null,
) => {
  const contextAccessUserId = useContext(ModelResourceAccessUserIdContext);
  const waitingForAccessUser =
    accessUserID === null ||
    (accessUserID === undefined && contextAccessUserId === null);
  const resourceAccessUserID =
    accessUserID === undefined
      ? (contextAccessUserId ?? undefined)
      : (accessUserID ?? undefined);
  const sortedIds = useMemo(
    () => Array.from(new Set(ids.filter(isDatasetId))).sort(),
    [ids],
  );
  const { data, isFetching: loading } = useQuery<IDataset[]>({
    queryKey: KnowledgeListKeys.byIds(sortedIds, resourceAccessUserID),
    enabled: sortedIds.length > 0 && !waitingForAccessUser,
    gcTime: 0,
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[3] === resourceAccessUserID
        ? previousData
        : undefined,
    queryFn: async () => {
      const { data } = await listDatasetByIds(sortedIds, resourceAccessUserID);
      return (data?.data ?? []) as IDataset[];
    },
  });

  return { data, loading };
};

/**
 * Resolve which of the given persisted dataset ids have gone stale — the
 * dataset no longer exists or has been emptied of chunks. The set stays
 * empty while the lookup is in flight so consumers can hold off validation
 * until it settles; `settled` flips true once the lookup has finished.
 */
export const useStaleDatasetIds = (
  datasetIds?: string[],
  accessUserID?: string | null,
) => {
  // Variable references (e.g. `sys.query`) never resolve to datasets, so
  // exclude them up front instead of letting them fall out of the lookup
  // below and get misreported as stale.
  const persistedIds = useMemo(
    () => (datasetIds ?? []).filter(isDatasetId),
    [datasetIds],
  );
  const { data: datasets, loading } = useFetchDatasetsByIds(
    persistedIds,
    accessUserID,
  );

  const staleDatasetIds = useMemo(() => {
    if (loading) {
      return new Set<string>();
    }
    const usableIds = new Set(
      (datasets ?? []).filter((x) => x.chunk_count > 0).map((x) => x.id),
    );
    return new Set(persistedIds.filter((id) => !usableIds.has(id)));
  }, [datasets, loading, persistedIds]);

  return { staleDatasetIds, settled: !loading };
};

//#region tags
export const useRenameTag = () => {
  const knowledgeBaseId = useKnowledgeBaseId();

  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: ['renameTag'],
    mutationFn: async (params: IRenameTag) => {
      const { data } = await renameTag(knowledgeBaseId, params);
      if (data.code === 0) {
        message.success(i18n.t(`message.modified`));
        queryClient.invalidateQueries({
          queryKey: ['fetchTagList'],
        });
      }
      return data?.data ?? [];
    },
  });

  return { data, loading, renameTag: mutateAsync };
};

export const useTagIsRenaming = () => {
  return useIsMutating({ mutationKey: ['renameTag'] }) > 0;
};

export const useFetchTagListByKnowledgeIds = () => {
  const [knowledgeIds, setKnowledgeIds] = useState<string[]>([]);

  const { data, isFetching: loading } = useQuery<Array<[string, number]>>({
    queryKey: ['fetchTagListByKnowledgeIds', knowledgeIds],
    enabled: knowledgeIds.length > 0,
    initialData: [],
    gcTime: 0, // https://tanstack.com/query/latest/docs/framework/react/guides/caching?from=reactQueryV3
    queryFn: async () => {
      const { data } = await kbService.listTagByKnowledgeIds({
        dataset_ids: knowledgeIds.join(','),
      });
      const list = (data?.data || []) as Array<
        [string, number] | { value?: string; count?: number }
      >;
      return list.flatMap((tag): Array<[string, number]> => {
        if (Array.isArray(tag)) {
          return [tag];
        }
        return tag.value ? [[tag.value, tag.count ?? 0]] : [];
      });
    },
  });

  return { list: data, loading, setKnowledgeIds };
};

export const useFetchTagList = () => {
  const knowledgeBaseId = useKnowledgeBaseId();

  const { data, isFetching: loading } = useQuery<Array<[string, number]>>({
    queryKey: ['fetchTagList'],
    initialData: [],
    gcTime: 0, // https://tanstack.com/query/latest/docs/framework/react/guides/caching?from=reactQueryV3
    queryFn: async () => {
      const { data } = await listTag(knowledgeBaseId);
      const list = data?.data || [];
      return list;
    },
  });

  return { list: data, loading };
};

export const useDeleteTag = () => {
  const knowledgeBaseId = useKnowledgeBaseId();

  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: ['deleteTag'],
    mutationFn: async (tags: string[]) => {
      const { data } = await removeTag(knowledgeBaseId, tags);
      if (data.code === 0) {
        message.success(i18n.t(`message.deleted`));
        queryClient.invalidateQueries({
          queryKey: ['fetchTagList'],
        });
      }
      return data?.data ?? [];
    },
  });

  return { data, loading, deleteTag: mutateAsync };
};

// #endregion

//#region Retrieval testing

export const useTestChunkRetrieval = (): ResponsePostType<ITestingResult> & {
  testChunk: (...params: any[]) => void;
} => {
  const knowledgeBaseId = useKnowledgeBaseId();
  const { page, size: pageSize } = useSetPaginationParams();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: ['testChunk'], // This method is invalid
    gcTime: 0,
    mutationFn: async (values: any) => {
      const { data } = await kbService.retrievalTest({
        ...values,
        kb_id: values.kb_id ?? knowledgeBaseId,
        page,
        page_size: pageSize,
      });
      if (data.code === 0) {
        const res = data.data;
        return {
          ...res,
          documents: res.doc_aggs,
        };
      }
      return (
        data?.data ?? {
          chunks: [],
          documents: [],
          total: 0,
        }
      );
    },
  });

  return {
    data: data ?? { chunks: [], documents: [], total: 0 },
    loading,
    testChunk: mutateAsync,
  };
};

export const useTestChunkAllRetrieval = (): ResponsePostType<ITestingResult> & {
  testChunkAll: (...params: any[]) => void;
} => {
  const knowledgeBaseId = useKnowledgeBaseId();
  const { page, size: pageSize } = useSetPaginationParams();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: ['testChunkAll'], // This method is invalid
    gcTime: 0,
    mutationFn: async (values: any) => {
      const { data } = await kbService.retrievalTest({
        ...values,
        kb_id: values.kb_id ?? knowledgeBaseId,
        document_ids: [],
        page,
        page_size: pageSize,
      });
      if (data.code === 0) {
        const res = data.data;
        return {
          ...res,
          documents: res.doc_aggs,
        };
      }
      return (
        data?.data ?? {
          chunks: [],
          documents: [],
          total: 0,
        }
      );
    },
  });

  return {
    data: data ?? { chunks: [], documents: [], total: 0 },
    loading,
    testChunkAll: mutateAsync,
  };
};

export const useChunkIsTesting = () => {
  return useIsMutating({ mutationKey: ['testChunk'] }) > 0;
};

export const useSelectTestingResult = (): ITestingResult => {
  const data = useMutationState({
    filters: { mutationKey: ['testChunk'] },
    select: (mutation) => {
      return mutation.state.data;
    },
  });
  return (data.filter((x) => x !== undefined).at(-1) ?? {
    chunks: [],
    documents: [],
    total: 0,
  }) as ITestingResult;
};

export const useSelectIsTestingSuccess = () => {
  const status = useMutationState({
    filters: { mutationKey: ['testChunk'] },
    select: (mutation) => {
      return mutation.state.status;
    },
  });
  return status.at(-1) === 'success';
};

export const useAllTestingSuccess = () => {
  const status = useMutationState({
    filters: { mutationKey: ['testChunkAll'] },
    select: (mutation) => {
      return mutation.state.status;
    },
  });
  return status.at(-1) === 'success';
};

export const useAllTestingResult = (): ITestingResult => {
  const data = useMutationState({
    filters: { mutationKey: ['testChunkAll'] },
    select: (mutation) => {
      return mutation.state.data;
    },
  });
  return (data.filter((x) => x !== undefined).at(-1) ?? {
    chunks: [],
    documents: [],
    total: 0,
  }) as ITestingResult;
};
//#endregion

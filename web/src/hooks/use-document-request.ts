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
import { IngestionTaskStatus } from '@/constants/knowledge';
import { ResponseType } from '@/interfaces/database/base';
import { IReferenceChunk } from '@/interfaces/database/chat';
import { IChunk } from '@/interfaces/database/dataset';
import {
  IDocumentInfo,
  IDocumentInfoFilter,
} from '@/interfaces/database/document';
import {
  IClaimsResponse,
  IStructureGraphResponse,
  IStructureGraphTemplate,
} from '@/interfaces/database/document-structure';
import { IChangeParserConfigRequestBody } from '@/interfaces/request/document';
import i18n from '@/locales/config';
import { EMPTY_METADATA_FIELD } from '@/pages/dataset/dataset/use-select-filters';
import {
  isDocumentProcessing,
  isDocumentStopping,
} from '@/pages/dataset/dataset/utils';
import documentStructureService from '@/services/document-structure-service';
import type { ISourceFolder } from '@/pages/dataset/dataset/dataset-directory-bar';
import api from '@/utils/api';
import request from '@/utils/request';
import { buildDocumentIngestPayload } from '@/services/document-ingest-adapter';
import {
  adaptDocumentFilter,
  adaptDocumentRunStatusFilter,
} from '@/services/document-filter-adapter';
import kbService, {
  changeDocumentParser,
  changeDocumentsStatus,
  createDocument,
  deleteDocument,
  documentFilter,
  listDocument,
  renameDocument,
  stopAllDocuments,
  uploadDocument,
} from '@/services/knowledge-service';
import { restAPIv1 } from '@/utils/api';
import { buildChunkHighlights } from '@/utils/document-util';
import {
  keepPreviousData,
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useDebounce } from 'ahooks';
import dayjs from 'dayjs';
import { get } from 'lodash';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { IHighlight } from 'react-pdf-highlighter';
import { useParams } from 'react-router';
import {
  clearCancelRequested,
  getCancelRequestInterval,
  markCancelRequested,
  observeStoppingDocuments,
  snapshotCancelGenerations,
} from './cancel-stop-loss';
import { sendDocumentIngest } from './document-ingest-in-flight';
import {
  useGetPaginationWithRouter,
  useHandleSearchChange,
} from './logic-hooks';
import {
  isPipelineParserConfig,
  normalizeParserConfig,
} from './parser-config-utils';
import {
  useGetKnowledgeSearchParams,
  useSetPaginationParams,
} from './route-hook';
import { KnowledgeApiAction } from './use-knowledge-request';
import { getPermissionListParams } from '@/ee/hooks/permission-list-params';
import { DocumentApiAction, DocumentKeys } from './document-query-keys';
import { useDocumentListState } from './use-document-list-state';

export { DocumentApiAction, DocumentKeys } from './document-query-keys';

export const enum DocumentStructureApiAction {
  FetchDocumentStructureGraph = 'fetchDocumentStructureGraph',
  DeleteDocumentStructureGraph = 'deleteDocumentStructureGraph',
}

export const DocumentStructureKeys = {
  // all pins every structure-graph query, whatever keyword scoping it used.
  all: () => [DocumentStructureApiAction.FetchDocumentStructureGraph] as const,
  graph: (datasetId: string, documentId: string) =>
    [
      DocumentStructureApiAction.FetchDocumentStructureGraph,
      datasetId,
      documentId,
    ] as const,
  graphWithKeywords: (
    datasetId: string,
    documentId: string,
    keywords: string,
  ) =>
    [
      DocumentStructureApiAction.FetchDocumentStructureGraph,
      datasetId,
      documentId,
      keywords,
    ] as const,
  claims: (
    datasetId: string,
    documentId: string,
    templateId: string | undefined,
    chunkIds: string[] | undefined,
  ) =>
    [
      DocumentStructureApiAction.FetchDocumentStructureGraph,
      datasetId,
      documentId,
      'claims',
      templateId,
      ...(chunkIds ?? []),
    ] as const,
};

export const useUploadDocument = () => {
  const queryClient = useQueryClient();
  const { id } = useParams();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation<
    ResponseType<IDocumentInfo[]>,
    Error,
    { fileList: File[]; parserConfig?: Record<string, any> }
  >({
    mutationKey: [DocumentApiAction.UploadDocument],
    mutationFn: async ({ fileList, parserConfig }) => {
      if (!id) {
        return { code: 500, message: 'Dataset ID is required' };
      }
      const formData = new FormData();
      fileList.forEach((file: any) => {
        formData.append('file', file);
      });
      if (parserConfig) {
        formData.append('parser_config', JSON.stringify(parserConfig));
      }

      try {
        const ret = await uploadDocument(id, formData);
        const code = get(ret, 'code');

        if (code === 0 || code === 500) {
          // Await the refetch so the fresh list (including the just-uploaded
          // documents) reaches the cache before callers optimistically mark
          // them RUNNING. Otherwise the late refetch lands after the
          // optimistic update, overwrites it, and polling never starts.
          await queryClient.invalidateQueries({
            queryKey: DocumentKeys.all(),
          });
        }
        return ret;
      } catch (error) {
        console.warn(error);
        return {
          code: 500,
          message: error + '',
        };
      }
    },
  });

  const upload = useCallback(
    (fileList: File[], parserConfig?: Record<string, any>) =>
      mutateAsync({ fileList, parserConfig }),
    [mutateAsync],
  );

  return { uploadDocument: upload, loading, data };
};

// The source folders directly under parentPath, so the dataset page can browse
// a zero-copy source's structure.
export const useFetchDocumentDirectories = (
  datasetId?: string,
  parentPath = '',
) => {
  const { data } = useQuery<{ folders: ISourceFolder[] }>({
    queryKey: ['dataset-source-folders', datasetId, parentPath],
    enabled: !!datasetId,
    // A background scan adds folders without any document changing state, so
    // the navigation bar refreshes itself the same way the list does.
    refetchInterval: datasetId ? 10000 : false,
    queryFn: async () => {
      const { data } = await request.get(
        api.listDocumentDirectories(datasetId!),
        {
          params: { parent_path: parentPath },
        },
      );
      return data?.data ?? { folders: [] };
    },
  });

  return { folders: data?.folders ?? [] };
};

/** Use restored preferences for the first query; debounce edits within a dataset visit. */
export const useFetchDocumentList = (loop = true, parentPath = '') => {
  const { knowledgeId } = useGetKnowledgeSearchParams();
  const { pagination, setPagination } = useGetPaginationWithRouter();
  const { id } = useParams();
  const datasetId = knowledgeId || id || '';
  const {
    searchString,
    initialSearch,
    handleInputChange,
    filterValue,
    handleFilterSubmit,
    checkValue,
  } = useDocumentListState(datasetId);
  const queryClient = useQueryClient();
  const search = useMemo(
    () => ({ initialSearch, value: searchString }),
    [initialSearch, searchString],
  );
  const debouncedSearch = useDebounce(search, { wait: 500 });
  // A rapid return must not reuse the previous visit's debounced search.
  const debouncedSearchString =
    debouncedSearch.initialSearch === initialSearch
      ? debouncedSearch.value
      : initialSearch.value;

  const {
    data,
    isFetching: loading,
    dataUpdatedAt,
  } = useQuery<{
    docs: IDocumentInfo[];
    total: number;
    has_active_tasks?: boolean;
  }>({
    queryKey: DocumentKeys.list(
      datasetId,
      debouncedSearchString,
      pagination,
      filterValue,
      parentPath,
    ),
    initialData: { docs: [], total: 0, has_active_tasks: false },
    refetchInterval: (query) => {
      if (!loop) return false;
      const current = query.state.data;
      if (!current) return false;
      const stoppingIds = current.docs
        .filter(isDocumentStopping)
        .map((doc) => doc.id);
      if (stoppingIds.length > 0) {
        return getCancelRequestInterval(stoppingIds);
      }
      if (current.has_active_tasks || current.docs.some(isDocumentProcessing)) {
        return 5000;
      }
      // A mirrored dataset changes without any document entering a processing
      // state (a background scan inserts rows), so poll it while it is open.
      if (
        current.docs.some((doc) =>
          (doc.source_type ?? '').startsWith('filesystem'),
        )
      ) {
        return 10000;
      }
      return false;
    },
    refetchIntervalInBackground: true,
    enabled: !!knowledgeId || !!id,
    queryFn: async () => {
      let run = [] as any;
      let returnEmptyMetadata = false;
      if (filterValue.run && Array.isArray(filterValue.run)) {
        run = [...(filterValue.run as string[])];
        const returnEmptyMetadataIndex = run.findIndex(
          (r: string) => r === EMPTY_METADATA_FIELD,
        );
        if (returnEmptyMetadataIndex > -1) {
          returnEmptyMetadata = true;
          run.splice(returnEmptyMetadataIndex, 1);
        }
      } else {
        run = filterValue.run;
      }
      const ret = await listDocument(
        {
          id: knowledgeId || id,
          keywords: debouncedSearchString,
          page_size: pagination.pageSize,
          page: pagination.current,
        },
        {
          suffix: filterValue.type as string[],
          run_status: adaptDocumentRunStatusFilter(run as string[] | undefined),
          return_empty_metadata: returnEmptyMetadata,
          metadata: filterValue.metadata as Record<string, string[]>,
          ...getPermissionListParams(filterValue),
          // Always send it: an empty value means "the source root". Omitting it
          // means "no folder filter", which returns every document of the
          // dataset and makes the root view look flat.
          parent_path: parentPath,
        },
      );
      if (ret.data.code === 0) {
        queryClient.invalidateQueries({
          queryKey: DocumentKeys.allFilters(),
        });
        return ret.data.data;
      }

      return {
        docs: [],
        total: 0,
        has_active_tasks: false,
      };
    },
  });
  useEffect(() => {
    queryClient.invalidateQueries({
      queryKey: [KnowledgeApiAction.FetchKnowledgeDetail],
    });
  }, [data.docs, queryClient]);

  // Stop-loss: observe the documents on every poll. This starts the window
  // for cancels first seen here, prunes trackers for observed ids that left
  // the stopping state, and re-sends one cancel request for the overdue ones.
  // The effect is keyed on dataUpdatedAt too: structural sharing keeps
  // data.docs reference-identical while a stopped document's fields no longer
  // change, which is exactly the stuck case this has to fire in.
  useEffect(() => {
    const overdueIds = observeStoppingDocuments(
      data.docs.map((doc) => doc.id),
      data.docs.filter(isDocumentStopping).map((doc) => doc.id),
    );
    if (overdueIds.length === 0) {
      return;
    }
    void sendDocumentIngest(
      { documentIds: overdueIds, run: 2 },
      () =>
        kbService.documentIngest(
          buildDocumentIngestPayload({ documentIds: overdueIds, run: 2 }),
        ),
      { force: true },
    ).then(
      () => {
        queryClient.invalidateQueries({ queryKey: DocumentKeys.all() });
      },
      () => {},
    );
  }, [data.docs, dataUpdatedAt, queryClient]);

  return {
    loading,
    searchString,
    documents: data.docs,
    pagination: { ...pagination, total: data?.total },
    handleInputChange,
    setPagination,
    filterValue,
    handleFilterSubmit,
    checkValue,
  };
};

type RefetchInterval =
  | number
  | false
  | ((query: {
      state: { data?: { docs: IDocumentInfo[]; total: number } };
    }) => number | false);

export const useFetchDocumentsByIds = (
  ids: string[],
  options?: { enabled?: boolean; refetchInterval?: RefetchInterval },
) => {
  const { id: datasetId } = useParams();
  const { enabled, refetchInterval } = options ?? {};

  const { data, isFetching: loading } = useQuery<{
    docs: IDocumentInfo[];
    total: number;
  }>({
    queryKey: DocumentKeys.byIds(ids),
    enabled: (enabled ?? true) && ids.length > 0 && !!datasetId,
    refetchInterval,
    initialData: { docs: [], total: 0 },
    queryFn: async () => {
      const ret = await listDocument(
        {
          id: datasetId,
          page: 1,
          page_size: ids.length,
        },
        {
          ids,
        },
      );
      if (ret.data.code === 0) {
        return ret.data.data;
      }
      return { docs: [], total: 0 };
    },
  });

  return { documents: data.docs, loading };
};

/** Distinguish loading/errors from successful empty catalogs before pruning saved filters. */
export const useGetDocumentFilter = (): {
  filter: IDocumentInfoFilter;
  filterLoaded: boolean;
  statusCounts: Record<string, number>;
  parsingCount: number;
  pendingCount: number;
  onOpenChange: (open: boolean) => void;
} => {
  const { knowledgeId } = useGetKnowledgeSearchParams();
  const { searchString } = useHandleSearchChange();
  const { id } = useParams();
  const debouncedSearchString = useDebounce(searchString, { wait: 500 });
  const [open, setOpen] = useState<number>(0);
  const datasetId = knowledgeId || id;
  const { data, isSuccess } = useQuery({
    queryKey: DocumentKeys.filter(debouncedSearchString, datasetId),
    queryFn: async () => {
      if (!datasetId) {
        return;
      }
      const { data } = await documentFilter(datasetId);
      if (data.code === 0) {
        return data.data;
      }
    },
  });
  const handleOpenChange = (e: boolean) => {
    if (e) {
      const currentOpen = open + 1;
      setOpen(currentOpen);
    }
  };
  const statusCounts = data?.filter?.ingestion_status ?? {};
  return {
    filterLoaded: isSuccess && Boolean(data?.filter),
    filter: data?.filter
      ? adaptDocumentFilter(data.filter)
      : {
          run_status: {},
          suffix: {},
          metadata: {},
        },
    // Per-status exact counts (UNSTART/CREATED/SCHEDULED/RUNNING/...) before
    // the display-bucket adaptation, for callers that act on a single status.
    statusCounts,
    parsingCount: statusCounts[IngestionTaskStatus.RUNNING] ?? 0,
    pendingCount: statusCounts[IngestionTaskStatus.SCHEDULED] ?? 0,
    onOpenChange: handleOpenChange,
  };
};
// update document status
export const useSetDocumentStatus = () => {
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation<
    any,
    Error,
    {
      status: boolean;
      documentId: string | string[];
      datasetId: string;
    }
  >({
    mutationKey: [DocumentApiAction.UpdateDocumentStatus],
    mutationFn: async ({ status, documentId, datasetId }) => {
      const ids = Array.isArray(documentId) ? documentId : [documentId];
      const { data } = await changeDocumentsStatus({
        kb_id: datasetId,
        doc_ids: ids,
        status: Number(status),
      });

      if (data.code === 0) {
        message.success(i18n.t('message.modified'));
        queryClient.invalidateQueries({
          queryKey: DocumentKeys.all(),
        });
      }
      return data;
    },
  });

  return { setDocumentStatus: mutateAsync, data, loading };
};

const updateCachedDocumentRows = (
  queryClient: ReturnType<typeof useQueryClient>,
  documentIds: string[],
  updateDoc: (doc: IDocumentInfo) => IDocumentInfo,
) => {
  const documentIdSet = new Set(documentIds);
  queryClient.setQueriesData<{
    docs: IDocumentInfo[];
    total: number;
  }>({ queryKey: DocumentKeys.all() }, (current) => {
    if (!current) {
      return current;
    }
    return {
      ...current,
      docs: current.docs.map((doc) =>
        documentIdSet.has(doc.id) ? updateDoc(doc) : doc,
      ),
    };
  });
};

// This hook is used to run a document by its IDs
export const useRunDocument = () => {
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [DocumentApiAction.RunDocumentByIds],
    mutationFn: async ({
      documentIds,
      run,
      option,
    }: {
      documentIds: string[];
      run: number;
      option?: { delete: boolean; apply_kb: boolean };
    }) => {
      if (run === 2) {
        // Optimistic STOPPING so the row locks immediately; a fast poll then
        // picks up the real status. Stage timestamps in the same pass so the
        // list's stop-loss can downgrade the interval and retry an overdue
        // cancel exactly once.
        // A list refetch already in flight when the click landed would
        // resolve with the pre-cancel row and overwrite the optimistic
        // STOPPING below, so drop it first. This must stay ahead of the
        // optimistic write: cancelQueries reverts a query to the state it had
        // when that refetch started, which would roll the write back. The
        // all() prefix also covers the byIds views, so their in-flight
        // refetches are dropped the same way.
        await queryClient.cancelQueries({ queryKey: DocumentKeys.all() });
        markCancelRequested(documentIds);
        updateCachedDocumentRows(queryClient, documentIds, (doc) => ({
          ...doc,
          ingestion_status: IngestionTaskStatus.STOPPING,
        }));
      }
      if (run !== 1 && run !== 2) {
        queryClient.invalidateQueries({
          queryKey: DocumentKeys.all(),
        });
      }
      const cancelGenerations =
        run === 1 ? snapshotCancelGenerations(documentIds) : undefined;
      const ret = await kbService.documentIngest(
        buildDocumentIngestPayload({ documentIds, run, option }),
      );
      const code = get(ret, 'data.code');
      if (code === 0) {
        if (run === 1) {
          // Clear leftover cancel stop-loss trackers captured before this start
          // began so an overdue cancel marker cannot fire run=2 against the
          // accepted restart, while preserving any cancel issued in flight.
          clearCancelRequested(documentIds, cancelGenerations);
          // Move started documents to CREATED (rendered as QUEUED) only after
          // the server confirms cleanup + enqueue succeeded, so a failed or
          // still-cleaning request never flashes a bogus queued state that the
          // 5s list poll would overwrite back to COMPLETED. When every started
          // id is already in the list cache, drop any in-flight pre-enqueue
          // refetch before updating in place; if a newly uploaded document is
          // not cached yet, invalidate instead so its list fetch is not dropped.
          const cachedLists = queryClient.getQueriesData<{
            docs: IDocumentInfo[];
            total: number;
          }>({ queryKey: DocumentKeys.all() });
          const cachedDocIds = new Set(
            cachedLists.flatMap(
              ([, page]) => page?.docs.map((doc) => doc.id) ?? [],
            ),
          );
          if (documentIds.every((id) => cachedDocIds.has(id))) {
            const documentIdSet = new Set(documentIds);
            // Cancel only cached list queries that hold the started documents,
            // so an unrelated search or page fetch started while ingest was in
            // flight is not aborted and left empty.
            await queryClient.cancelQueries({
              queryKey: DocumentKeys.all(),
              predicate: (query) => {
                const page = query.state.data as
                  | { docs?: IDocumentInfo[] }
                  | undefined;
                return Boolean(
                  page?.docs?.some((doc) => documentIdSet.has(doc.id)),
                );
              },
            });
            updateCachedDocumentRows(queryClient, documentIds, (doc) =>
              isDocumentProcessing(doc)
                ? doc
                : {
                    ...doc,
                    ingestion_status: IngestionTaskStatus.CREATED,
                    progress: 0,
                    process_duration: 0,
                    process_begin_at: dayjs().format('YYYY-MM-DD HH:mm:ss'),
                    progress_msg: '',
                  },
            );
          } else {
            queryClient.invalidateQueries({
              queryKey: DocumentKeys.all(),
            });
          }
        } else {
          queryClient.invalidateQueries({
            queryKey: DocumentKeys.all(),
          });
        }
        // The status facet is independent of the list's optimistic state.
        // Refresh it as soon as the start succeeds so the dataset-wide cancel
        // control appears without waiting for the next list poll.
        queryClient.invalidateQueries({
          queryKey: DocumentKeys.allFilters(),
        });
        message.success(i18n.t('message.operated'));
      } else {
        queryClient.invalidateQueries({
          queryKey: DocumentKeys.all(),
        });
      }

      return code;
    },
    onError: () => {
      queryClient.invalidateQueries({
        queryKey: DocumentKeys.all(),
      });
    },
  });

  const runDocumentByIds = useCallback(
    (params: {
      documentIds: string[];
      run: number;
      option?: { delete: boolean; apply_kb: boolean };
    }) => sendDocumentIngest(params, () => mutateAsync(params)),
    [mutateAsync],
  );

  return { runDocumentByIds, loading, data };
};

// Cancel every parsing task whose status is in runStatuses (dataset-wide,
// server-side document resolution). Mirrors the per-document cancel flow of
// useRunDocument: drop in-flight list refetches first so a pre-cancel
// response cannot land after the mutation, then invalidate the list and the
// status facet counts so both refresh immediately.
export const useStopAllDocuments = () => {
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [DocumentApiAction.StopAllDocuments],
    mutationFn: async ({
      datasetId,
      runStatuses,
    }: {
      datasetId: string;
      runStatuses: string[];
    }) => {
      await queryClient.cancelQueries({ queryKey: DocumentKeys.all() });
      const { data } = await stopAllDocuments(datasetId, runStatuses);
      if (data.code === 0) {
        message.success(
          i18n.t('knowledgeDetails.cancelTasksSuccess', {
            count: data.data?.success_count ?? 0,
          }),
        );
      }
      queryClient.invalidateQueries({ queryKey: DocumentKeys.all() });
      queryClient.invalidateQueries({ queryKey: DocumentKeys.allFilters() });
      return data;
    },
    onError: () => {
      queryClient.invalidateQueries({ queryKey: DocumentKeys.all() });
    },
  });

  return { stopAllDocuments: mutateAsync, loading, data };
};

export const useRemoveDocument = () => {
  const queryClient = useQueryClient();
  const { id: datasetId } = useParams();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [DocumentApiAction.RemoveDocument],
    mutationFn: async (documentIds: string | string[]) => {
      const ids = Array.isArray(documentIds) ? documentIds : [documentIds];
      const { data } = await deleteDocument(datasetId!, ids);
      if (data.code === 0) {
        queryClient.invalidateQueries({
          queryKey: DocumentKeys.all(),
        });
        // The bulk count confirms completed cleanup, but cannot identify failed IDs.
        if (Array.isArray(documentIds) && data.data?.deleted !== ids.length) {
          message.warning(i18n.t('message.deleteIncomplete'));
          return;
        }
        message.success(i18n.t('message.deleted'));
      }
      return data.code;
    },
  });

  return { data, loading, removeDocument: mutateAsync };
};

export const useSaveDocumentName = () => {
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [DocumentApiAction.SaveDocumentName],
    mutationFn: async ({
      name,
      documentId,
      kbId,
    }: {
      name: string;
      documentId: string;
      kbId: string;
    }) => {
      const { data } = await renameDocument(kbId, documentId, {
        name: name,
      });
      if (data.code === 0) {
        message.success(i18n.t('message.renamed'));
        queryClient.invalidateQueries({
          queryKey: DocumentKeys.all(),
        });
      }
      return data.code;
    },
  });

  return { loading, saveName: mutateAsync, data };
};

/**
 * Change a document's parser. The document endpoint takes `parser_id`
 * (instead of the legacy `chunk_method`) and expects the pipeline-shaped
 * parser_config (keyed by operator id) to be sent as-is.
 */
export const useSetDocumentPipelineParser = () => {
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [DocumentApiAction.SetDocumentParser, 'pipeline'],
    mutationFn: async ({
      parserId,
      pipelineId,
      parse_type,
      documentId,
      datasetId,
      parserConfig,
      parserConfigDefaults,
      pipelineVersionId,
    }: {
      parserId: string;
      pipelineId: string;
      parse_type?: number;
      documentId: string;
      datasetId: string;
      parserConfig?: IChangeParserConfigRequestBody;
      parserConfigDefaults?: IChangeParserConfigRequestBody;
      pipelineVersionId?: string;
    }) => {
      const updateData: Record<string, unknown> = {
        parser_id: parserId,
        pipeline_id: pipelineId,
      };

      if (parse_type !== undefined) {
        updateData.parse_type = parse_type;
      }

      // Pin a specific dataflow canvas version (design section 5 sticky
      // snapshot). An explicit empty string means the user picked
      // Latest (track the canvas latest), so it must be sent for the
      // backend to clear the pin; only an omitted value (undefined) keeps
      // the current pin.
      if (pipelineVersionId !== undefined) {
        updateData.pipeline_version_id = pipelineVersionId;
      }

      if (parserConfig) {
        updateData.parser_config = isPipelineParserConfig(parserConfig)
          ? parserConfig
          : normalizeParserConfig(parserConfig);
      }

      // The same shaping as parser_config: the server matches the two by path
      // while it computes the state's diff.
      if (parserConfigDefaults) {
        updateData.parser_config_defaults = isPipelineParserConfig(
          parserConfigDefaults,
        )
          ? parserConfigDefaults
          : normalizeParserConfig(parserConfigDefaults);
      }

      const { data } = await changeDocumentParser(
        datasetId,
        documentId,
        updateData,
      );
      if (data.code === 0) {
        queryClient.invalidateQueries({
          queryKey: DocumentKeys.all(),
        });

        message.success(i18n.t('message.modified'));
      }
      return data.code;
    },
  });

  return { setDocumentPipelineParser: mutateAsync, data, loading };
};

export const useCreateDocument = () => {
  const { id } = useParams();
  const { setPaginationParams, page } = useSetPaginationParams();
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [DocumentApiAction.CreateDocument],
    mutationFn: async (name: string) => {
      if (!id) {
        return 500;
      }
      const data = await createDocument(id, name);
      if (data.code === 0) {
        if (page === 1) {
          queryClient.invalidateQueries({
            queryKey: DocumentKeys.all(),
          });
        } else {
          setPaginationParams(); // fetch document list
        }

        message.success(i18n.t('message.created'));
      }
      return data.code;
    },
  });

  return { createDocument: mutateAsync, loading, data };
};

export const useGetDocumentUrl = (documentId?: string) => {
  const getDocumentUrl = useCallback(
    (id?: string) => {
      return `${restAPIv1}/documents/${id || documentId}/preview`;
    },
    [documentId],
  );

  return getDocumentUrl;
};

export const useGetChunkHighlights = (
  selectedChunk: IChunk | IReferenceChunk,
) => {
  const [size, setSize] = useState({ width: 849, height: 1200 });

  const highlights: IHighlight[] = useMemo(() => {
    return buildChunkHighlights(selectedChunk, size);
  }, [selectedChunk, size]);

  const setWidthAndHeight = (width: number, height: number) => {
    setSize((pre) => {
      if (pre.height !== height || pre.width !== width) {
        return { height, width };
      }
      return pre;
    });
  };

  return { highlights, setWidthAndHeight };
};

export const useFetchDocumentThumbnailsByIds = () => {
  const [ids, setDocumentIds] = useState<string[]>([]);
  const { data } = useQuery<Record<string, string>>({
    queryKey: DocumentKeys.thumbnails(ids),
    enabled: ids.length > 0,
    initialData: {},
    queryFn: async () => {
      const { data } = await kbService.documentThumbnails({ doc_ids: ids });
      if (data.code === 0) {
        return data.data;
      }
      return {};
    },
  });

  return { data, setDocumentIds };
};

export function useFetchDocumentStructureGraphById(
  datasetId: string,
  documentId: string,
  keywords?: string,
) {
  const enabled = !!datasetId && !!documentId;
  const trimmedKeywords = keywords?.trim();

  const {
    data,
    isFetching: loading,
    isPlaceholderData,
  } = useQuery<IStructureGraphResponse | null>({
    queryKey: trimmedKeywords
      ? DocumentStructureKeys.graphWithKeywords(
          datasetId,
          documentId,
          trimmedKeywords,
        )
      : DocumentStructureKeys.graph(datasetId, documentId),
    enabled,
    gcTime: 0,
    placeholderData: keepPreviousData,
    queryFn: async () => {
      const { data } = await documentStructureService.getDocumentStructureGraph(
        datasetId,
        documentId,
        trimmedKeywords,
      );
      return data?.data ?? null;
    },
  });

  return { data, loading, isPlaceholderData };
}

// useFetchDocumentStructuresByIds preloads several documents' structure graphs at
// once: the nav tree's search mode mounts a hit's chapter tree together with the
// results instead of waiting for an expand. The queries share the singular hook's
// keys, so opening a preloaded document reuses the response.
export function useFetchDocumentStructuresByIds(
  datasetId: string,
  documentIds: string[],
) {
  // combine runs on every render, so the map it builds needs a stable reference:
  // the caller memoises the tree on it, and a fresh object would re-render every
  // row each time. Cached against the inputs it reads.
  const combined = useRef<{
    ids: string[];
    data: unknown[];
    structures: Record<string, IStructureGraphTemplate[]>;
  } | null>(null);

  return useQueries({
    queries: documentIds.map((documentId) => ({
      queryKey: DocumentStructureKeys.graph(datasetId, documentId),
      enabled: !!datasetId && !!documentId,
      gcTime: 0,
      queryFn: async (): Promise<IStructureGraphResponse | null> => {
        const { data } =
          await documentStructureService.getDocumentStructureGraph(
            datasetId,
            documentId,
          );
        return data?.data ?? null;
      },
    })),
    // One map keyed by document id, mirroring the accumulated map the singular
    // hook feeds: the tree reads a document's templates by its id either way.
    combine: (results) => {
      const data = results.map((result) => result.data);
      const cached = combined.current;
      if (
        cached &&
        cached.ids === documentIds &&
        cached.data.length === data.length &&
        cached.data.every((value, index) => value === data[index])
      ) {
        return cached.structures;
      }
      const structures: Record<string, IStructureGraphTemplate[]> = {};
      results.forEach((result, index) => {
        const documentId = documentIds[index];
        if (documentId && result.data?.templates) {
          structures[documentId] = result.data.templates;
        }
      });
      combined.current = { ids: documentIds, data, structures };
      return structures;
    },
  });
}

export function useFetchDocumentStructureGraph(keywords?: string) {
  const { knowledgeId: datasetId, documentId } = useGetKnowledgeSearchParams();
  const { data, loading } = useFetchDocumentStructureGraphById(
    datasetId,
    documentId,
    keywords,
  );

  return { data, loading };
}

// Claims are fetched per leaf cluster on demand: the tree shows only a count
// badge, so the payload (statement + verbatim evidence) loads when the user
// opens that cluster. chunkIds scopes the query server-side.
export function useFetchDocumentClaims(
  chunkIds: string[] | undefined,
  templateId: string | undefined,
) {
  const { knowledgeId: datasetId, documentId } = useGetKnowledgeSearchParams();
  const enabled = !!datasetId && !!documentId && !!chunkIds?.length;

  const { data, isFetching: loading } = useQuery<IClaimsResponse | null>({
    queryKey: DocumentStructureKeys.claims(
      datasetId,
      documentId,
      templateId,
      chunkIds,
    ),
    enabled,
    gcTime: 0,
    queryFn: async () => {
      const { data } =
        await documentStructureService.getDocumentStructureClaims(
          datasetId,
          documentId,
          {
            chunk_ids: chunkIds?.join(','),
            template_id: templateId,
            limit: 100,
          },
        );
      return data?.data ?? null;
    },
  });

  return { data, loading };
}

export function useDeleteDocumentStructureGraph() {
  const { knowledgeId: datasetId, documentId } = useGetKnowledgeSearchParams();
  const queryClient = useQueryClient();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [DocumentStructureApiAction.DeleteDocumentStructureGraph],
    mutationFn: async (templateId: string) => {
      const cached = queryClient.getQueryData<{ version?: number } | null>(
        DocumentStructureKeys.graph(datasetId, documentId),
      );
      let expectedVersion = cached?.version;
      if (expectedVersion === undefined) {
        const { data: graphData } =
          await documentStructureService.getDocumentStructureGraph(
            datasetId,
            documentId,
          );
        expectedVersion = graphData?.data?.version;
      }
      const { data } =
        await documentStructureService.deleteDocumentStructureGraph(
          datasetId,
          documentId,
          templateId,
          expectedVersion,
        );
      if (data.code === 0) {
        message.success(i18n.t('message.deleted'));
        queryClient.invalidateQueries({
          queryKey: DocumentStructureKeys.graph(datasetId, documentId),
        });
      }
      return data;
    },
  });

  return { deleteDocumentStructureGraph: mutateAsync, loading, data };
}

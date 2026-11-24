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
  documentStatusCounts,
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
  QueryClient,
  useQueryClient,
} from '@tanstack/react-query';
import { useDebounce } from 'ahooks';
import dayjs from 'dayjs';
import { get } from 'lodash';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { IHighlight } from 'react-pdf-highlighter';
import { useParams } from 'react-router';
import {
  getCancelRequestInterval,
  markCancelRequested,
  observeStoppingDocuments,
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
import { DocumentApiAction, DocumentKeys } from './document-query-keys';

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

// A change to the dataset's documents moves the filter counts, but those are
// fetched only when the filter popover opens, so they are marked stale rather
// than refetched: the next open loads them again.
const invalidateDocumentFilters = (queryClient: QueryClient) =>
  queryClient.invalidateQueries({
    queryKey: DocumentKeys.allFilters(),
    refetchType: 'none',
  });

// The status counts drive the dataset-wide cancel control, which is always on
// screen, so they are refetched rather than only marked stale.
const refreshDocumentStatusCounts = (queryClient: QueryClient) =>
  queryClient.invalidateQueries({ queryKey: DocumentKeys.allStatusCounts() });

// Refreshes the document list after a change to the dataset's documents.
const invalidateDocumentQueries = (queryClient: QueryClient) => {
  invalidateDocumentFilters(queryClient);
  refreshDocumentStatusCounts(queryClient);
  return queryClient.invalidateQueries({ queryKey: DocumentKeys.all() });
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
          await invalidateDocumentQueries(queryClient);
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

export const useFetchDocumentList = (loop = true) => {
  const { knowledgeId } = useGetKnowledgeSearchParams();
  const { searchString, handleInputChange } = useHandleSearchChange();
  const { pagination, setPagination } = useGetPaginationWithRouter();
  const { id } = useParams();
  const queryClient = useQueryClient();
  const debouncedSearchString = useDebounce(searchString, { wait: 500 });
  const { filterValue, handleFilterSubmit, checkValue } =
    useHandleFilterSubmit();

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
      knowledgeId || id,
      debouncedSearchString,
      pagination,
      filterValue,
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
        },
      );
      if (ret.data.code === 0) {
        // Every list fetch, including the poll while documents parse, keeps
        // the status counts in step with the rows; the filter's facets wait
        // for the popover to open.
        refreshDocumentStatusCounts(queryClient);
        return ret.data.data;
      }

      return {
        docs: [],
        total: 0,
        has_active_tasks: false,
      };
    },
  });
  const onInputChange: React.ChangeEventHandler<HTMLInputElement> = useCallback(
    (e) => {
      setPagination({ page: 1 });
      handleInputChange(e);
    },
    [handleInputChange, setPagination],
  );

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
        invalidateDocumentQueries(queryClient);
      },
      () => {},
    );
  }, [data.docs, dataUpdatedAt, queryClient]);

  return {
    loading,
    searchString,
    documents: data.docs,
    pagination: { ...pagination, total: data?.total },
    handleInputChange: onInputChange,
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

// get document filter
const EmptyDocumentFilter: IDocumentInfoFilter = {
  run_status: {},
  suffix: {},
  metadata: {},
};

const DocumentFilterStaleTimeMs = 30_000;

export const useGetDocumentFilter = (): {
  filter: IDocumentInfoFilter;
  loading: boolean;
  onOpenChange: (open: boolean) => void;
} => {
  const { knowledgeId } = useGetKnowledgeSearchParams();
  const { id } = useParams();
  // The counts are only rendered inside the filter popover, and building them
  // is the most expensive request the file list makes. Fetch them when the
  // popover is first opened and refresh them on later opens, instead of on
  // every visit to the file list.
  //
  // Which dataset was opened, not merely that one was: the page rerenders for
  // a new dataset id without unmounting this hook, and a boolean would carry
  // the previous dataset's open state over and fetch the new one's counts
  // before its popover is ever opened.
  const [openedDatasetId, setOpenedDatasetId] = useState<string>();
  const datasetId = knowledgeId || id;
  const filterOpened = !!datasetId && openedDatasetId === datasetId;
  const queryClient = useQueryClient();
  const queryKey = useMemo(() => DocumentKeys.filter(datasetId), [datasetId]);
  const { data, dataUpdatedAt, isLoading, isFetching, refetch } = useQuery({
    queryKey,
    enabled: filterOpened,
    staleTime: DocumentFilterStaleTimeMs,
    // Fetched on open only (handleOpenChange), never in the background while
    // the popover is closed.
    refetchOnReconnect: false,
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
  const handleOpenChange = useCallback(
    (open: boolean) => {
      if (!open || !datasetId) {
        return;
      }
      if (filterOpened) {
        // Refresh once older than the freshness window, or once a change to
        // the documents marked them stale (invalidateDocumentQueries).
        const invalidated =
          queryClient.getQueryState(queryKey)?.isInvalidated ?? false;
        if (
          !isFetching &&
          (invalidated ||
            Date.now() - dataUpdatedAt >= DocumentFilterStaleTimeMs)
        ) {
          refetch();
        }
        return;
      }
      setOpenedDatasetId(datasetId);
    },
    [
      dataUpdatedAt,
      datasetId,
      filterOpened,
      isFetching,
      queryClient,
      queryKey,
      refetch,
    ],
  );
  // Memoized so the empty and the adapted filter keep one identity across
  // renders instead of churning the memos that read them.
  const filter = useMemo(
    () =>
      data?.filter ? adaptDocumentFilter(data.filter) : EmptyDocumentFilter,
    [data?.filter],
  );
  return {
    filter,
    // Only the very first fetch has nothing to render; later refreshes keep
    // showing the cached counts.
    loading: isLoading,
    onOpenChange: handleOpenChange,
  };
};

const EmptyStatusCounts: Record<string, number> = {};

// Per-status exact counts (UNSTART/CREATED/SCHEDULED/RUNNING/...) for the whole
// dataset, before the filter's display-bucket adaptation, for callers that act
// on a single status. Fetched on every visit and kept fresh by the list's
// fetches; the request carries no metadata facet, so it stays cheap.
export const useFetchDocumentStatusCounts = (): Record<string, number> => {
  const { knowledgeId } = useGetKnowledgeSearchParams();
  const { id } = useParams();
  const datasetId = knowledgeId || id;
  const { data } = useQuery({
    queryKey: DocumentKeys.statusCounts(datasetId),
    enabled: !!datasetId,
    queryFn: async () => {
      const { data } = await documentStatusCounts(datasetId!);
      if (data.code === 0) {
        return data.data;
      }
      return null;
    },
  });
  return data?.filter?.ingestion_status ?? EmptyStatusCounts;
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
        invalidateDocumentQueries(queryClient);
      }
      return data;
    },
  });

  return { setDocumentStatus: mutateAsync, data, loading };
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
      // Optimistically move started documents into an active state so the
      // 5s list polling starts immediately and the row leaves its idle
      // action. The task lifecycle is reported via ingestion_status, so
      // CREATED renders as QUEUED until the next poll observes the real
      // status (SCHEDULED/RUNNING/COMPLETED/...).
      if (run === 1) {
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
              documentIdSet.has(doc.id)
                ? {
                    ...doc,
                    ingestion_status: IngestionTaskStatus.CREATED,
                    progress: 0,
                    process_duration: 0,
                    process_begin_at: dayjs().format('YYYY-MM-DD HH:mm:ss'),
                    progress_msg: '',
                  }
                : doc,
            ),
          };
        });
      } else if (run === 2) {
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
              documentIdSet.has(doc.id)
                ? {
                    ...doc,
                    ingestion_status: IngestionTaskStatus.STOPPING,
                  }
                : doc,
            ),
          };
        });
      }
      if (run !== 1 && run !== 2) {
        invalidateDocumentQueries(queryClient);
      }
      const ret = await kbService.documentIngest(
        buildDocumentIngestPayload({ documentIds, run, option }),
      );
      const code = get(ret, 'data.code');
      if (code === 0) {
        // For a start request, keep the optimistic running state until the
        // polling query observes the worker's state. Invalidating here can
        // immediately fetch the pre-worker "not started" row and disable
        // polling again. The status counts still moved.
        if (run === 1) {
          invalidateDocumentFilters(queryClient);
        } else {
          invalidateDocumentQueries(queryClient);
        }
        // The status counts are independent of the list's optimistic state.
        // Refresh them as soon as the start succeeds so the dataset-wide
        // cancel control appears without waiting for the next list poll.
        refreshDocumentStatusCounts(queryClient);
        message.success(i18n.t('message.operated'));
      } else {
        invalidateDocumentQueries(queryClient);
      }

      return code;
    },
    onError: () => {
      invalidateDocumentQueries(queryClient);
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
      invalidateDocumentFilters(queryClient);
      refreshDocumentStatusCounts(queryClient);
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
        invalidateDocumentQueries(queryClient);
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
        invalidateDocumentQueries(queryClient);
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
        invalidateDocumentQueries(queryClient);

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
          invalidateDocumentQueries(queryClient);
        } else {
          invalidateDocumentFilters(queryClient);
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
    initialData: null,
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
      const { data } =
        await documentStructureService.deleteDocumentStructureGraph(
          datasetId,
          documentId,
          templateId,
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

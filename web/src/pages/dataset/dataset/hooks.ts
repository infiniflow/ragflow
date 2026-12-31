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

import { useSetModalState } from '@/hooks/common-hooks';
import { useFetchDocumentsByIds } from '@/hooks/use-document-request';
import { IDocumentInfo } from '@/interfaces/database/document';
import { useGetKnowledgeSearchParams } from '@/hooks/route-hook';
import { formatDate, formatSecondsToHumanReadable } from '@/utils/date';
import { formatBytes } from '@/utils/file-util';
import { useQuery } from '@tanstack/react-query';
import { RunningStatus } from '@/constants/knowledge';
import { useCallback, useMemo, useState } from 'react';
import { useParams } from 'react-router';
import { listDataPipelineLogDocument } from '@/services/knowledge-service';
import { ILogInfo } from '../process-log-modal';
import { getDocumentProgressMessage, getDocumentRunningStatus } from './utils';
import type { IFileLogList } from '../dataset-overview/interface';
import { useIngestionMessages } from '../ingestion-message-hooks';

const PollIntervalMs = 5000;

export const DocumentLogKeys = {
  queued: (datasetId: string | undefined, documentId: string | undefined) =>
    ['documentLog', datasetId, documentId] as const,
};

export const useShowLog = (documents: IDocumentInfo[]) => {
  const { showModal, hideModal, visible } = useSetModalState();
  const [record, setRecord] = useState<IDocumentInfo>();
  const { id: routeId } = useParams();
  const { knowledgeId } = useGetKnowledgeSearchParams();
  const datasetId = knowledgeId || routeId;

  const isTerminal = (doc?: IDocumentInfo) => {
    const status = doc && getDocumentRunningStatus(doc);
    return (
      status === RunningStatus.DONE ||
      status === RunningStatus.FAIL ||
      status === RunningStatus.CANCEL
    );
  };

  // When the modal is visible, poll the document directly by ID so progress_msg
  // updates (e.g. "Indexing done") are captured even if the parent list no longer
  // polls (isLoop became false before the final message) or the record fell off
  // the current paginated page. Stop polling once the run reaches a terminal
  // status, otherwise the modal keeps requesting forever.
  const { documents: liveDocs } = useFetchDocumentsByIds(
    record?.id ? [record.id] : [],
    {
      enabled: visible,
      refetchInterval: (query) => {
        const doc =
          query.state.data?.docs[0] ??
          documents.find((item: IDocumentInfo) => item.id === record?.id) ??
          record;
        return isTerminal(doc) ? false : PollIntervalMs;
      },
    },
  );
  const liveDoc = liveDocs?.[0];
  const sourceDoc =
    liveDoc ??
    documents.find((item: IDocumentInfo) => item.id === record?.id) ??
    record;
  // A document can have several historical runs. The list endpoint's exact
  // document filter returns the current log identity, which scopes all event
  // reads to the intended run.
  const { data: documentLog } = useQuery<IFileLogList>({
    queryKey: DocumentLogKeys.queued(datasetId, sourceDoc?.id),
    enabled: visible && !!datasetId && !!sourceDoc?.id,
    refetchInterval: isTerminal(sourceDoc) ? false : PollIntervalMs,
    queryFn: async () => {
      const { data: res = {} } = await listDataPipelineLogDocument(
        datasetId || '',
        {
          page: 1,
          // Exact match on the document: a name search is fuzzy and can push
          // this document's row off the first page when several documents
          // share a name.
          document_id: sourceDoc?.id,
          log_type: 'file',
          orderby: 'create_time',
          desc: true,
          page_size: 1,
        },
      );
      return (res.data || { logs: [], total: 0 }) as IFileLogList;
    },
  });
  const logID = documentLog?.logs[0]?.id;
  const selectedLog = documentLog?.logs[0];
  const {
    data: messages,
    fetchPreviousPage,
    hasPreviousPage,
    isFetchingPreviousPage,
  } = useIngestionMessages(datasetId, logID, visible);
  const latestEvent = useMemo(() => {
    const items = messages?.items ?? [];
    return items[items.length - 1];
  }, [messages]);

  const logInfo = useMemo(() => {
    const source = sourceDoc;
    const details = source
      ? messages?.items.length
        ? ''
        : selectedLog?.latest_ingestion_event?.message ||
          selectedLog?.progress_msg ||
          getDocumentProgressMessage({
            ...source,
            latest_ingestion_event:
              latestEvent ?? source.latest_ingestion_event,
          })
      : '-';
    let log: ILogInfo = {
      taskId: source?.id,
      fileName: source?.name || '-',
      details,
    };
    if (source) {
      log = {
        fileType: source?.suffix,
        uploadedBy: source?.nickname,
        fileName: source?.name,
        uploadDate: formatDate(source.create_time),
        fileSize: formatBytes(source.size || 0),
        processBeginAt: formatDate(
          source.process_begin_time ?? source.process_begin_at,
        ),
        chunkNumber: source.chunk_count,
        duration: formatSecondsToHumanReadable(source.process_duration || 0),
        status: getDocumentRunningStatus(source),
        details,
        events: messages?.items.length ? messages.items : undefined,
        loadPreviousEvents: hasPreviousPage
          ? () => fetchPreviousPage()
          : undefined,
        hasPreviousEvents: hasPreviousPage,
        isLoadingPreviousEvents: isFetchingPreviousPage,
      };
    }
    return log;
  }, [
    sourceDoc,
    selectedLog,
    latestEvent,
    messages,
    fetchPreviousPage,
    hasPreviousPage,
    isFetchingPreviousPage,
  ]);
  const showLog = useCallback(
    (data: IDocumentInfo) => {
      setRecord(data);
      showModal();
    },
    [showModal],
  );
  // Expose the resolved run identity so the log modal can load per-run
  // progress from the same dataset/log pair its events use.
  return {
    showLog,
    hideLog: hideModal,
    logVisible: visible,
    logInfo,
    datasetId,
    logId: logID,
  };
};

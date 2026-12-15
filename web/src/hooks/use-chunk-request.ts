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

import { evictDocumentImage } from '@/components/image';
import message from '@/components/ui/message';
import { useChunkHistoryCache } from '@/ee/hooks/use-chunk-history-cache';
import { useChunkIdQuery } from '@/ee/hooks/use-chunk-id-query';
import { PaginationProps } from '@/interfaces/antd-compat';
import { ResponseGetType, ResponseType } from '@/interfaces/database/base';
import { IChunk, IKnowledgeFile } from '@/interfaces/database/dataset';
import kbService from '@/services/knowledge-service';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useDebounce } from 'ahooks';
import isEqual from 'lodash/isEqual';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  useGetPaginationWithRouter,
  useHandleSearchChange,
} from './logic-hooks';
import {
  useGetKnowledgeSearchParams,
  useSetPaginationParams,
} from './route-hook';

export interface IChunkListResult {
  searchString?: string;
  handleInputChange?: React.ChangeEventHandler<HTMLInputElement>;
  pagination: PaginationProps;
  setPagination?: (pagination: { page: number; pageSize?: number }) => void;
  available: number | undefined;
  handleSetAvailable: (available: number | undefined) => void;
  dataUpdatedAt?: number; // Timestamp when data was last updated - useful for cache busting
}

export const useSelectChunkList = () => {
  const queryClient = useQueryClient();
  const data = queryClient.getQueriesData<{
    data: IChunk[];
    total: number;
    documentInfo: IKnowledgeFile;
  }>({ queryKey: ['fetchChunkList'] });

  return data?.at(-1)?.[1];
};

export const useDeleteChunk = () => {
  const queryClient = useQueryClient();
  const { setPaginationParams } = useSetPaginationParams();
  const { knowledgeId } = useGetKnowledgeSearchParams();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: ['deleteChunk'],
    mutationFn: async (params: { chunkIds: string[]; doc_id: string }) => {
      const { data } = await kbService.rmChunk({
        ...params,
        kb_id: knowledgeId,
      });
      if (data.code === 0) {
        setPaginationParams(1);
        queryClient.invalidateQueries({ queryKey: ['fetchChunkList'] });
      }
      return data?.code;
    },
  });

  return { data, loading, deleteChunk: mutateAsync };
};

export type CreateChunkAction = 'noop' | 'failed' | 'submitted';

export interface CreateChunkResult {
  code: number;
  action: CreateChunkAction;
  chunkId?: string;
}

// The editable fields, expressed in the shape GET returns. Comparing this
// projection keeps an edit from being submitted when the user changed nothing,
// without comparing engine-owned fields the editor never writes.
const EDITABLE_FIELDS = [
  'content_with_weight',
  'important_kwd',
  'question_kwd',
  'available_int',
  'tag_kwd',
  'tag_feas',
] as const;

// Normalize one editable field to a comparable value on EITHER side (the GET
// original chunk or the submitted form payload). Absent values map to the
// field's empty shape so, e.g., an untagged chunk with no tag_feas key compares
// equal to the form's submitted {}. This is the single source of truth for
// field defaults, shared by isNoopEdit and changedEditableKeys.
const normalizedEditableValue = (
  field: string,
  source: Record<string, any>,
): unknown => {
  switch (field) {
    case 'content_with_weight':
      return source.content_with_weight ?? source.content ?? '';
    case 'important_kwd':
      return source.important_kwd ?? source.important_keywords ?? [];
    case 'question_kwd':
      return source.question_kwd ?? source.questions ?? [];
    case 'tag_kwd':
      return source.tag_kwd ?? [];
    case 'tag_feas':
      return source.tag_feas ?? {};
    case 'available_int':
      return (
        source.available_int ??
        (source.available === undefined ? undefined : source.available ? 1 : 0)
      );
    default:
      return source[field];
  }
};

const isNoopEdit = (payload: any): boolean => {
  const original = payload.originalChunk;
  if (!original || payload.image_base64) {
    return false;
  }
  return EDITABLE_FIELDS.every((field) => {
    const a = normalizedEditableValue(field, original);
    const b = normalizedEditableValue(field, payload);
    return isEqual(a, b);
  });
};

// Each editable field may arrive under its form field name or its GET-response
// field name. Map both spellings to the originalChunk field name so the same
// normalized value can be compared on both sides.
const EDITABLE_FIELD_VARIANTS: Array<{
  baseline: string;
  keys: string[];
}> = [
  { baseline: 'content_with_weight', keys: ['content', 'content_with_weight'] },
  { baseline: 'important_kwd', keys: ['important_keywords', 'important_kwd'] },
  { baseline: 'question_kwd', keys: ['questions', 'question_kwd'] },
  { baseline: 'available_int', keys: ['available', 'available_int'] },
  { baseline: 'tag_kwd', keys: ['tag_kwd'] },
  { baseline: 'tag_feas', keys: ['tag_feas'] },
];

// Return the payload keys that actually differ from originalChunk. A caller
// that omits an unchanged field lets the backend preserve its stored value
// (nil -> Keep) instead of freezing a stale value into the edit. Both sides
// are normalized first, so an absent baseline (e.g. an untagged chunk has no
// tag_feas key) compares equal to the form's empty value and is not mistaken
// for a clear. Explicit clears still differ from a non-empty baseline.
const changedEditableKeys = (
  payload: Record<string, unknown>,
  original: Record<string, unknown>,
): Set<string> => {
  const changed = new Set<string>();
  for (const v of EDITABLE_FIELD_VARIANTS) {
    // Only fields the caller actually submitted participate; an untouched
    // field is omitted from the PATCH regardless of stored state.
    if (!v.keys.some((k) => k in payload)) continue;
    const before = normalizedEditableValue(v.baseline, original);
    const after = normalizedEditableValue(v.baseline, payload);
    if (!isEqual(before, after)) {
      for (const k of v.keys) changed.add(k);
    }
  }
  return changed;
};

export const useCreateChunk = () => {
  const { t } = useTranslation();
  const { knowledgeId } = useGetKnowledgeSearchParams();

  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: ['createChunk'],
    mutationFn: async (payload: any): Promise<CreateChunkResult> => {
      const isEdit = Boolean(payload.chunk_id);
      if (isNoopEdit(payload)) {
        message.info(t('chunk.noChange'));
        return { code: 0, action: 'noop' };
      }

      const datasetId = payload.kb_id || knowledgeId;
      // originalChunk was the baseline for the removed poll; never forward it
      // to the API, which only accepts editable fields.
      const rest: Record<string, unknown> = { ...payload };
      delete rest.originalChunk;
      if (isEdit && payload.originalChunk) {
        // Send only fields the user actually changed. Unchanged derived fields
        // (keywords/questions/tags) must be omitted so the backend re-derives
        // them from the new body instead of treating stale values as edits.
        // Explicit clears stay (isEqual distinguishes [] from the old list).
        const changed = changedEditableKeys(payload, payload.originalChunk);
        for (const v of EDITABLE_FIELD_VARIANTS) {
          for (const key of v.keys) {
            if (!changed.has(key)) delete rest[key];
          }
        }
      }
      const { data: resp } = await (
        isEdit ? kbService.setChunk : kbService.createChunk
      )({ ...rest, kb_id: datasetId });

      if (resp?.code !== 0) {
        return { code: resp?.code ?? -1, action: 'failed' };
      }
      if (resp?.data?.status !== 'processing') {
        return { code: resp.code, action: 'failed' };
      }

      const chunkId = isEdit
        ? payload.chunk_id
        : (resp?.data?.chunk?.id ?? payload.id);
      // The write is asynchronous and fire-and-forget: acknowledge it and let
      // the user reload to see the result. Polling the chunk back would guess
      // at when the background write became visible — the race that produced
      // a "chunk not found" error toast for a just-added chunk.
      if (payload.image_base64 && chunkId && datasetId) {
        // An edited image replaces the stored one; its cached URL is now stale
        // even though the write is still in flight.
        evictDocumentImage(
          `${datasetId}-${chunkId}`,
          payload.doc_id || payload.document_id,
        );
      }
      message.info(t('chunk.processingTip'));
      return { code: resp.code, action: 'submitted', chunkId };
    },
  });

  return { data, loading, createChunk: mutateAsync };
};

export const useFetchChunk = (
  chunkId?: string,
  documentId?: string,
): ResponseType<any> => {
  const { knowledgeId } = useGetKnowledgeSearchParams();
  const { data } = useQuery({
    queryKey: ['fetchChunk', knowledgeId, documentId, chunkId],
    enabled: !!chunkId && !!documentId && !!knowledgeId,
    initialData: {},
    gcTime: 0,
    queryFn: async () => {
      const data = await kbService.getChunk({
        kb_id: knowledgeId,
        doc_id: documentId,
        chunk_id: chunkId,
      });

      return data;
    },
  });

  return data;
};

export const useFetchNextChunkList = (
  enabled = true,
  options?: { chunkIds?: string[] },
): ResponseGetType<{
  data: IChunk[];
  total: number;
  documentInfo: IKnowledgeFile;
}> &
  IChunkListResult => {
  const optionChunkIds = options?.chunkIds?.slice(0, 100);
  const { pagination, setPagination } = useGetPaginationWithRouter();
  const { documentId, knowledgeId } = useGetKnowledgeSearchParams();
  const { searchString, handleInputChange } = useHandleSearchChange();
  const [available, setAvailable] = useState<number | undefined>();
  const debouncedSearchString = useDebounce(searchString, { wait: 500 });
  // The enterprise build can read the box as a chunk id lookup; upstream's stub
  // answers undefined here, which leaves this a text search.
  const idQuery = useChunkIdQuery(debouncedSearchString);
  // The tree/entity selection is a scope, not another query intent. Keep the
  // pinned ids in both content and id modes so an id lookup stays inside the
  // selected node instead of searching the whole document.
  const chunkIds = optionChunkIds;

  const {
    data,
    isFetching: loading,
    dataUpdatedAt,
  } = useQuery({
    queryKey: [
      'fetchChunkList',
      knowledgeId,
      documentId,
      pagination.current,
      pagination.pageSize,
      debouncedSearchString,
      available,
      chunkIds,
      // The mode, not only the text: it lives in the URL, so without it a switch
      // changes the request but not the key, and the list keeps the previous
      // mode's rows.
      idQuery?.prefix,
    ],
    placeholderData: (previousData: any) =>
      previousData ?? { data: [], total: 0, documentInfo: {} }, // https://github.com/TanStack/query/issues/8183
    gcTime: 0,
    enabled: enabled && !!knowledgeId && !!documentId,
    queryFn: async () => {
      const { data } = await kbService.chunkList({
        kb_id: knowledgeId,
        doc_id: documentId,
        page: pagination.current,
        size: Math.min(pagination.pageSize, 100),
        available_int: available,
        // Id and text search are mutually exclusive, but the pinned tree/entity
        // scope still applies to both: it narrows results, it is not a query.
        keywords: idQuery ? undefined : searchString,
        chunk_ids: chunkIds,
        // Matched by the server at the start of the id. An empty string (nothing
        // typed) sends no filter; anything else goes out so the server decides.
        chunk_id_prefix: idQuery?.prefix || undefined,
      });
      if (data.code === 0) {
        const res = data.data;
        return {
          data: res.chunks,
          total: res.total,
          documentInfo: res.doc,
        };
      }

      return (
        data?.data ?? {
          data: [],
          total: 0,
          documentInfo: {},
        }
      );
    },
  });

  const onInputChange: React.ChangeEventHandler<HTMLInputElement> = useCallback(
    (e) => {
      setPagination({ page: 1 });
      handleInputChange(e);
    },
    [handleInputChange, setPagination],
  );

  const handleSetAvailable = useCallback(
    (a: number | undefined) => {
      setPagination({ page: 1 });
      setAvailable(a);
    },
    [setAvailable, setPagination],
  );

  return {
    data,
    loading,
    pagination,
    setPagination,
    searchString,
    handleInputChange: onInputChange,
    available,
    handleSetAvailable,
    dataUpdatedAt, // Timestamp when data was last updated - useful for cache busting
  };
};

export const useSwitchChunk = () => {
  const { t } = useTranslation();
  const { knowledgeId } = useGetKnowledgeSearchParams();
  const { invalidateAfterSwitch } = useChunkHistoryCache();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: ['switchChunk'],
    mutationFn: async (params: {
      chunk_ids?: string[];
      available_int?: number;
      doc_id: string;
    }) => {
      const { data } = await kbService.switchChunk({
        ...params,
        kb_id: knowledgeId,
      });
      if (data.code === 0) {
        message.success(t('message.modified'));
        // A switch may open a version of its own, so an edition that keeps one
        // refreshes the badge it shows; the community edition has neither.
        invalidateAfterSwitch();
      }
      return data?.code;
    },
  });

  return { data, loading, switchChunk: mutateAsync };
};

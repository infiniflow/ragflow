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

import { IngestionTaskStatus } from '@/constants/knowledge';
import kbService, {
  documentFilter,
  listDocument,
} from '@/services/knowledge-service';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import React from 'react';

jest.mock('@/services/knowledge-service', () => ({
  __esModule: true,
  default: { documentIngest: jest.fn() },
  listDocument: jest.fn(),
  documentFilter: jest.fn(),
}));

jest.mock('@/components/list-filter-bar/use-handle-filter-submit', () => ({
  useHandleFilterSubmit: () => ({
    filterValue: {},
    handleFilterSubmit: jest.fn(),
    checkValue: jest.fn(),
  }),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { success: jest.fn(), error: jest.fn() },
}));

jest.mock('@/locales/config', () => ({
  __esModule: true,
  default: { t: (key: string) => key },
}));

jest.mock('@/hooks/logic-hooks', () => ({
  useGetPaginationWithRouter: () => ({
    pagination: { current: 1, pageSize: 30, total: 0 },
    setPagination: jest.fn(),
  }),
  useHandleSearchChange: () => ({
    searchString: '',
    handleInputChange: jest.fn(),
  }),
}));

jest.mock('@/hooks/route-hook', () => ({
  useGetKnowledgeSearchParams: () => ({ knowledgeId: 'kb-chain' }),
  useSetPaginationParams: () => ({
    setPaginationParams: jest.fn(),
    page: 1,
    size: 30,
  }),
}));

jest.mock('react-router', () => ({
  useParams: () => ({}),
}));

jest.mock('ahooks', () => ({
  useDebounce: (value: unknown) => value,
}));

// Avoids the module cycle back into use-document-request.
jest.mock('@/pages/dataset/dataset/use-select-filters', () => ({
  EMPTY_METADATA_FIELD: 'empty_metadata',
}));

import {
  useFetchDocumentList,
  useGetDocumentFilter,
  useRunDocument,
} from '../use-document-request';

const mockList = jest.mocked(listDocument);
const mockFilter = jest.mocked(documentFilter);
const mockIngest = jest.mocked(kbService.documentIngest);

// Declared locally: an imported binding used in a type position breaks the
// babel pass that hoists jest.mock, and the list only reads these fields.
interface ChainDocument {
  id: string;
  name: string;
  ingestion_status: string;
}

const makeDoc = (id: string, status: string) =>
  ({
    id,
    name: `${id}.pdf`,
    ingestion_status: status,
  }) as unknown as ChainDocument;

const listResult = (doc: ChainDocument) => ({
  data: { code: 0, data: { docs: [doc], total: 1 } },
});

// Drives the same pair of hooks the dataset list page uses, so the cancel
// click, the optimistic update, the poll cadence and the stop-loss all run
// through the real React Query runtime.
const useCancelChain = () => ({
  list: useFetchDocumentList(true),
  run: useRunDocument(),
});

const useStartFilterChain = () => ({
  filter: useGetDocumentFilter(),
  run: useRunDocument(),
});

function makeWrapper() {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  // esbuild-jest loads .tsx with the plain "ts" loader here, so JSX in this
  // test file would not transform. Build the provider element with
  // createElement instead.
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const Wrapper = (props: { children: any }) =>
    React.createElement(
      QueryClientProvider,
      { client: queryClient },
      props.children,
    );
  return Wrapper;
}

// Steps must be finer than the poll interval: React Query skips an interval
// tick while a request is in flight, and a synchronous advance does not flush
// microtasks, so a coarse step would collapse every interval into one request
// and hide the poll cadence under test.
const advanceSeconds = async (seconds: number) => {
  for (let i = 0; i < seconds * 4; i++) {
    await act(async () => {
      jest.advanceTimersByTime(250);
    });
  }
};

async function renderLoadedCancelChain() {
  const rendered = renderHook(useCancelChain, { wrapper: makeWrapper() });
  await waitFor(() =>
    expect(rendered.result.current.list.documents).toHaveLength(1),
  );
  return rendered;
}

async function runAndAwait(
  result: { current: ReturnType<typeof useCancelChain> },
  documentIds: string[],
  run: number,
) {
  await act(async () => {
    await result.current.run.runDocumentByIds({ documentIds, run });
  });
}

describe('document cancel chain (list polling + stop-loss retry)', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    jest.useFakeTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('refreshes the pending counts when a parse start succeeds', async () => {
    mockFilter
      .mockResolvedValueOnce({
        data: {
          code: 0,
          data: { filter: { ingestion_status: { UNSTART: 1 } } },
        },
      } as never)
      .mockResolvedValue({
        data: {
          code: 0,
          data: { filter: { ingestion_status: { SCHEDULED: 1 } } },
        },
      } as never);
    mockIngest.mockResolvedValue({ data: { code: 0 } } as never);

    const { result } = renderHook(useStartFilterChain, {
      wrapper: makeWrapper(),
    });
    await waitFor(() =>
      expect(result.current.filter.statusCounts).toEqual({ UNSTART: 1 }),
    );

    await act(async () => {
      await result.current.run.runDocumentByIds({
        documentIds: ['doc-start'],
        run: 1,
      });
    });

    await waitFor(() =>
      expect(result.current.filter.statusCounts).toEqual({ SCHEDULED: 1 }),
    );
    expect(mockFilter).toHaveBeenCalledTimes(2);
  });

  it('waits for parse start confirmation before switching the row to CREATED', async () => {
    const docId = 'doc-reparse-wait';
    let resolveIngest!: (value: unknown) => void;
    mockList.mockResolvedValue(
      listResult(makeDoc(docId, IngestionTaskStatus.COMPLETED)) as never,
    );
    mockIngest.mockReturnValue(
      new Promise((resolve) => {
        resolveIngest = resolve;
      }) as never,
    );

    const { result } = renderHook(useCancelChain, { wrapper: makeWrapper() });
    await waitFor(() => expect(result.current.list.documents).toHaveLength(1));

    let pendingRun!: Promise<unknown>;
    await act(async () => {
      pendingRun = result.current.run.runDocumentByIds({
        documentIds: [docId],
        run: 1,
        option: { delete: true, apply_kb: false },
      });
    });

    await waitFor(() => expect(mockIngest).toHaveBeenCalledTimes(1));
    // While cleanup + enqueue is still in flight on the server, the row stays
    // COMPLETED instead of flashing a premature QUEUED state.
    expect(result.current.list.documents[0].ingestion_status).toBe(
      IngestionTaskStatus.COMPLETED,
    );

    await act(async () => {
      resolveIngest({ data: { code: 0 } });
      await pendingRun;
    });

    await waitFor(() =>
      expect(result.current.list.documents[0].ingestion_status).toBe(
        IngestionTaskStatus.CREATED,
      ),
    );
  });

  it('invalidates the list when auto-parsing a newly uploaded doc not yet in cache', async () => {
    mockList
      .mockResolvedValueOnce(
        listResult(
          makeDoc('doc-existing', IngestionTaskStatus.COMPLETED),
        ) as never,
      )
      .mockResolvedValue({
        data: {
          code: 0,
          data: {
            docs: [
              makeDoc('doc-existing', IngestionTaskStatus.COMPLETED),
              makeDoc('doc-new', IngestionTaskStatus.SCHEDULED),
            ],
            total: 2,
          },
        },
      } as never);
    mockIngest.mockResolvedValue({ data: { code: 0 } } as never);

    const { result } = await renderLoadedCancelChain();

    await runAndAwait(result, ['doc-new'], 1);

    await waitFor(() => expect(result.current.list.documents).toHaveLength(2));
    expect(
      result.current.list.documents.find((d) => d.id === 'doc-new')
        ?.ingestion_status,
    ).toBe(IngestionTaskStatus.SCHEDULED);
  });

  it('does not cancel an unrelated search query started while ingest is pending', async () => {
    let resolveIngest!: (value: unknown) => void;
    const pendingIngest = new Promise((resolve) => {
      resolveIngest = resolve;
    });
    let resolveSearch!: (value: unknown) => void;
    const pendingSearch = new Promise((resolve) => {
      resolveSearch = resolve;
    });

    mockList
      .mockResolvedValueOnce(
        listResult(makeDoc('doc-1', IngestionTaskStatus.UNSTART)) as never,
      )
      .mockReturnValueOnce(pendingSearch as never);
    mockIngest.mockReturnValueOnce(pendingIngest as never);

    const { result } = await renderLoadedCancelChain();

    let runPromise!: Promise<unknown>;
    act(() => {
      runPromise = result.current.run.runDocumentByIds({
        documentIds: ['doc-1'],
        run: 1,
      });
    });

    // User switches search keywords before ingest resolves; the new query
    // starts with empty initialData and must survive ingest's cache update.
    act(() => {
      result.current.list.handleInputChange({
        target: { value: 'other' },
      } as never);
    });
    await act(async () => {
      jest.advanceTimersByTime(600);
    });
    await waitFor(() => expect(mockList).toHaveBeenCalledTimes(2));

    await act(async () => {
      resolveIngest({ data: { code: 0 } });
      await runPromise;
    });

    await act(async () => {
      resolveSearch(
        listResult(makeDoc('doc-other', IngestionTaskStatus.COMPLETED)),
      );
    });

    await waitFor(() =>
      expect(result.current.list.documents.map((d) => d.id)).toEqual([
        'doc-other',
      ]),
    );
  });

  it('does not overwrite an active or stopping status or re-fire overdue cancel after restart', async () => {
    const docId = 'doc-stopping-restart';
    mockList.mockResolvedValue(
      listResult(makeDoc(docId, IngestionTaskStatus.STOPPING)) as never,
    );
    mockIngest.mockResolvedValue({ data: { code: 0 } } as never);

    const { result } = await renderLoadedCancelChain();

    // Arm a user cancel tracker and move the clock past the stop-loss window
    // without advancing polling timers, so the overdue cancel is still
    // unretried when the restart is accepted. Clearing the stale tracker must
    // keep the subsequent observation from firing a run=2 retry.
    await runAndAwait(result, [docId], 2);
    jest.setSystemTime(Date.now() + 35_000);
    const ingestCallsBeforeRestart = mockIngest.mock.calls.length;

    await runAndAwait(result, [docId], 1);
    await advanceSeconds(2);

    expect(result.current.list.documents[0].ingestion_status).toBe(
      IngestionTaskStatus.STOPPING,
    );
    expect(mockIngest).toHaveBeenCalledTimes(ingestCallsBeforeRestart + 1);
    expect(mockIngest).toHaveBeenLastCalledWith({
      doc_ids: [docId],
      run: 1,
      delete: true,
    });
  });

  it('keeps polling fast after the click and re-sends the cancel once it is overdue', async () => {
    const docId = 'doc-chain-overdue';
    mockList.mockResolvedValueOnce(
      listResult(makeDoc(docId, IngestionTaskStatus.RUNNING)) as never,
    );
    mockList.mockResolvedValue(
      listResult(makeDoc(docId, IngestionTaskStatus.STOPPING)) as never,
    );
    // The cancel request hangs (a 100+ page parse can hold it for minutes),
    // which is exactly the state the stop-loss has to survive.
    mockIngest.mockReturnValue(new Promise(() => {}) as never);

    const { result } = renderHook(useCancelChain, { wrapper: makeWrapper() });

    await waitFor(() => expect(result.current.list.documents).toHaveLength(1));
    expect(result.current.list.documents[0].ingestion_status).toBe(
      IngestionTaskStatus.RUNNING,
    );

    await act(async () => {
      void result.current.run.runDocumentByIds({
        documentIds: [docId],
        run: 2,
      });
    });

    // Optimistic STOPPING lands immediately, so the row leaves its idle state
    // before the server has answered.
    await waitFor(() =>
      expect(result.current.list.documents[0].ingestion_status).toBe(
        IngestionTaskStatus.STOPPING,
      ),
    );
    await waitFor(() => expect(mockIngest).toHaveBeenCalledTimes(1));
    expect(mockIngest).toHaveBeenCalledWith({ doc_ids: [docId], run: 2 });

    await advanceSeconds(35);

    // Fast polling for the whole window, then exactly one forced retry that
    // reaches the server while the first request is still pending. Every poll
    // returns a byte-identical stopping row (the stuck case), so the retry must
    // not depend on the list data changing between polls.
    expect(mockList.mock.calls.length).toBeGreaterThanOrEqual(55);
    expect(mockIngest).toHaveBeenCalledTimes(2);
    expect(mockIngest).toHaveBeenLastCalledWith({ doc_ids: [docId], run: 2 });

    // The retry is latched: the overdue window must not produce a request
    // storm, and the poll falls back to the slow cadence.
    const callsAtRetry = mockList.mock.calls.length;
    await advanceSeconds(15);
    expect(mockIngest).toHaveBeenCalledTimes(2);
    expect(mockList.mock.calls.length).toBeLessThan(callsAtRetry + 6);
  });

  it('polls an adopted STOPPING document fast, then slows down without ever re-sending', async () => {
    const docId = 'doc-chain-adopted';
    mockList.mockResolvedValue(
      listResult(makeDoc(docId, IngestionTaskStatus.STOPPING)) as never,
    );

    const { result } = renderHook(useCancelChain, { wrapper: makeWrapper() });

    await waitFor(() => expect(result.current.list.documents).toHaveLength(1));

    // A page reload adopts a cancel nobody clicked here: polling stays fast
    // for the window ...
    await advanceSeconds(5);
    expect(mockList.mock.calls.length).toBeGreaterThanOrEqual(8);

    // ... and after the window the interval downgrades instead of hammering
    // the list endpoint forever.
    await advanceSeconds(30);
    const callsAtWindowEnd = mockList.mock.calls.length;
    await advanceSeconds(15);
    expect(mockList.mock.calls.length).toBeLessThan(callsAtWindowEnd + 6);

    expect(mockIngest).not.toHaveBeenCalled();
  });

  it('keeps the optimistic STOPPING when a pre-cancel list response lands late', async () => {
    const docId = 'doc-chain-stale';
    let resolveStalePoll!: (value: unknown) => void;
    const stalePoll = new Promise((resolve) => {
      resolveStalePoll = resolve;
    });

    mockList.mockResolvedValueOnce(
      listResult(makeDoc(docId, IngestionTaskStatus.RUNNING)) as never,
    );
    // The poll that is in flight when the click lands answers with the
    // pre-cancel RUNNING row, held back until after the optimistic update.
    mockList.mockReturnValueOnce(stalePoll as never);
    mockList.mockReturnValue(new Promise(() => {}) as never);
    mockIngest.mockReturnValue(new Promise(() => {}) as never);

    const { result } = renderHook(useCancelChain, { wrapper: makeWrapper() });

    await waitFor(() => expect(result.current.list.documents).toHaveLength(1));
    expect(result.current.list.documents[0].ingestion_status).toBe(
      IngestionTaskStatus.RUNNING,
    );

    // RUNNING polls every 5s: let one request go out and stay pending.
    await advanceSeconds(8);
    expect(mockList.mock.calls.length).toBeGreaterThanOrEqual(2);

    await act(async () => {
      void result.current.run.runDocumentByIds({
        documentIds: [docId],
        run: 2,
      });
    });

    await waitFor(() =>
      expect(result.current.list.documents[0].ingestion_status).toBe(
        IngestionTaskStatus.STOPPING,
      ),
    );

    // Without dropping the in-flight refetch, this stale response would
    // overwrite STOPPING, reset the stop-loss tracking and leave the row
    // looking running again until the next poll contradicts it.
    await act(async () => {
      resolveStalePoll(listResult(makeDoc(docId, IngestionTaskStatus.RUNNING)));
    });
    await advanceSeconds(1);

    expect(result.current.list.documents[0].ingestion_status).toBe(
      IngestionTaskStatus.STOPPING,
    );
  });
  // The dataset page browses folders by sending parent_path. An omitted value
  // means "no filter", which returns every document of the dataset and makes
  // the root view look flat — that was the reported bug.
  it('always sends parent_path, using the empty string for the source root', async () => {
    jest.useRealTimers();
    mockList.mockResolvedValue(listResult(makeDoc('doc-root', '1')) as never);

    renderHook(() => useFetchDocumentList(true, ''), {
      wrapper: makeWrapper(),
    });
    await waitFor(() => expect(mockList).toHaveBeenCalled());
    expect(mockList.mock.calls[0][1]).toMatchObject({ parent_path: '' });

    mockList.mockClear();
    renderHook(() => useFetchDocumentList(true, 'folder'), {
      wrapper: makeWrapper(),
    });
    await waitFor(() => expect(mockList).toHaveBeenCalled());
    expect(mockList.mock.calls[0][1]).toMatchObject({ parent_path: 'folder' });
  });
});

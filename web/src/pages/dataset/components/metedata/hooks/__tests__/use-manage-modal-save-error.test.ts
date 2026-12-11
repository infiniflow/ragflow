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

import { act, renderHook, waitFor } from '@testing-library/react';
import { createInstance } from 'i18next';
import { initReactI18next } from 'react-i18next';
import { updateDocumentsMetadata } from '@/services/knowledge-service';
import { MetadataType } from '../../constant';
import { useManageMetaDataModal } from '../use-manage-modal';

jest.mock('react-router', () => ({
  useParams: () => ({ id: 'kb-1' }),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { success: jest.fn(), error: jest.fn() },
}));

jest.mock(
  '@/ee/pages/dataset/components/metedata/hooks/use-save-builtin-metadata',
  () => {
    // One saver for the whole module: the hook memoizes its callbacks on it.
    const saver = { saveBuiltinMetadata: jest.fn() };
    return { useSaveBuiltinMetadata: () => saver };
  },
);

// The modal owns the write; the query layer around it is irrelevant here. The
// mocked objects are created once per module: the hook syncs its rows in an
// effect keyed on the query data, so a fresh literal per render would re-sync
// forever.
jest.mock('@tanstack/react-query', () => {
  const queryResult = { data: [], isFetching: false, refetch: jest.fn() };
  const queryClient = { invalidateQueries: jest.fn() };
  return {
    useQuery: () => queryResult,
    useQueryClient: () => queryClient,
  };
});

jest.mock('@/services/knowledge-service', () => ({
  getMetaDataService: jest.fn(),
  kbUpdateMetaData: jest.fn(),
  updateDocumentMetaDataConfig: jest.fn(),
  updateDocumentsMetadata: jest.fn(),
}));

const mockUpdateDocumentsMetadata = updateDocumentsMetadata as jest.Mock;

const TYPE_REFUSED =
  'metadata field "author" is string in this dataset, a number value cannot be written to it.';

beforeAll(async () => {
  await createInstance()
    .use(initReactI18next)
    .init({ lng: 'en', resources: { en: { translation: {} } } });
});

beforeEach(() => {
  jest.clearAllMocks();
});

afterEach(async () => {
  // A queued write can still settle after its test asserts; flushing it inside
  // act keeps its state updates from landing during the next test, where React
  // would report them as updates outside act.
  await act(async () => {});
});

function renderSaveHook() {
  return renderHook(() =>
    useManageMetaDataModal([], MetadataType.Manage, undefined, ['doc-1']),
  );
}

describe('useManageMetaDataModal - save errors', () => {
  it('keeps a refused write in saveError and leaves the modal open', async () => {
    mockUpdateDocumentsMetadata.mockResolvedValue({
      data: { code: 102, message: TYPE_REFUSED },
    });
    const callback = jest.fn();
    const { result } = renderSaveHook();

    await act(async () => {
      await result.current.handleSave({ callback });
    });

    await waitFor(() => expect(result.current.saveError).toBe(TYPE_REFUSED));
    expect(callback).not.toHaveBeenCalled();
  });

  it('silences the corner toast for the write the modal reports on', async () => {
    mockUpdateDocumentsMetadata.mockResolvedValue({
      data: { code: 102, message: TYPE_REFUSED },
    });
    const { result } = renderSaveHook();

    await act(async () => {
      await result.current.handleSave({ callback: jest.fn() });
    });

    expect(mockUpdateDocumentsMetadata).toHaveBeenCalledWith(
      expect.objectContaining({ skipGlobalErrorNotification: true }),
    );
  });

  it('waits for the write in flight instead of dropping the next save', async () => {
    // The second trigger carries the newer operations: dropping it loses the
    // edit, and closing the modal on its way out hides a failure of the write it
    // did not wait for.
    let releaseFirst: (value: unknown) => void = () => {};
    const firstWrite = new Promise((resolve) => {
      releaseFirst = resolve;
    });
    mockUpdateDocumentsMetadata
      .mockReturnValueOnce(firstWrite)
      .mockResolvedValueOnce({ data: { code: 0 } });

    const callback = jest.fn();
    const { result } = renderSaveHook();

    let first: Promise<unknown> = Promise.resolve();
    let second: Promise<unknown> = Promise.resolve();
    await act(async () => {
      first = result.current.handleSave({ callback });
      second = result.current.handleSave({ callback });
      // The overlapping save must not reach the API before the first settles.
      expect(mockUpdateDocumentsMetadata).toHaveBeenCalledTimes(1);
      releaseFirst({ data: { code: 0 } });
      await Promise.all([first, second]);
    });

    expect(mockUpdateDocumentsMetadata).toHaveBeenCalledTimes(2);
    expect(callback).toHaveBeenCalled();
  });

  it('queues three triggers so no two writes are in flight at once', async () => {
    // Two triggers waiting on the same in-flight write would resume together and
    // send side by side - the overlap this serializing exists to prevent. Each
    // save has to wait for the one before it, not for the one it found first.
    const resolvers: Array<() => void> = [];
    let inFlight = 0;
    let maxInFlight = 0;
    mockUpdateDocumentsMetadata.mockImplementation(
      () =>
        new Promise((resolve) => {
          inFlight += 1;
          maxInFlight = Math.max(maxInFlight, inFlight);
          resolvers.push(() => {
            inFlight -= 1;
            resolve({ data: { code: 0 } });
          });
        }),
    );

    const callback = jest.fn();
    const { result } = renderSaveHook();

    let saves: Promise<unknown>[] = [];
    await act(async () => {
      saves = [
        result.current.handleSave({ callback }),
        result.current.handleSave({ callback }),
        result.current.handleSave({ callback }),
      ];
      expect(mockUpdateDocumentsMetadata).toHaveBeenCalledTimes(1);
      for (let i = 0; i < 3; i++) {
        await waitFor(() =>
          expect(mockUpdateDocumentsMetadata).toHaveBeenCalledTimes(i + 1),
        );
        resolvers[i]();
      }
      await Promise.all(saves);
    });
    // The last write's state updates land after the chain settles; flush them
    // inside act so the assertion below is not reading a half-applied render.
    await act(async () => {});

    expect(maxInFlight).toBe(1);
    expect(mockUpdateDocumentsMetadata).toHaveBeenCalledTimes(3);
  });

  it('clears the previous error when a later write succeeds', async () => {
    mockUpdateDocumentsMetadata.mockResolvedValue({
      data: { code: 102, message: TYPE_REFUSED },
    });
    const { result } = renderSaveHook();

    await act(async () => {
      await result.current.handleSave({ callback: jest.fn() });
    });
    await waitFor(() => expect(result.current.saveError).toBe(TYPE_REFUSED));

    mockUpdateDocumentsMetadata.mockResolvedValue({ data: { code: 0 } });
    const callback = jest.fn();
    await act(async () => {
      await result.current.handleSave({ callback });
    });

    await waitFor(() => expect(result.current.saveError).toBe(''));
    expect(callback).toHaveBeenCalled();
  });
});

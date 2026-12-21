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

import { renderHook } from '@testing-library/react';

jest.mock('@/hooks/use-file-request', () => ({
  useGetFolderId: jest.fn(),
  useFetchParentFolderList: jest.fn(),
}));

jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: () => ({ navigateToFiles: jest.fn() }),
}));

import { useCurrentFolder } from './use-navigate-to-folder';

const mockUseGetFolderId = jest.requireMock('@/hooks/use-file-request')
  .useGetFolderId as jest.Mock;
const mockUseFetchParentFolderList = jest.requireMock(
  '@/hooks/use-file-request',
).useFetchParentFolderList as jest.Mock;

function createFolder(id: string, createTime: number) {
  return {
    id,
    create_time: createTime,
    create_date: '',
    created_by: 'user-1',
    location: '',
    name: id,
    parent_id: 'root',
    size: 0,
    tenant_id: 'tenant-1',
    type: 'folder',
    update_date: '',
    update_time: createTime,
    source_type: '',
  };
}

const rootFolder = { ...createFolder('root', 100), parent_id: 'root' };
const firstFolder = createFolder('folder-1', 200);
const secondFolder = createFolder('folder-2', 300);

describe('useCurrentFolder', () => {
  beforeEach(() => {
    mockUseGetFolderId.mockReset();
    mockUseFetchParentFolderList.mockReset();
    mockUseFetchParentFolderList.mockReturnValue([]);
  });

  it('uses the list response root folder at the library root', () => {
    mockUseGetFolderId.mockReturnValue('');

    const { result } = renderHook(() => useCurrentFolder(rootFolder));

    expect(result.current).toBe(rootFolder);
  });

  it('uses the current ancestor instead of the parent folder for a subfolder', () => {
    mockUseGetFolderId.mockReturnValue(firstFolder.id);
    mockUseFetchParentFolderList.mockReturnValue([rootFolder, firstFolder]);

    const { result } = renderHook(() => useCurrentFolder(rootFolder));

    expect(result.current).toBe(firstFolder);
  });

  it('does not show the parent time while the current folder path is loading', () => {
    mockUseGetFolderId.mockReturnValue(firstFolder.id);

    const { result } = renderHook(() => useCurrentFolder(rootFolder));

    expect(result.current).toBeUndefined();
  });

  it('rejects a stale folder path that belongs to another folder', () => {
    mockUseGetFolderId.mockReturnValue(secondFolder.id);
    mockUseFetchParentFolderList.mockReturnValue([rootFolder, firstFolder]);

    const { result } = renderHook(() => useCurrentFolder(rootFolder));

    expect(result.current).toBeUndefined();
  });

  it('follows the current folder when navigation changes', () => {
    mockUseGetFolderId.mockReturnValue(firstFolder.id);
    mockUseFetchParentFolderList.mockReturnValue([rootFolder, firstFolder]);
    const { result, rerender } = renderHook(() => useCurrentFolder(rootFolder));

    expect(result.current).toBe(firstFolder);

    mockUseGetFolderId.mockReturnValue(secondFolder.id);
    mockUseFetchParentFolderList.mockReturnValue([
      rootFolder,
      firstFolder,
      secondFolder,
    ]);
    rerender();

    expect(result.current).toBe(secondFolder);
  });
});

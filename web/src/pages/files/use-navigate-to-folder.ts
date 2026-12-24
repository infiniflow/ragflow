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

import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import {
  useFetchParentFolderList,
  useGetFolderId,
} from '@/hooks/use-file-request';
import { IFolder } from '@/interfaces/database/file-manager';
import { useCallback } from 'react';

export const useNavigateToOtherFolder = () => {
  const { navigateToFiles } = useNavigatePage();

  const navigateToOtherFolder = useCallback(
    (folderId: string) => {
      navigateToFiles(folderId);
    },
    [navigateToFiles],
  );

  return navigateToOtherFolder;
};

export const useSelectBreadcrumbItems = () => {
  const parentFolderList = useFetchParentFolderList();

  return parentFolderList.length === 1
    ? []
    : parentFolderList.map((x) => ({
        title: x.name === '/' ? 'root' : x.name,
        folderId: x.id,
      }));
};

export const useCurrentFolder = (rootFolder?: IFolder) => {
  const folderId = useGetFolderId();
  const folderPath = useFetchParentFolderList();

  if (!folderId) {
    return rootFolder;
  }

  const currentFolder = folderPath.at(-1);
  return currentFolder?.id === folderId ? currentFolder : undefined;
};

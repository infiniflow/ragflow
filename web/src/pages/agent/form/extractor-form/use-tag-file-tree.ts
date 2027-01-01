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

import { TreeNodeType } from '@/components/ui/async-tree-select';
import { useFetchPureFileList } from '@/hooks/use-file-request';
import { IFile } from '@/interfaces/database/file-manager';
import { isFolderType } from '@/pages/files/util';
import fileManagerService from '@/services/file-manager-service';
import { getExtension } from '@/utils/document-util';
import { uniqBy } from 'lodash';
import { useCallback, useEffect, useRef, useState } from 'react';

const AllowedExtensions = ['xlsx', 'xls', 'csv', 'tsv', 'txt'];

export function canSelectTagFile(node: TreeNodeType) {
  return Boolean(node.isLeaf);
}

function toTreeNode(x: IFile): TreeNodeType {
  return {
    id: x.id,
    parentId: x.parent_id,
    title: x.name,
    // has_child_folder only counts child folders, so folders
    // must always be expandable to reach files inside them
    isLeaf: !isFolderType(x.type),
  };
}

export function useTagFileTree(value?: string, accessUserId?: string | null) {
  const { fetchList } = useFetchPureFileList();

  const [treeData, setTreeData] = useState<TreeNodeType[]>([]);
  const rootLoadRef = useRef<{ accessUserId?: string | null }>();
  const accessUserIdRef = useRef(accessUserId);
  accessUserIdRef.current = accessUserId;
  const appendFiles = useCallback(
    (files: IFile[], ownerUserId?: string | null) => {
      if (accessUserIdRef.current !== ownerUserId) {
        return;
      }
      setTreeData((tree) =>
        uniqBy(
          tree.concat(
            files
              .filter(
                (x) =>
                  isFolderType(x.type) ||
                  AllowedExtensions.includes(getExtension(x.name)),
              )
              .map(toTreeNode),
          ),
          'id',
        ),
      );
    },
    [],
  );

  const loadData = useCallback(
    async ({ id }: TreeNodeType) => {
      if (!accessUserId) {
        return;
      }
      // An empty or fully filtered listing still counts as a loaded root.
      if (!id) {
        if (
          rootLoadRef.current &&
          rootLoadRef.current.accessUserId === accessUserId
        ) {
          return;
        }
        rootLoadRef.current = { accessUserId };
      }
      const ret = await fetchList({
        parentId: id as string,
        accessUserId,
      }).catch(() => null);
      if (ret?.code === 0) {
        appendFiles(ret.data.files, accessUserId);
      }
    },
    [fetchList, appendFiles, accessUserId],
  );

  // Resolve a previously saved selection: the tree is lazy-loaded, so a file
  // nested in subfolders is not in treeData on mount and its title cannot be
  // displayed. Walk the ancestor chain top-down and load each level.
  const resolvedValueRef = useRef<string>('');
  useEffect(() => {
    setTreeData([]);
    resolvedValueRef.current = '';
  }, [accessUserId]);

  useEffect(() => {
    if (
      !accessUserId ||
      !value ||
      resolvedValueRef.current === value ||
      treeData.some((x) => x.id === value)
    ) {
      return;
    }
    resolvedValueRef.current = value;
    (async () => {
      const response = await fileManagerService
        .getAllParentFolder(
          {
            ...(accessUserId ? { access_user_id: accessUserId } : {}),
          },
          `${value}/ancestors`,
        )
        .catch(() => null);
      if (!response) {
        return;
      }
      if (accessUserIdRef.current !== accessUserId) {
        return;
      }
      const folders: IFile[] =
        response.data?.data?.parent_folders?.toReversed() ?? [];
      // The root folder is its own parent (parent_id === id). Keeping it in
      // the tree breaks AsyncTreeSelect's root detection (no node would count
      // as top-level, so nothing renders), so drop it — its children then
      // render as top-level nodes, same as a fresh listing.
      const chain = folders.filter((x) => x.id !== x.parent_id);
      setTreeData((tree) => uniqBy(tree.concat(chain.map(toTreeNode)), 'id'));
      for (const folder of folders) {
        // The ancestor response starts with the selected file itself. Only
        // folders can be used as parent_id when loading child entries.
        if (!isFolderType(folder.type)) {
          continue;
        }
        const ret = await fetchList({
          parentId: folder.id,
          accessUserId,
        }).catch(() => null);
        if (!ret) {
          return;
        }
        if (accessUserIdRef.current !== accessUserId) {
          return;
        }
        if (ret.code === 0) {
          appendFiles(ret.data.files, accessUserId);
        }
      }
    })();
  }, [value, treeData, fetchList, appendFiles, accessUserId]);

  return { treeData, loadData };
}

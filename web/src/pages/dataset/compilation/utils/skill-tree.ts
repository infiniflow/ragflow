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

import type { TreeDataItem } from '@/components/ui/tree-view';
import type { DatasetSkillTreeNode } from '@/interfaces/database/dataset-skill';

export function buildSkillTreeData(
  nodes: DatasetSkillTreeNode[] = [],
): TreeDataItem[] {
  return nodes.map((node) => {
    const item: TreeDataItem = {
      id: node.skill_kwd,
      name: node.skill_kwd,
    };
    // Only set children when non-empty: TreeView branches on
    // `item.children ? TreeNode : TreeLeaf` and [] is truthy, so an empty
    // array would render a leaf as a branch with a chevron and no children.
    if (node.children_kwd?.length) {
      item.children = buildSkillTreeData(node.children_kwd);
    }
    return item;
  });
}

// Prunes the skill tree to nodes matching the keyword, keeping the
// ancestors of matched nodes so the tree stays navigable.
export function filterSkillTreeData(
  items: TreeDataItem[],
  keyword: string,
): TreeDataItem[] {
  const normalizedKeyword = keyword.trim().toLowerCase();
  if (!normalizedKeyword) {
    return items;
  }

  return items.reduce<TreeDataItem[]>((acc, item) => {
    const children = item.children
      ? filterSkillTreeData(item.children, keyword)
      : [];
    const matches = item.name.toLowerCase().includes(normalizedKeyword);

    if (matches || children.length > 0) {
      acc.push({
        ...item,
        // A matched node keeps its full original subtree; an unmatched
        // ancestor keeps only the pruned children leading to matches.
        children: children.length > 0 ? children : item.children,
      });
    }
    return acc;
  }, []);
}

export function countSkillTreeNodes(
  nodes: DatasetSkillTreeNode[] = [],
): number {
  return nodes.reduce(
    (total, node) => total + 1 + countSkillTreeNodes(node.children_kwd),
    0,
  );
}

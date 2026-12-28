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

import type { TreeSelectNode } from './tree-select';

/**
 * Collapses the model layer for providers whose instances each carry a single
 * model, so the tree shows the operator-defined instance name instead of a
 * generic model name. Instances with more than one model keep their model
 * leaves: hiding the model layer there would make two models on one instance
 * indistinguishable.
 */
export function collapseInstanceModels(
  nodes: TreeSelectNode[],
  collapsedProviders: string[],
): TreeSelectNode[] {
  return nodes.map((node) => {
    if (!collapsedProviders.includes(node.id) || !node.children?.length) {
      return node;
    }
    return {
      ...node,
      children: node.children.map((instance) => {
        const models = instance.children;
        if (!models || models.length !== 1) return instance;
        const model = models[0];
        return {
          id: model.id,
          title: instance.title,
          label: instance.label,
          searchKeywords: instance.searchKeywords,
          disabled: instance.disabled,
        };
      }),
    };
  });
}

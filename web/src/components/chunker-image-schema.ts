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

import { Operator } from '@/constants/agent';
import { FileType } from '@/constants/file';
import type { RAGFlowNodeType } from '@/interfaces/database/agent';
import type { Edge } from '@xyflow/react';
import { z } from 'zod';

export enum ImageStrategy {
  Standard = 'standard',
  References = 'references',
}

export function extendChunkerImageSchema<T extends z.ZodRawShape>(
  schema: z.ZodObject<T>,
) {
  return schema.extend({
    image_strategy: z.nativeEnum(ImageStrategy).optional(),
  });
}

export function chunkerImageValues(form: Record<string, any>) {
  return form.image_strategy === undefined
    ? {}
    : { image_strategy: form.image_strategy };
}

export function withChunkerImageDefaults(
  node: RAGFlowNodeType | undefined,
  nodes: RAGFlowNodeType[],
  edges?: Edge[],
) {
  if (
    !node ||
    ![
      Operator.TokenChunker,
      Operator.GeneralChunker,
      Operator.TitleChunker,
      Operator.GroupTitleChunker,
      Operator.HierarchyTitleChunker,
      Operator.ManualChunker,
      Operator.QAChunker,
      Operator.OneChunker,
      Operator.PageChunker,
      Operator.TableChunker,
    ].some((operator) => operator === node.data.label)
  )
    return node;
  // Dataset tabs are already in pipeline order. Canvas nodes use explicit edges.
  const parent = (target: RAGFlowNodeType) => {
    if (!edges) return nodes[nodes.indexOf(target) - 1];
    const inputs = edges.filter((edge) => edge.target === target.id);
    return inputs.length === 1
      ? nodes.find((n) => n.id === inputs[0].source)
      : undefined;
  };
  const table = node.data.label === Operator.TableChunker;
  let parser = parent(node);
  if (!table && parser?.data.label === Operator.PageChunker) {
    const pageID = parser.id;
    parser =
      !edges || edges.filter((edge) => edge.source === pageID).length === 1
        ? parent(parser)
        : undefined;
  }
  const setups = parser?.data.form?.setups;
  const formats = [
    FileType.PDF,
    FileType.Doc,
    FileType.Docx,
    FileType.Html,
    FileType.TextMarkdown,
    FileType.PowerPoint,
    'epub',
  ];
  const supportsImages =
    parser?.data.label === Operator.Parser &&
    Array.isArray(setups) &&
    setups.some((s: { fileFormat: FileType; parse_method?: string }) => {
      const method = s.parse_method?.trim().toLowerCase() ?? '';
      if (table) {
        return (
          s.fileFormat === FileType.Spreadsheet &&
          ['', 'deepdoc', 'deepdoc parser', 'excelize'].includes(method)
        );
      }
      if (
        s.fileFormat === FileType.PDF &&
        ['plain text', 'plaintext'].includes(method)
      ) {
        return false;
      }
      return (
        formats.includes(s.fileFormat) &&
        !['flowchart', 'mindmap', 'text', 'plain_text'].includes(method)
      );
    });
  const intermediate = edges
    ? edges.some(
        (edge) =>
          edge.source === node.id &&
          nodes.some(
            (n) => n.id === edge.target && n.data.label?.endsWith('Chunker'),
          ),
      )
    : nodes[nodes.indexOf(node) + 1]?.data.label?.endsWith('Chunker');
  const form = { ...node.data.form };
  if (!supportsImages || intermediate) {
    if (!intermediate && !Array.isArray(setups)) return node;
    delete form.image_strategy;
  } else {
    form.image_strategy ??= ImageStrategy.Standard;
  }
  return { ...node, data: { ...node.data, form } } as RAGFlowNodeType;
}

export function withPipelineImageDefaults(nodes: RAGFlowNodeType[]) {
  return nodes.map((node) => withChunkerImageDefaults(node, nodes) ?? node);
}

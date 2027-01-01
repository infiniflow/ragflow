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

export enum ChunkTextMode {
  Full = 'full',
  Ellipse = 'ellipse',
}

export enum TimelineNodeType {
  begin = 'file',
  parser = 'parser',
  contextGenerator = 'extractor',
  titleChunker = 'titleChunker',
  tokenChunker = 'tokenChunker',
  tableChunker = 'tableChunker',
  tokenizer = 'tokenizer',
  compiler = 'compiler',
  end = 'end',
}

export const ChunkerTimelineNodeTypes: readonly TimelineNodeType[] = [
  TimelineNodeType.tokenChunker,
  TimelineNodeType.titleChunker,
  TimelineNodeType.tableChunker,
];

export function isChunkerTimelineNodeType(
  type?: string,
): type is TimelineNodeType {
  return ChunkerTimelineNodeTypes.includes(type as TimelineNodeType);
}

export enum PipelineResultSearchParams {
  DocumentId = 'doc_id',
  KnowledgeId = 'knowledgeId',
  Type = 'type',
  IsReadOnly = 'is_read_only',
}

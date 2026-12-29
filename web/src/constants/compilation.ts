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

export const enum CompilationTemplateKind {
  Artifacts = 'wiki',
  KnowledgeGraph = 'knowledge_graph',
  /** Class-level ontology: classes are nodes, properties are domain→range edges. */
  Ontology = 'ontology',
  PageIndex = 'page_index',
  Tree = 'tree',
  Empty = 'empty',
  MindMap = 'mind_map',
  MemoryFacts = 'memory_facts',
  MemoryNotes = 'memory_notes',
}

/** Which extracted items get a page of their own in wiki entity mode. */
export const enum WikiPageScope {
  All = 'all',
  Entities = 'entities',
  ConfiguredEntities = 'configured_entities',
}

export const enum CompilationTemplateScope {
  File = 'file',
  Dataset = 'dataset',
}

/**
 * Kinds whose compilers feed a memory pipeline. A memory compiler compiles one
 * conversation, which the memory task supplies as a single chunk, so there is
 * no parser output to split and the rechunk option does not apply to them.
 */
export const MEMORY_COMPILER_KINDS: string[] = [
  CompilationTemplateKind.MemoryNotes,
  CompilationTemplateKind.MemoryFacts,
];

export function isMemoryCompilerKind(kind?: string): boolean {
  return !!kind && MEMORY_COMPILER_KINDS.includes(kind);
}

export type BuiltinCompilerOption = {
  id: string;
  kind: string;
  displayName: string;
};

/**
 * Memory compilers shipped with the product, mirrored from
 * internal/ingestion/knowledge_compile/templates/<id>.yaml (the id is the file
 * stem). The palette endpoint returns the same list, but a failed or slow
 * palette must not leave these compilers out of the selector — that is
 * indistinguishable from "not implemented".
 *
 * Only the memory pipelines are listed: they are the ones a memory pipeline
 * node selects directly. Every other compilation kind is an operator a template
 * group is built from and is not a shipped compiler.
 */
export const BUILTIN_COMPILER_OPTIONS: BuiltinCompilerOption[] = [
  {
    id: 'memory_notes',
    kind: 'memory_notes',
    displayName: 'Memory Notes — How tasks are done',
  },
  {
    id: 'memory_facts',
    kind: 'memory_facts',
    displayName:
      'Memory Facts — What the world is like and what the agent went through',
  },
];

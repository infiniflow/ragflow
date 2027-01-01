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
import { ChunkerOperators, SingleOperators } from '../constant/pipeline';

export function isChunkerOperator(operator: Operator): boolean {
  return (ChunkerOperators as Operator[]).includes(operator);
}

/**
 * Operators that may appear at most once on a pipeline canvas. Duplicating a
 * node with such an operator always exceeds the limit, so the copy action is
 * disabled for them outright.
 */
export function isSingleInstanceOperator(operator: Operator): boolean {
  return SingleOperators.includes(operator);
}

export interface PipelineNextOperators {
  // Allowed next operators, minus operators already on canvas.
  operators: Operator[];
}

const chunkerNextOperators: Operator[] = [
  Operator.Extractor,
  Operator.Compiler,
  Operator.Tokenizer,
];

const pipelineNextOperators: Partial<Record<Operator, Operator[]>> = {
  // Two families share one canvas: a document pipeline starts at a stored
  // document (File), a memory pipeline starts at Begin, whose input is the
  // conversation of the memory task rather than a node upstream of it.
  // File -> MemoryMessage stays disabled: a canvas-approved edge could not
  // execute until conversation forwarding from the document entry exists.
  [Operator.Begin]: [Operator.MemoryMessage],
  [Operator.File]: [Operator.Parser],
  [Operator.MemoryMessage]: [Operator.Compiler],
  [Operator.Parser]: ChunkerOperators,
  [Operator.TokenChunker]: chunkerNextOperators,
  [Operator.TitleChunker]: chunkerNextOperators,
  [Operator.TableChunker]: chunkerNextOperators,
  [Operator.Extractor]: [Operator.Compiler, Operator.Tokenizer],
  [Operator.Compiler]: [Operator.Tokenizer],
};

/**
 * Build the "next step" operator menu from the pipeline's component order.
 * Single-instance operators already on the canvas are filtered out.
 */
export function buildPipelineNextOperators(
  source: Operator | undefined,
  hasOperator: (operator: Operator) => boolean,
): PipelineNextOperators {
  // An empty canvas offers the first processing stages: Parser for a document
  // pipeline and MemoryMessage for a memory pipeline.
  const allowedOperators = source
    ? (pipelineNextOperators[source] ?? [])
    : [Operator.Parser, Operator.MemoryMessage];
  const chunkerSlotTaken = ChunkerOperators.some(hasOperator);
  const operators = allowedOperators.filter(
    (operator) =>
      !hasOperator(operator) &&
      !(isChunkerOperator(operator) && chunkerSlotTaken),
  );

  return {
    operators,
  };
}

/**
 * Whether the "next step" menu for a source node contains at least one
 * selectable operator. Used by the connection-drag flow to avoid showing an
 * empty dropdown attached to a placeholder node.
 */
export function hasPipelineNextOperators(
  source: Operator | undefined,
  hasOperator: (operator: Operator) => boolean,
): boolean {
  return buildPipelineNextOperators(source, hasOperator).operators.length > 0;
}

/**
 * Pipeline topology rules, enforced when a connection is created.
 */
export function isValidPipelineConnection(
  source: Operator,
  target: Operator,
): boolean {
  return (pipelineNextOperators[source] ?? []).includes(target);
}

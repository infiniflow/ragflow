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
import {
  buildPipelineNextOperators,
  isChunkerOperator,
  isSingleInstanceOperator,
  isValidPipelineConnection,
} from './pipeline-connection';

describe('isChunkerOperator', () => {
  it('treats TokenChunker and TitleChunker as chunkers', () => {
    expect(isChunkerOperator(Operator.TokenChunker)).toBe(true);
    expect(isChunkerOperator(Operator.TitleChunker)).toBe(true);
  });

  it('excludes every other operator, including legacy GeneralChunker', () => {
    expect(isChunkerOperator(Operator.Parser)).toBe(false);
    expect(isChunkerOperator(Operator.GeneralChunker)).toBe(false);
    expect(isChunkerOperator(Operator.Tokenizer)).toBe(false);
    expect(isChunkerOperator(Operator.Extractor)).toBe(false);
    expect(isChunkerOperator(Operator.Compiler)).toBe(false);
    expect(isChunkerOperator(Operator.File)).toBe(false);
  });
});

describe('isValidPipelineConnection', () => {
  it('allows a Parser to feed a chunker', () => {
    expect(
      isValidPipelineConnection(Operator.Parser, Operator.TokenChunker),
    ).toBe(true);
    expect(
      isValidPipelineConnection(Operator.Parser, Operator.TitleChunker),
    ).toBe(true);
  });

  it('rejects a Parser feeding any non-chunker operator', () => {
    expect(isValidPipelineConnection(Operator.Parser, Operator.Tokenizer)).toBe(
      false,
    );
    expect(isValidPipelineConnection(Operator.Parser, Operator.Extractor)).toBe(
      false,
    );
    expect(isValidPipelineConnection(Operator.Parser, Operator.Compiler)).toBe(
      false,
    );
    expect(isValidPipelineConnection(Operator.Parser, Operator.Parser)).toBe(
      false,
    );
    expect(
      isValidPipelineConnection(Operator.Parser, Operator.GeneralChunker),
    ).toBe(false);
  });

  it('rejects a chunker feeding another chunker', () => {
    expect(
      isValidPipelineConnection(Operator.TokenChunker, Operator.TitleChunker),
    ).toBe(false);
    expect(
      isValidPipelineConnection(Operator.TitleChunker, Operator.TokenChunker),
    ).toBe(false);
    expect(
      isValidPipelineConnection(Operator.TokenChunker, Operator.TokenChunker),
    ).toBe(false);
  });

  it('allows a chunker to feed the next pipeline stages', () => {
    expect(
      isValidPipelineConnection(Operator.TokenChunker, Operator.Tokenizer),
    ).toBe(true);
    expect(
      isValidPipelineConnection(Operator.TitleChunker, Operator.Extractor),
    ).toBe(true);
    expect(
      isValidPipelineConnection(Operator.TokenChunker, Operator.Compiler),
    ).toBe(true);
  });

  it('routes a memory pipeline from the conversation to the extractor', () => {
    expect(
      isValidPipelineConnection(Operator.MemoryMessage, Operator.Compiler),
    ).toBe(true);
    expect(
      isValidPipelineConnection(Operator.MemoryMessage, Operator.Parser),
    ).toBe(false);
    expect(
      isValidPipelineConnection(Operator.Parser, Operator.MemoryMessage),
    ).toBe(false);
  });

  it('does not feed the memory entry from a document node', () => {
    // MemoryMessage is the memory pipeline's begin node, so a document entry
    // cannot precede it — a canvas would otherwise start twice.
    expect(
      isValidPipelineConnection(Operator.File, Operator.MemoryMessage),
    ).toBe(false);
  });

  it('enforces downstream stage order', () => {
    expect(isValidPipelineConnection(Operator.File, Operator.Parser)).toBe(
      true,
    );
    expect(
      isValidPipelineConnection(Operator.Tokenizer, Operator.Extractor),
    ).toBe(false);
    expect(
      isValidPipelineConnection(Operator.Extractor, Operator.Compiler),
    ).toBe(true);
  });
});

describe('isSingleInstanceOperator', () => {
  it('marks the one-instance pipeline operators', () => {
    expect(isSingleInstanceOperator(Operator.Parser)).toBe(true);
    expect(isSingleInstanceOperator(Operator.Tokenizer)).toBe(true);
    expect(isSingleInstanceOperator(Operator.Compiler)).toBe(true);
    expect(isSingleInstanceOperator(Operator.TokenChunker)).toBe(true);
    expect(isSingleInstanceOperator(Operator.TitleChunker)).toBe(true);
    expect(isSingleInstanceOperator(Operator.GeneralChunker)).toBe(true);
  });

  it('limits extraction to one instance and leaves agents unrestricted', () => {
    expect(isSingleInstanceOperator(Operator.Extractor)).toBe(true);
    expect(isSingleInstanceOperator(Operator.Agent)).toBe(false);
  });
});

describe('buildPipelineNextOperators', () => {
  const noOperator = () => false;

  it('offers both entry points when no source operator is known', () => {
    const hasExtractor = (operator: Operator) =>
      operator === Operator.Extractor;
    expect(
      buildPipelineNextOperators(undefined, hasExtractor).operators,
    ).toEqual([Operator.Parser, Operator.MemoryMessage]);
  });

  it('offers Compiler only when none is on the canvas', () => {
    const offered = buildPipelineNextOperators(
      Operator.TokenChunker,
      noOperator,
    ).operators;
    expect(offered).toContain(Operator.Compiler);

    const hasCompiler = (operator: Operator) => operator === Operator.Compiler;
    expect(
      buildPipelineNextOperators(Operator.TokenChunker, hasCompiler).operators,
    ).not.toContain(Operator.Compiler);
  });

  it('hides both chunker variants once one is on the canvas', () => {
    const hasTokenChunker = (operator: Operator) =>
      operator === Operator.TokenChunker;
    const result = buildPipelineNextOperators(
      Operator.TokenChunker,
      hasTokenChunker,
    );
    expect(result.operators).not.toContain(Operator.TitleChunker);
    expect(result.operators).not.toContain(Operator.TokenChunker);
  });

  it('offers both chunker variants as first-level options after Parser', () => {
    const result = buildPipelineNextOperators(Operator.Parser, noOperator);
    expect(result.operators).toEqual([
      Operator.TokenChunker,
      Operator.TitleChunker,
    ]);
  });
});
